# Regras financeiras

Este documento define o comportamento do dinheiro no FlowBank. Em caso de dúvida entre ele e outro texto, vale este. O mecanismo está em [data/schema.sql](data/schema.sql).

## As dez regras obrigatórias

"Onde fica" diz quem garante a regra mesmo que o resto do código erre.

| # | Regra | Mecanismo | Onde fica | Como um teste tenta quebrar |
|---|---|---|---|---|
| 1 | Nunca usar float para dinheiro | Inteiro em centavos: `BIGINT` no banco, `int64` em Go, inteiro no JSON e no TypeScript | Banco e contrato | Enviar `10.5` e `"10"` em `amount_cents` e esperar 400; procurar `float32`, `float64`, `numeric`, `real` e `money` no código e no esquema |
| 2 | Não criar nem destruir saldo | Toda transação concluída tem exatamente dois lançamentos, −valor na origem e +valor no destino. O gatilho `check_transaction` confere no COMMIT | Banco | Gravar só um lado, valores diferentes ou um terceiro lançamento em transação antiga; o COMMIT tem de falhar |
| 3 | Impedir saldo negativo | A aplicação confere o saldo com a carteira travada; `wallet_not_negative` recusa o que passar | Transação e banco | 50 transferências simultâneas de R$ 3,00 em carteira com R$ 10,00: 3 concluem, 47 são rejeitadas, sobra R$ 1,00 |
| 4 | Requisição duplicada não gera débito duplicado | `UNIQUE (initiated_by, idempotency_key)` na própria transação, com trava por chave | Banco e transação | 50 requisições iguais ao mesmo tempo: uma transação, um débito, 50 respostas com o mesmo `id` |
| 5 | Transferências simultâneas da mesma carteira | `SELECT ... FOR UPDATE` nas duas contas, sempre em ordem de `id` | Transação | 1000 transferências cruzadas A→B e B→A: nenhum deadlock, saldo final exato |
| 6 | Integridade do ledger | O saldo só muda por `INSERT` em `ledger_entries`: o gatilho `apply_entry` atualiza a conta, e o papel da aplicação não tem `UPDATE` em `balance_cents` | Banco | Com o papel `flowbank_app`, tentar `UPDATE accounts SET balance_cents`; esperar erro 42501 |
| 7 | Rastrear todas as operações | Cada transação guarda quem pediu, quando, a chave, o `trace_id` e o resultado, inclusive as rejeitadas por saldo | Banco | Provocar rejeição por saldo e encontrá-la no histórico; localizar no Tempo o trace da transação |
| 8 | Não alterar histórico para estornar | `transactions` e `ledger_entries` recusam `UPDATE`, `DELETE` e `TRUNCATE`, inclusive do dono das tabelas | Banco | Tentar as três operações com os dois papéis; comparar a linha original antes e depois do estorno |
| 9 | Usar transação compensatória | O estorno é uma transação nova, espelho da original e ligada a ela. O banco confere o espelho e permite um só estorno concluído | Banco | Estornar com outro valor, estornar um estorno, pedir 20 estornos ao mesmo tempo: só um conclui |
| 10 | Falhas parciais e serviço indisponível | Tudo que é dinheiro cabe em uma transação do banco. O aviso sai depois, pelo outbox | Transação | Matar o processo em cada ponto da tabela de quedas, repetir com a mesma chave e reconciliar |

Limite conhecido: um superusuário do PostgreSQL pode desligar gatilhos. A aplicação nunca conecta com esse papel, e a reconciliação detecta a alteração.

## Dinheiro

- **Moeda:** só real (BRL). Não existe coluna nem campo de moeda, porque não há segunda moeda. Incluir uma no futuro é acrescentar a coluna com valor padrão `BRL`.
- **Unidade:** centavos inteiros. `1500` é R$ 15,00. Todo campo de dinheiro termina em `_cents`.
- **Por operação:** de 1 a 100.000.000 centavos (R$ 0,01 a R$ 1.000.000,00).
- **Saldo:** não há teto de negócio. O limite técnico é 2^53 − 1 centavos, o maior inteiro exato do JavaScript. Para chegar lá seriam necessários 90 milhões de depósitos no valor máximo; se acontecer, a operação falha com 500 e nada é gravado.
- **Arredondamento:** não existe. Nenhuma operação divide ou multiplica valores: não há taxa, juros, câmbio nem estorno parcial. Se surgir uma, a regra de arredondamento precisa de um ADR antes do código.
- **Na tela:** o texto digitado vira centavos por manipulação de texto, nunca por `parseFloat`. `1.234,56` vira `123456`. Mais de duas casas decimais é erro de preenchimento, não arredondamento.

## Partidas dobradas

O lançamento positivo aumenta o saldo da conta e o negativo diminui. Os dois lançamentos de uma transação somam zero, logo a soma de todas as contas também é sempre zero.

| Operação | Origem (−) | Destino (+) |
|---|---|---|
| Depósito simulado | Conta `simulated_funding` | Carteira do usuário |
| Transferência | Carteira de quem envia | Carteira de quem recebe |
| Estorno | Carteira de quem havia recebido | Carteira de quem havia enviado |

**Contrapartida dos depósitos.** Existe uma única conta do sistema, `simulated_funding`, criada pela migração. Ela é a única que pode ficar negativa, e seu saldo negativo é o total de dinheiro simulado em circulação. O banco recusa um depósito que saia de carteira e uma transferência que saia dessa conta.

## O que acontece em uma operação

A mesma sequência vale para depósito, transferência e estorno. Os passos 1 a 7 são uma única transação do banco em `READ COMMITTED`.

1. `BEGIN` e `SET LOCAL lock_timeout = '3s'`.
2. `SELECT pg_advisory_xact_lock(hashtextextended(usuario || ':' || chave, 0))`. Requisições com a mesma chave passam uma por vez.
3. Procura transação com `(initiated_by, idempotency_key)`. Se existir, encerra e responde conforme a seção de idempotência.
4. `SELECT ... FROM accounts WHERE id = ANY(...) ORDER BY id FOR UPDATE`. Trava as duas contas e lê os saldos já atualizados. Confere dono, tipo e, no estorno, se já houve estorno.
5. Sem saldo na carteira de origem: grava a transação `rejected`, faz COMMIT e responde 422.
6. Com saldo: grava a transação `completed`, os dois lançamentos e, em transferência ou estorno, o evento.
7. `COMMIT`. O gatilho adiado confere a transação inteira.

### Transferências cruzadas

A para B e B para A travam as contas na mesma ordem, a do `id`. Uma espera a outra por milissegundos e nenhuma forma ciclo. Depósitos entram na mesma regra, com a conta do sistema.

Se ainda assim o PostgreSQL devolver deadlock (`40P01`) ou falha de serialização (`40001`), a aplicação refaz a transação inteira, até 3 tentativas, com espera aleatória de 10 a 50 ms. Repetir é seguro porque a tentativa anterior foi desfeita. Esgotadas as tentativas, ou se a espera por trava passar de 3 s (`55P03`), a resposta é 503 com `Retry-After: 1`. O usuário nunca vê um erro de deadlock.

## Idempotência

| Ponto | Definição |
|---|---|
| Onde é exigida | `POST /deposits`, `POST /transfers` e `POST /transactions/{id}/reversal`. Sem o cabeçalho, ou se ele não for UUID, 400 |
| Escopo | Usuário + chave. Vale entre rotas: a mesma chave não serve para um depósito e depois uma transferência. Usuários diferentes podem usar chaves iguais |
| Validade | Não expira, porque a chave é uma coluna da própria transação |
| O que a consome | Só o que grava transação: `completed` e `rejected`. Erros 400, 401, 403, 404, 409, 429, 5xx e os demais 422 não consomem |
| Mesma chave, mesmo pedido | Mesmo código HTTP (201, ou 422 se foi rejeitada), mesma transação e cabeçalho `Idempotent-Replayed: true`. O corpo é montado na hora: `reversible` e `reversed_by_transaction_id` podem refletir um estorno posterior |
| Mesma chave, pedido diferente | 422 `idempotency_key_reused`. Nada é executado |
| Duas iguais ao mesmo tempo | A segunda espera a primeira terminar e devolve o mesmo resultado. Não há resposta "em andamento" |
| Tentar de novo após rejeição | Exige chave nova. A chave antiga repete a rejeição, mesmo que agora haja saldo |

**Comparação do pedido.** `request_hash` é o SHA-256 dos campos já validados, com `\n` entre eles: `deposit`, carteira, valor; ou `transfer`, origem, destino, valor, descrição (vazia se nula); ou `reversal`, id da original. UUIDs em minúsculas. Espaços no JSON e ordem dos campos não importam.

**Regra para o frontend.** A chave nasce quando o usuário confirma a operação e fica em `sessionStorage` junto com o pedido. Falha de rede ou 5xx: repetir com a mesma chave, até 3 vezes (1, 2 e 4 s), e depois mostrar "Não sabemos se a operação foi concluída" com um botão que repete com a mesma chave. Só 201, 4xx de resultado ou desistência explícita descartam a chave. Em 401 e 429 a chave é mantida, pois nada foi processado.

## Estorno

| Pergunta | Resposta |
|---|---|
| O que pode ser estornado | Transferência `completed`, sem estorno concluído, criada há no máximo 90 dias (90 × 24 h) |
| O que não pode | Depósito, estorno e transação rejeitada |
| Quem pede | O dono da carteira que **recebeu**. Ele devolve um valor que está com ele |
| E quem enviou | Vê a transação, mas o pedido dá 422 `not_reversible` |
| Parcial | Não. Sempre o valor inteiro |
| Duplo | Não. O segundo pedido, com outra chave, recebe 409 `already_reversed` |
| Destinatário já gastou | O estorno é gravado como `rejected`, com `insufficient_funds`, e a resposta é 422. Nenhum saldo fica negativo e não se cria dívida. Pode tentar de novo depois, com chave nova |
| O que muda na original | Nada. A API passa a informar `reversed_by_transaction_id` e a tela mostra "Estornada" |

A escolha de quem pede é a decisão de produto mais discutível desta proposta. Veja o [ADR 008](adr/008-estorno.md) e as [perguntas](suposicoes-riscos-perguntas.md).

## Estados

| Estado | Gravado? | Significado |
|---|---|---|
| Processando | Não | Só existe enquanto a transação do banco está aberta. Ninguém mais o vê |
| `completed` | Sim | Lançamentos feitos e saldos atualizados |
| `rejected` | Sim | Não havia saldo. Sem lançamentos |
| Estornada | Não | Deduzido: existe um estorno `completed` que aponta para a transferência |

Uma linha nasce em `completed` ou `rejected` e nunca muda. Não existe estado pendente para um processo resolver depois de uma queda.

## Quedas do processo

| Onde cai | O que fica gravado | O que o cliente faz | Resultado |
|---|---|---|---|
| api, antes do COMMIT | Nada. O PostgreSQL desfaz tudo e solta as travas | Repete com a mesma chave | Executa uma vez |
| api, com o COMMIT em curso | Tudo ou nada, sem saber qual | Repete com a mesma chave | Se gravou, devolve a mesma transação; se não, executa |
| api, depois do COMMIT e antes da resposta | Tudo | Repete com a mesma chave | Devolve a mesma transação |
| worker, antes do COMMIT | Nada. O evento continua pendente | Nada | Outro ciclo entrega |
| worker, depois do COMMIT | Aviso criado e evento entregue | Nada | Concluído |
| worker parado por horas | Transferências seguem normais | Nada | Os avisos atrasam e saem quando ele voltar |
| PostgreSQL cai | O que teve COMMIT confirmado volta com a recuperação do WAL | Recebe 503 e repete com a mesma chave | Igual às quedas da api |
| Observabilidade cai | Nada se perde no negócio; telemetria do período se perde | Nada | Operações seguem normais |
| Reconciliação interrompida | Nada | Nada | Roda de novo em 5 minutos |

## Reconciliação

- **O que compara:** as cinco consultas de [data/reconciliation.sql](data/reconciliation.sql).
  1. Saldo guardado na conta × soma dos lançamentos.
  2. Saldo impresso em cada linha do extrato × soma acumulada até ela.
  3. Lançamentos existentes × os que a transação exige.
  4. Soma de todas as contas × zero.
  5. Transferências e estornos concluídos × eventos gerados.
- **Quando roda:** ao iniciar o worker, a cada 5 minutos e sob demanda com `flowbank reconcile`, que termina com código 1 se houver divergência. `pg_try_advisory_xact_lock` impede duas execuções ao mesmo tempo.
- **Como lê:** em uma transação `REPEATABLE READ READ ONLY`. Todas as consultas veem o mesmo instante, então movimento em andamento não gera falso alarme.
- **Se encontrar diferença:** grava em `reconciliation_runs` e `reconciliation_findings` (até 1000 linhas por execução; `finding_count` guarda o total), registra log de erro e muda a métrica que dispara o alerta. **Não corrige nem bloqueia nada sozinha.** Uma divergência indica defeito ou acesso indevido; corrigir em silêncio esconderia a causa.
- **Quem corrige:** o operador, depois de achar a causa. Os lançamentos são a verdade; o saldo guardado é derivado deles.
