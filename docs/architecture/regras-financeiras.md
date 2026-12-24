# Regras financeiras

Este documento define o comportamento do dinheiro no FlowBank. Em caso de dúvida entre ele e outro texto, vale este. O mecanismo está em [data/schema.sql](data/schema.sql).

## As dez regras obrigatórias

"Onde fica" diz quem garante a regra mesmo que o resto do código erre. Cada teste foi escrito para **falhar quando a regra estiver quebrada**, não só para passar quando ela estiver certa.

| # | Regra | Mecanismo | Onde fica | Como um teste tenta quebrar |
|---|---|---|---|---|
| 1 | Nunca usar float para dinheiro | Inteiro em centavos: `BIGINT` no banco, `int64` em Go, inteiro no JSON e no TypeScript | Banco e contrato | Digitar na tela 0,29, 1,15 e 4,35 e esperar 29, 115 e 435 no banco: com `parseFloat(x) * 100` truncado dariam 28, 114 e 434. Enviar `10.5`, `10.0` e `"10"` à API e esperar 422 |
| 2 | Não criar nem destruir saldo | Toda transação concluída tem exatamente dois lançamentos, −valor na origem e +valor no destino. O gatilho `check_transaction` confere no COMMIT | Banco | Pela API, com três pessoas: depois de cada operação, conferir o saldo de **cada uma** contra o valor calculado no teste, e a soma. Isso pega o crédito na carteira errada, que tem lançamentos coerentes. No banco: gravar só um lado, valores diferentes ou um terceiro lançamento; o COMMIT tem de falhar |
| 3 | Impedir saldo negativo | A aplicação confere o saldo com a carteira travada; `wallet_not_negative` recusa o que passar | Transação e banco | 50 transferências simultâneas de R$ 3,00, **cada uma para uma carteira diferente**, saindo de carteira com R$ 10,00: 3 respostas 201, 47 respostas 422 `insufficient_funds`, **nenhum 5xx**, sobra R$ 1,00. Com um só destino, a trava do destino esconderia a falta da trava da origem. Repetir misturando estornos que saem da mesma carteira |
| 4 | Requisição duplicada não gera débito duplicado | `UNIQUE (initiated_by, idempotency_key)` na própria transação, com trava por chave | Banco e transação | 50 requisições iguais ao mesmo tempo, divididas entre dois processos `api`: **50 respostas 201** com o mesmo `id`, uma transação, um débito. Reiniciar a `api` e repetir: mesmo `id` |
| 5 | Transferências simultâneas da mesma carteira | `SELECT ... FOR UPDATE` nas duas contas, sempre em ordem de `id` | Transação | 1000 transferências cruzadas A→B e B→A: saldo final exato **e** `pg_stat_database.deadlocks` igual antes e depois. Só o resultado não basta, porque as novas tentativas escondem os deadlocks |
| 6 | Integridade do ledger | O saldo só muda por `INSERT` em `ledger_entries`: o gatilho `apply_entry` atualiza a conta, e o papel da aplicação não tem `UPDATE` em `balance_cents` | Banco | Com `api` e `worker` rodando, ler em `pg_stat_activity` que as conexões deles usam `flowbank_app`. Iniciar cada um com `flowbank_owner` e esperar que se recuse. Com `flowbank_app`, tentar `UPDATE accounts SET balance_cents`; esperar erro 42501 |
| 7 | Rastrear todas as operações | Cada transação guarda quem pediu, quando, a chave, o `trace_id` e o resultado, inclusive as rejeitadas por saldo. O banco exige `trace_id` e confere que quem pediu é o dono da carteira que paga (no depósito, da que recebe) | Banco | Para depósito, transferência, estorno e rejeição: enviar um `traceparent` conhecido e conferir na linha gravada o `trace_id` igual, o autor, a chave e a hora. No banco: `trace_id` nulo e transferência da carteira de Ana em nome de Bia têm de falhar |
| 8 | Não alterar histórico para estornar | `transactions` e `ledger_entries` recusam `UPDATE`, `DELETE` e `TRUNCATE`, inclusive do dono das tabelas | Banco | Tentar as três operações com os dois papéis. Com `flowbank_app`, tentar desligar os gatilhos e esperar 42501. Comparar a linha original inteira antes e depois do estorno |
| 9 | Usar transação compensatória | O estorno é uma transação nova, espelho da original e ligada a ela. O banco confere o espelho e permite um só estorno concluído | Banco | 20 estornos ao mesmo tempo: um conclui, os demais recebem 409. Um estorno competindo com 10 gastos do mesmo saldo: só um dos 11 conclui e o saldo fica em zero. Direto no banco, porque a API não recebe valor: estorno com outro valor e estorno de estorno |
| 10 | Falhas parciais e serviço indisponível | Tudo que é dinheiro cabe em uma transação do banco. O aviso sai depois, pelo outbox | Transação | Para cada linha da [tabela de quedas](#quedas-do-processo): provocar a queda com os [pontos de parada](etapas.md#pontos-de-parada), consultar pela chave, repetir com a mesma chave, conferir **exatamente um** débito, um evento e um aviso, e reconciliar. A resposta do COMMIT perdida é provocada pelo proxy de teste; o PostgreSQL é morto de verdade, com carga em andamento |

**Limites conhecidos.** O dono das tabelas (`flowbank_owner`) e o superusuário podem desligar gatilhos. Contra eles o banco não protege, e a reconciliação só detecta alterações **incoerentes**: quem apagar uma transferência inteira e ajustar os dois saldos não será percebido. Por isso a `api` e o `worker` se recusam a iniciar se não estiverem com o papel `flowbank_app`, e `flowbank_owner` serve só para a migração e para a [correção manual](operacao.md#corrigir-um-saldo-derivado). Encadear os registros por hash foi descartado: quem tem esse acesso também recalcularia os hashes.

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

1. `BEGIN`. A conexão já traz os [limites de tempo](#limites-de-tempo).
2. `SELECT pg_advisory_xact_lock(hashtextextended(usuario || ':' || chave, 0))`. Requisições com a mesma chave passam uma por vez.
3. Procura transação com `(initiated_by, idempotency_key)`. Se existir, encerra e responde conforme a seção de idempotência.
4. `SELECT ... FROM accounts WHERE id = ANY(...) ORDER BY id FOR UPDATE`. Trava as duas contas e lê os saldos já atualizados. Confere dono, tipo e, no estorno, se já houve estorno e se o prazo não passou.
5. Sem saldo na carteira de origem: grava a transação `rejected`, faz COMMIT e responde 422.
6. Com saldo: grava a transação `completed`, os dois lançamentos e, em transferência ou estorno, o evento.
7. `COMMIT`. O gatilho adiado confere a transação inteira.

### Transferências cruzadas

A para B e B para A travam as contas na mesma ordem, a do `id`. Uma espera a outra por milissegundos e nenhuma forma ciclo. Depósitos entram na mesma regra, com a conta do sistema.

Se ainda assim o PostgreSQL devolver deadlock (`40P01`) ou falha de serialização (`40001`), a aplicação refaz a transação inteira, até 3 tentativas, com espera aleatória de 10 a 50 ms. Repetir é seguro porque a tentativa anterior foi desfeita. Esgotadas as tentativas ou um dos limites abaixo, a resposta é 503 com `Retry-After: 1`. O usuário nunca vê um erro de deadlock.

### Limites de tempo

| Limite | Valor | Onde | O que evita |
|---|---|---|---|
| Transação aberta e parada | 2 s | `idle_in_transaction_session_timeout`, na conexão | Uma `api` congelada segurar uma carteira, ou a conta do sistema, e parar os depósitos de todos |
| Cada comando SQL, com a espera por travas | 3 s (`57014`) | `statement_timeout`, na conexão | Esperar sem fim. Substitui o limite por trava, que se somava: chave e duas contas chegavam a 8 s |
| Espera por conexão livre | 2 s | Conjunto de conexões | Uma carteira disputada ocupar todas as conexões e prender os outros usuários |
| Operação inteira, com novas tentativas | 8 s | Contexto em Go | Responder depois de o navegador desistir |
| Requisição HTTP | 10 s | Servidor | Conexões presas |
| Espera do navegador | 15 s | Frontend | Desistir antes de a `api` responder |

O primeiro é menor que o segundo de propósito: quem espera por uma `api` congelada consegue concluir, em vez de falhar. A reconciliação lê o histórico inteiro e usa `statement_timeout` de 5 minutos só na sua transação.

### Relógio

Vale o relógio do banco. `created_at` e o prazo de estorno usam `clock_timestamp()`, lido **depois** de obter as travas: um estorno que venceu durante a espera é recusado. Exatamente 90 dias (2160 horas) ainda vale; um microssegundo depois, não. O dia de uma transação, no extrato e no dashboard, é o de `created_at` em America/Sao_Paulo.

## Idempotência

| Ponto | Definição |
|---|---|
| Onde é exigida | `POST /deposits`, `POST /transfers` e `POST /transactions/{id}/reversal`. Sem o cabeçalho, ou se ele não for UUID, 400 |
| Escopo | Usuário + chave. Vale entre rotas: a mesma chave não serve para um depósito e depois uma transferência. Usuários diferentes podem usar chaves iguais |
| Validade | Não expira, porque a chave é uma coluna da própria transação |
| O que a consome | Só o que grava transação: `completed` e `rejected`. Os demais 4xx não consomem. **Em 5xx e em falha de rede o resultado é desconhecido:** a transação pode ter sido gravada antes de a resposta se perder |
| Mesma chave, mesmo pedido | Mesmo código HTTP (201, ou 422 se foi rejeitada), mesma transação e cabeçalho `Idempotent-Replayed: true`. O corpo é montado na hora: `reversible` e `reversed_by_transaction_id` podem refletir um estorno posterior |
| Mesma chave, pedido diferente | 422 `idempotency_key_reused`. Nada é executado |
| Duas iguais ao mesmo tempo | A segunda espera a primeira terminar e devolve o mesmo resultado. Não há resposta "em andamento" |
| Tentar de novo após rejeição | Exige chave nova. A chave antiga repete a rejeição, mesmo que agora haja saldo |

**Comparação do pedido.** `request_hash` é o SHA-256 dos campos já validados, com `\n` entre eles: `deposit`, carteira, valor; ou `transfer`, origem, destino, valor, descrição (vazia se nula); ou `reversal`, id da original. UUIDs em minúsculas. Espaços no JSON e ordem dos campos não importam.

### Regra para o frontend

**Guardar.** A chave nasce quando o usuário confirma a operação. Antes de enviar, o frontend grava em `localStorage`, em uma lista separada por id de usuário: chave, rota, corpo e hora do último envio. Pode haver várias pendências, cada uma com a sua chave. O botão fica desabilitado até o resultado.

| Situação | O que o frontend faz |
|---|---|
| 201, 400, 403, 404, 409 ou 422 | Resultado definitivo desta tentativa: mostra e apaga a pendência. |
| Falha de rede, 15 s sem resposta ou 5xx | Repete com a mesma chave até 3 vezes (após 1, 2 e 4 s). Depois mostra "Não sabemos se a operação foi concluída", com "Verificar" e "Enviar de novo" |
| 401 | Esta tentativa não foi processada, **mas uma anterior pode ter sido**. Mantém a pendência e pede login |
| Mesmo usuário entra de novo, ou reabre o app | Consulta cada pendência pela chave. Encontrou: mostra o resultado e apaga. Não encontrou: pergunta se quer enviar de novo; nunca reenvia sozinho |
| Outro usuário entra | Não mostra nem envia pendências de outra pessoa. Elas continuam guardadas para o dono |
| Desistir | Só depois de consultar a chave |

**Consultar.** `GET /v1/transactions?idempotency_key=<chave>` devolve a transação ou uma lista vazia. Lista vazia só é conclusiva 15 s depois do último envio, porque até lá o pedido ainda pode estar em execução; antes disso a tela mostra "Verificando".

**Enviar de novo** usa sempre a mesma chave, então não há risco de pagar duas vezes. **Confirmar em duas abas são duas intenções**, com duas chaves e dois débitos. Para reduzir o engano, os formulários de pagamento mostram as pendências do usuário.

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
| api, com o COMMIT em curso ou a resposta do banco perdida | Tudo ou nada, sem saber qual | Recebe 503 ou nada; repete com a mesma chave | Se gravou, devolve a mesma transação; se não, executa |
| api, depois do COMMIT e antes da resposta | Tudo | Repete com a mesma chave | Devolve a mesma transação |
| api congela, sem cair, com contas travadas | Nada. Após 2 s o PostgreSQL encerra a sessão e solta as travas | Repete com a mesma chave | Executa uma vez. Os demais esperam até 2 s e concluem |
| worker, antes de concluir a entrega | A tentativa, já contada ao reservar o evento. O aviso não | Nada | O evento volta na hora marcada |
| worker, sempre no mesmo evento | As tentativas | Nada | Após 8 quedas o evento fica morto. Os demais saem normalmente entre uma queda e outra |
| worker, depois de concluir a entrega | Aviso criado e evento entregue | Nada | Concluído |
| worker parado por horas | Transferências seguem normais | Nada | Os avisos atrasam e saem quando ele voltar. A `api` percebe o atraso e o alerta dispara |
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
- **Quando roda:** ao iniciar o worker, a cada 5 minutos e sob demanda com `flowbank reconcile`. `pg_try_advisory_xact_lock` impede duas execuções ao mesmo tempo.
- **Códigos de saída do comando:** 0, conferiu e tudo bate; 1, há divergência; 2, não conferiu, por erro ou porque outra execução estava em andamento. Um teste só passa com 0.
- **Como lê:** em uma transação `REPEATABLE READ READ ONLY`. Todas as consultas veem o mesmo instante, então movimento em andamento não gera falso alarme.
- **Se encontrar diferença:** grava em `reconciliation_runs` e `reconciliation_findings` (até 1000 linhas por execução; `finding_count` guarda o total), registra log de erro e muda a métrica que dispara o alerta. **Não corrige nem bloqueia nada sozinha.** Uma divergência indica defeito ou acesso indevido; corrigir em silêncio esconderia a causa.
- **Quem corrige:** depende do que está errado, sempre depois de achar a causa.
  - *Saldo derivado* (verificações 1 e 2, com os lançamentos certos): o operador recalcula pelo [procedimento](operacao.md#corrigir-um-saldo-derivado). Nenhum lançamento muda de valor.
  - *Lançamento ou transação* (verificação 3): é o histórico que está errado. A decisão é do dono; não há procedimento pronto.
  - *Evento ausente* (verificação 5): nenhum saldo está errado, só faltou um aviso. Corrigir a causa.
  - *Soma diferente de zero* (verificação 4): é consequência de uma das outras.
