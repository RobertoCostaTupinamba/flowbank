# Regras financeiras

Este documento define o comportamento do dinheiro no FlowBank. Em caso de dúvida entre ele e outro texto, vale este. O mecanismo está em [data/core.sql](data/core.sql).

## As regras

"Onde fica" diz quem garante a regra mesmo que o resto do código erre. Cada teste foi escrito para **falhar quando a regra estiver quebrada**, não só para passar quando ela estiver certa. As dez primeiras são as obrigatórias do dono; as demais vêm do adendo.

| # | Regra | Mecanismo | Onde fica | Como um teste tenta quebrar |
|---|---|---|---|---|
| 1 | Nunca usar float para dinheiro | Inteiro em centavos: `BIGINT` no PostgreSQL, `INTEGER` estrito no SQLite, `int64` em Go, inteiro no JSON e no TypeScript | Banco e contrato | Digitar na tela 0,29, 1,15 e 4,35 e esperar 29, 115 e 435 no banco: com `parseFloat(x) * 100` truncado dariam 28, 114 e 434. Enviar `10.5`, `10.0` e `"10"` à API e esperar 422 |
| 2 | Não criar nem destruir saldo | Toda transação concluída tem exatamente dois lançamentos, −valor na origem e +valor no destino. `check_transaction` confere no COMMIT | Banco | Pela API, com três pessoas: depois de cada operação, conferir o saldo de **cada uma** contra o valor calculado no teste, e a soma. Isso pega o crédito na carteira errada, que tem lançamentos coerentes. No banco: gravar só um lado, valores diferentes ou um terceiro lançamento; o COMMIT tem de falhar |
| 3 | Impedir saldo negativo | A aplicação confere o saldo com a carteira travada; `wallet_not_negative` recusa o que passar | Transação e banco | 50 transferências simultâneas de R$ 3,00, **cada uma para uma carteira diferente**, saindo de carteira com R$ 10,00: 3 respostas 201, 47 respostas 422 `insufficient_funds`, **nenhum 5xx**, sobra R$ 1,00. Com um só destino, a trava do destino esconderia a falta da trava da origem |
| 4 | Requisição duplicada não gera débito duplicado | `UNIQUE (initiated_by, type, idempotency_key)` na própria transação, com trava por chave | Banco e transação | 50 requisições iguais ao mesmo tempo, divididas entre dois processos `core-api`: **50 respostas 201** com o mesmo `id`, uma transação, um débito. Reiniciar e repetir: mesmo `id`. Transferir usando como chave o id de um depósito e o de um pedido de estorno: o crédito e o estorno ainda acontecem |
| 5 | Transferências simultâneas da mesma carteira | `SELECT ... FOR UPDATE` nas duas contas, sempre em ordem de `id` | Transação | 1000 transferências cruzadas A→B e B→A: saldo final exato **e** `pg_stat_database.deadlocks` igual antes e depois. Só o resultado não basta, porque as novas tentativas escondem os deadlocks |
| 6 | Integridade do ledger | O saldo só muda por `INSERT` em `ledger_entries`; nenhum papel da aplicação tem `UPDATE` em `balance_cents` | Banco | Com tudo rodando, ler em `pg_stat_activity` que cada processo usa o próprio papel. Iniciar cada um com `core_owner` e esperar que se recuse. Com cada papel, tentar `UPDATE accounts SET balance_cents`; esperar 42501 |
| 7 | Rastrear todas as operações | Cada transação guarda autor, hora, chave, `trace_id` e resultado, inclusive as rejeitadas. O banco exige `trace_id`, confere o autor e **gera o evento sozinho** | Banco | Para cada tipo e para cada rejeição: enviar um `traceparent` conhecido e conferir na linha **e no diário da auditoria** o mesmo `trace_id`, autor e hora. No banco: `trace_id` nulo e transferência da carteira de Ana em nome de Bia têm de falhar |
| 8 | Não alterar histórico para estornar | `transactions` e `ledger_entries` recusam `UPDATE`, `DELETE` e `TRUNCATE`, inclusive do dono das tabelas | Banco | Tentar as três operações com todos os papéis e tentar desligar os gatilhos com os da aplicação. Comparar a linha original inteira antes e depois do estorno |
| 9 | Usar transação compensatória | O estorno é uma transação nova, espelho da original e ligada a ela. O banco confere o espelho, a aprovação e permite um só. Pedido aprovado sem o movimento não passa no COMMIT | Banco | 10 aprovações ao mesmo tempo: uma conclui, as demais recebem 409, um só crédito. Acima de R$ 1.000,00, dois administradores **diferentes** ao mesmo tempo, 30 vezes: sempre um movimento, nenhum pedido preso. Estorno competindo com 10 gastos do mesmo saldo: só um dos 11 conclui. Direto no banco: outro valor, sem aprovação, estorno de estorno, `approved` sem movimento |
| 10 | Falhas parciais e serviço indisponível | O dinheiro cabe em uma transação do banco. Todo o resto sai depois, por eventos | Transação | Para cada linha da [tabela de quedas](#quedas): provocar com os [pontos de parada](etapas.md#pontos-de-parada), consultar pela chave, repetir, conferir **exatamente um** débito, um evento, um aviso e uma linha no diário |
| 11 | Limite diário não pode ser furado | Uma linha por pessoa e dia em `daily_usage`, somada no próprio `INSERT` da transferência, com recusa se passar | Banco. O código acima de R$ 1.000,00, só no Go | Pessoa com segundo fator há mais de 24 horas e código recente: 50 transferências simultâneas de R$ 300,00 saindo de **três carteiras dela**, limite de R$ 5.000,00: 16 concluem, 34 recebem 422. Repetir sem a conferência do Go: ainda 16. Com uma carteira só, a trava da carteira esconderia a falha. As mesmas 50 **sem** código recente: 3 concluem, 47 recebem 403. Baixar o limite e virar o dia no meio de uma transferência: [resultados definidos](#limite-ou-dia-que-muda-no-meio) |
| 12 | Carteira bloqueada não envia | A transferência lê `frozen_at` com a carteira travada; `check_transaction` recusa no COMMIT | Transação e banco | 40 transferências com um bloqueio no meio: nenhuma concluída com hora posterior à do bloqueio. Depósito e recebimento continuam entrando |
| 13 | Depósito só com origem comprovada | Só `core_worker` cria depósito, uma vez por pedido, com o valor e a carteira do pedido | Banco | O mesmo webhook 20 vezes ao mesmo tempo credita uma vez; webhook e consulta ao provedor juntos, também. Assinatura de outra chave, corpo alterado e valor diferente não creditam. Com `core_api` e `core_admin`, criar depósito tem de falhar |
| 14 | Ninguém decide sozinho o que é sensível | Aprovação e segunda pessoa são conferidas por restrição e gatilho | Banco | A mesma pessoa confirma o próprio pedido; a mesma pessoa aprova duas vezes um estorno acima de R$ 1.000,00; cliente tenta agir como administrador; administrador conclui alerta sobre si mesmo: tudo falha. Pedido de desbloqueio ou de aumento anterior a uma proteção mais nova, com mais de 24 horas ou de administrador removido: não pode ser confirmado. **Três corridas**, com a transação do pedido ainda aberta quando a proteção roda: desbloqueio contra bloqueio novo, aumento contra limite baixado (pela pessoa e por administrador), e pedido contra remoção de quem pediu. A proteção espera, o pedido fica `cancelled` e a confirmação recebe 409. Tirar a trava faz as três falharem |
| 15 | O que o core apagar ou calar aparece | Diário independente, provas assinadas e conferência cruzada | Outro serviço | Como `core_owner`, apagar uma transferência inteira e ajustar os saldos: a reconciliação do core dá zero e **a auditoria acusa**. Gravar uma transação sem evento e reescrever o diário: também acusa |

**Limites conhecidos.** Os donos dos bancos e os superusuários podem desligar gatilhos. Contra isso, o banco não protege; a [auditoria](auditoria-e-risco.md) detecta depois. Quem controlar a máquina inteira controla tudo, inclusive as duas chaves. Por isso cada processo se recusa a iniciar com um papel que não seja o seu.

## Dinheiro

- **Moeda:** só real (BRL). Não existe coluna nem campo de moeda.
- **Unidade:** centavos inteiros. `1500` é R$ 15,00. Todo campo de dinheiro termina em `_cents`.
- **Por operação:** transferência de R$ 0,01 a R$ 1.000.000,00, sujeita ao limite diário; depósito de R$ 0,01 a R$ 10.000,00.
- **Saldo:** o limite técnico é 2^53 − 1 centavos, o maior inteiro exato do JavaScript.
- **Arredondamento:** não existe. Nenhuma operação divide ou multiplica valores. Se surgir uma, a regra precisa de um ADR antes do código.
- **Na tela:** o texto digitado vira centavos por manipulação de texto, nunca por `parseFloat`. Mais de duas casas decimais é erro de preenchimento.

## Partidas dobradas

O lançamento positivo aumenta o saldo da conta e o negativo diminui. Os dois lançamentos de uma transação somam zero, logo a soma de todas as contas também é sempre zero.

| Operação | Origem (−) | Destino (+) | Único processo que pode criar |
|---|---|---|---|
| Depósito | Conta `provider_settlement` | Carteira do cliente | `core-worker` |
| Transferência | Carteira de quem envia | Carteira de quem recebe | `core-api` |
| Estorno | Carteira de quem havia recebido | Carteira de quem havia enviado | `core-admin` |

A última coluna é imposta pelo banco: invadir um processo não dá acesso aos outros tipos de movimento.

`provider_settlement` é a única conta que pode ficar negativa. Seu saldo negativo é o total recebido do provedor, e a auditoria o compara com o que o provedor diz ter cobrado.

## Transferência passo a passo

Os passos 1 a 9 são uma única transação do banco em `READ COMMITTED`.

1. `BEGIN`. A conexão já traz os [limites de tempo](#limites-de-tempo).
2. `SELECT pg_advisory_xact_lock(hashtextextended(usuario || ':transfer:' || chave, 0))`. Requisições com a mesma chave passam uma por vez. É a [única trava nomeada](modelo-de-dados.md#travas-nomeadas) que o `core-api` pode usar.
3. Procura transação com `(initiated_by, type = 'transfer', idempotency_key)`. Se existir, encerra e responde conforme a [idempotência](#idempotência).
4. `SELECT ... FROM accounts WHERE id = ANY(...) ORDER BY id FOR UPDATE`. Trava as duas contas; lê dono, saldo e bloqueio atuais.
5. Se o destino é de outra pessoa, `lock_daily_transfers(usuario)` trava e devolve o uso de hoje e o limite.
6. Carteira bloqueada, sem saldo ou acima do limite, nesta ordem: grava a transação `rejected` com o motivo, faz COMMIT e responde 422.
7. Se a transferência leva o total do dia acima de R$ 1.000,00, confere o segundo fator e o código recente. Se faltar, `ROLLBACK` e 403: nada fica gravado. Fica por último para não pedir código a quem será recusado de qualquer modo.
8. Grava a transação `completed` e os dois lançamentos. Os gatilhos atualizam saldos, somam o limite e gravam o evento. A resposta é [lida](etapas.md#peças-comuns) aqui: se a leitura falhar, nada foi gravado.
9. `COMMIT`. O gatilho adiado confere a transação inteira.

**Ordem das travas, para todo o código:** pedido ou chave; depois contas, em ordem de `id`; por último, a linha do limite diário. Como todos seguem a mesma ordem, ninguém espera em círculo.

Se ainda assim o PostgreSQL devolver deadlock (`40P01`) ou falha de serialização (`40001`), ou se o banco recusar por limite (`FB001`) o que o passo 6 deixou passar, a aplicação faz `ROLLBACK` e refaz tudo desde o passo 1, no máximo 3 tentativas ao todo, com espera aleatória de 10 a 50 ms. Esgotadas as tentativas ou um dos limites abaixo, a resposta é 503 com `Retry-After: 1`.

### Limite ou dia que muda no meio

| O que acontece durante a transferência | Resultado |
|---|---|
| O limite é baixado depois do passo 5 | O banco recusa com `FB001`. A nova tentativa lê o limite novo: conclui, se couber, ou grava a rejeição e responde 422 |
| Passa da meia-noite | Vale o dia em que a tentativa **começou**, na leitura, na recusa e na soma. Ele fica em `business_day`, na transação. Uma nova tentativa começa de novo e usa o dia novo |

### Limites de tempo

| Limite | Valor | Onde | O que evita |
|---|---|---|---|
| Transação aberta e parada | 2 s | `idle_in_transaction_session_timeout`, na conexão | Um processo congelado segurar uma carteira, ou a conta do provedor, e parar todos os depósitos |
| Cada comando SQL, com a espera por travas | 3 s (`57014`) | `statement_timeout`, na conexão | Esperar sem fim |
| Espera por conexão livre | 2 s | Conjunto de conexões | Uma carteira disputada prender os outros usuários |
| Operação inteira, com novas tentativas | 8 s | Contexto em Go | Responder depois de o navegador desistir |
| Requisição HTTP | 10 s | Servidor | Conexões presas |
| Espera do navegador | 15 s | Frontend | Desistir antes de o servidor responder |

O primeiro é menor que o segundo de propósito: quem espera por um processo congelado consegue concluir, em vez de falhar. A reconciliação e a leitura da auditoria usam `statement_timeout` de 5 minutos.

### Relógio

Vale o relógio do banco, por `clock_timestamp()`, lido **depois** de obter as travas. Um prazo que venceu durante a espera está vencido. Exatamente no limite ainda vale; um microssegundo depois, não. A exceção é o dia do limite: é o do início da transação do banco, em America/Sao_Paulo, fixado uma vez por tentativa e gravado em `business_day`. Por isso `created_at` pode ser alguns segundos do dia seguinte. O dashboard também soma por `business_day`.

## Limite diário

| Pergunta | Resposta |
|---|---|
| O que conta | Transferências **concluídas** para carteiras de **outras pessoas** |
| O que não conta | Transferência entre carteiras próprias, rejeições, estornos e depósitos |
| De quem é | Da pessoa, somando todas as carteiras. Por carteira, bastaria criar mais uma |
| Valor inicial | R$ 5.000,00 |
| Qual dia | O dia de calendário em America/Sao_Paulo, pelo relógio do banco, [fixado no início](#limite-ou-dia-que-muda-no-meio). Zera à meia-noite |
| Quem baixa | A própria pessoa ou um administrador, na hora |
| Quem sobe | Um administrador pede e **outro** confirma. Vale na hora da confirmação. Se o limite for baixado antes dela, o pedido é [cancelado](seguranca.md#pedidos-que-esperam-outra-pessoa) |
| Efeito do estorno | Nenhum, dos dois lados. O estorno não devolve limite a quem enviou, para que enviar e estornar não vire um jeito de movimentar mais, e não gasta o de quem recebeu |
| Baixar abaixo do já usado | Permitido. Nada mais sai naquele dia |

**Por que transferências simultâneas não furam.** A soma do dia é uma única linha por pessoa. Cada transferência a trava antes de decidir e a soma dentro do próprio `INSERT`, no banco. A segunda espera a primeira e enxerga o valor já somado, mesmo saindo de outra carteira. Conferido sem trava, o mesmo teste deixou passar R$ 9.000,00 com limite de R$ 5.000,00.

**Código acima de R$ 1.000,00 no dia.** A transferência que leva o total do dia acima desse valor exige um código do aplicativo digitado nos últimos 5 minutos. Não passa desse total quem não ligou o segundo fator, nem quem o ligou, religou ou trocou **há menos de 24 horas**: sem essa espera, uma senha roubada bastaria para ligar um segundo fator e movimentar mais. Nada é gravado quando falta o código, e a chave continua livre para repetir. Este valor é conferido só no `core-api`; o que o banco garante sozinho é o limite diário.

**Depósitos** têm um teto próprio: R$ 10.000,00 **pedidos** por pessoa por dia, mesmo que não sejam pagos. Ele limita o dano de um provedor comprometido e não é ajustável por administrador. **Um pedido recusado ou vencido não devolve o teto:** quem pedir R$ 10.000,00 e não pagar só pede outro depósito no dia seguinte.

## Carteira bloqueada

O bloqueio impede a pessoa de **tirar** dinheiro. Não impede que ele entre, nem uma decisão de administrador.

| Situação | Resultado |
|---|---|
| Transferir a partir dela | Recusada: 422 `wallet_frozen`, registrada como rejeitada |
| Receber transferência | Entra. Quem envia não fica sabendo do bloqueio |
| Pedir depósito novo | Recusado: 422 `wallet_frozen` |
| Depósito já pedido | É creditado. O dinheiro já saiu da conta de origem |
| Estorno aprovado que **tira** dela | Acontece. O bloqueio serve, entre outras coisas, para o dinheiro ainda estar lá na hora do estorno |
| Estorno aprovado que **devolve** a ela | Acontece |
| Pedir estorno de algo enviado por ela | Permitido |
| Transferência no instante do bloqueio | As duas disputam a trava da carteira. Se a transferência travou primeiro, conclui, e o bloqueio vale em seguida. Se o bloqueio travou primeiro, ela é recusada. Não há meio-termo |

**Quem bloqueia:** um administrador, sozinho e na hora, porque é proteção. **Quem desbloqueia:** um administrador pede e outro confirma em até 24 horas; um bloqueio feito nesse intervalo cancela o pedido. **Motivo** é obrigatório nos dois, fica em `admin_actions`, que não pode ser apagada, e segue para a auditoria. O dono da carteira é avisado e vê "Bloqueada"; não vê o motivo. Bloquear uma carteira não bloqueia as outras da mesma pessoa.

## Depósito

O dinheiro só nasce em contas fictícias do provedor, criadas na instalação e com saldo finito: duas com R$ 100.000,00 e uma com R$ 50,00, para se ver a recusa. O operador repõe com `flowbank provider account fund <conta> <centavos>`.

1. A pessoa pede um valor. O `core-api` grava o pedido, `requested`, e responde 202.
2. O `core-worker` cria a cobrança no provedor, com o id do pedido como referência. Repetir devolve a mesma cobrança. Guarda o endereço de pagamento: `awaiting_payment`.
3. A pessoa abre a página do provedor, escolhe uma conta fictícia e paga ou recusa.
4. O provedor debita a conta fictícia e grava o webhook na mesma transação, depois o envia assinado.
5. O `core-worker` confere a assinatura e o prazo, grava em `webhook_inbox` e responde. Em seguida processa: confere de novo e credita.

**O que vale no provedor.** Uma cobrança vence 24 horas depois de criada. Paga, recusada e vencida são finais: a página informa e não aceita outro pagamento. Se a conta escolhida não tem saldo, a página avisa, a cobrança continua aberta e a pessoa escolhe outra. Só o operador devolve uma cobrança paga, e ela continua com a data do pagamento. Recusada ou vencida não tem essa data.

| Situação | O que acontece |
|---|---|
| Webhook repetido | `webhook-id` já existe: responde sucesso e não faz nada. Mesmo com outro id, o pedido já creditado não credita de novo |
| Assinatura inválida | 401; nada é gravado, só o contador de recusas sobe e dispara alerta |
| Mais de 5 minutos entre a assinatura e a chegada | 400. O provedor assina de novo a cada tentativa; uma cópia guardada por alguém não serve |
| Fora de ordem: "pago" depois de "vencido" ou "recusado" | Credita. O nosso provedor não faz isso, mas um de verdade pode fazer. O dinheiro saiu da origem, e só o provedor sabe disso |
| Fora de ordem: "vencido" depois de "pago" | Ignorado. `credited` é final |
| Aviso antes de o core guardar a cobrança | Funciona: a ligação é pela referência, que é o id do pedido |
| Valor diferente do pedido | Não credita. Vai para `under_review` e alerta. Um administrador encerra com motivo; a devolução é feita no terminal do provedor. Nenhum administrador credita |
| Referência desconhecida | Vai para mensagens mortas e alerta |
| Webhook nunca chega | O `core-worker` consulta o provedor a cada 2 minutos na primeira hora e a cada 10 depois, até uma situação final, que vem no máximo com o vencimento. A resposta segue o mesmo caminho do webhook |
| Provedor diz que não conhece a cobrança já criada | Vai para `under_review` e alerta: o provedor perdeu dados |
| Provedor fora do ar | O pedido espera. **O core nunca declara vencido por conta própria**: só o provedor sabe se foi pago |
| Carteira bloqueada no meio | Credita |

## Estorno

| Pergunta | Resposta |
|---|---|
| Quem pede | Quem **enviou** a transferência, com motivo, em até 90 dias (2160 horas) |
| O que pode ser pedido | Transferência concluída para **outra pessoa**, sempre inteira. Depósito, estorno e transferência entre carteiras próprias, não: 422 `not_reversible`. Nesse último caso basta transferir de volta |
| Quem aprova | Um administrador até R$ 1.000,00; **dois diferentes** acima disso. Cada um digita um código recente |
| A mesma pessoa pode pedir e aprovar? | Não. Administrador não tem carteira, então não envia, não pede e não é parte. O banco impede os dois papéis na mesma conta |
| Quem recebeu | É avisado do pedido e da decisão. Não decide |
| Prazo para decidir | 7 dias. Depois vence, e a pessoa pode pedir de novo dentro dos 90 dias. Pedido fora do prazo dá 409 mesmo que o `core-worker` ainda não o tenha marcado como vencido |
| Negado | É definitivo e exige motivo, que a pessoa vê |
| Sem saldo na hora da aprovação | A aprovação que faria o movimento é desfeita: 422 `insufficient_funds`. O pedido continua pendente, com a primeira aprovação, se houver, e pode ser aprovado depois. Nenhum saldo fica negativo e não se cria dívida |
| Carteira bloqueada na hora | Não impede, de nenhum dos lados |
| Duas aprovações simultâneas | A primeira trava o pedido. A segunda espera: se ele já foi decidido, recebe 409; se faltava uma pessoa e é outra, completa. Um só movimento |
| Quem aprovou deixa de ser administrador antes da decisão | A aprovação dele deixa de contar; falta outra pessoa |
| Pedido repetido | Um por transferência. O segundo, com outra chave, recebe 409 `reversal_exists` |
| O que muda na original | Nada. A tela mostra "Estornada" |

A aprovação final e o movimento do dinheiro são **a mesma transação**: não existe estorno aprovado e não executado, e o banco recusa no COMMIT quem tentar gravar um.

O administrador decide sem ouvir quem recebeu. É o ponto mais discutível desta regra; veja o [ADR 014](adr/014-estorno-com-aprovacao.md).

## Idempotência

| Ponto | Definição |
|---|---|
| Onde é exigida | `POST /transfers`, `POST /deposits` e `POST /transactions/{id}/reversal-requests`. Sem o cabeçalho, ou se ele não for UUID, 400 |
| Escopo | Pessoa + tipo de operação + chave, no banco, na busca e na consulta. Sem o tipo, uma transferência feita com o id de um depósito como chave impediria o crédito dele |
| Validade | Não expira, porque a chave é uma coluna do próprio registro |
| O que a consome | Só o que grava: transação concluída ou rejeitada, pedido de depósito, pedido de estorno. Os demais 4xx não consomem. **Em 5xx e em falha de rede o resultado é desconhecido** |
| Mesma chave, mesmo pedido | Mesmo código HTTP, mesmo registro e cabeçalho `Idempotent-Replayed: true`. O corpo mostra a situação atual |
| Mesma chave, pedido diferente | 422 `idempotency_key_reused`. Nada é executado |
| Duas iguais ao mesmo tempo | A segunda espera a primeira terminar e devolve o mesmo resultado |
| Tentar de novo após rejeição | Exige chave nova |

**Comparação do pedido.** `request_hash` é o SHA-256 dos campos já validados, com `\n` entre eles: `transfer`, origem, destino, valor, descrição (vazia se nula); `deposit`, carteira, valor; ou `reversal`, id da original, motivo. UUIDs em minúsculas.

Nas aprovações não há chave: aprovar duas vezes já dá 409, e a tela mostra a decisão registrada.

### Regra para o frontend

**Guardar.** A chave nasce quando a pessoa confirma a operação. Antes de enviar, o frontend grava em `localStorage` uma entrada por operação, com o id do usuário e a chave no nome: chave, rota, corpo, hora e identificação do último envio. Pode haver várias pendências, cada uma com a sua chave. O botão fica desabilitado até o resultado.

| Situação | O que o frontend faz |
|---|---|
| 201, 202, 400, 404, 409, 422 ou 403 que não peça código | Resultado definitivo desta tentativa: mostra e apaga a pendência. Em `second_factor_too_new`, mostra também quando o teto acaba |
| 403 `step_up_required` | Pede o código e envia de novo com a mesma chave |
| 429 ao digitar o código | Mantém a pendência, mostra o tempo de `Retry-After` e não reenvia sozinho |
| Falha de rede, 15 s sem resposta ou 5xx | Repete com a mesma chave até 3 vezes (após 1, 2 e 4 s). Depois mostra "Não sabemos se a operação foi concluída", com "Verificar" e "Enviar de novo" |
| 401 | Esta tentativa não foi processada, **mas uma anterior pode ter sido**. Mantém a pendência e pede login |
| A mesma pessoa entra de novo, ou reabre o app | Consulta cada pendência pela chave. Encontrou: mostra o resultado e apaga. Não encontrou: pergunta se quer enviar de novo; nunca reenvia sozinho |
| Outra pessoa entra | Não mostra nem envia pendências alheias. Elas continuam guardadas para a dona |
| Desistir | Só depois de consultar a chave |

**Consultar.** `GET` em `/transactions`, `/deposits` ou `/reversal-requests` com `?idempotency_key=<chave>` devolve o registro ou uma lista vazia. Lista vazia só é conclusiva 15 s depois do último envio; antes disso a tela mostra "Verificando".

**Enviar de novo** usa sempre a mesma chave, então não há risco de pagar duas vezes. **Confirmar em duas abas são duas intenções**, com dois débitos. Para reduzir o engano, os formulários mostram as pendências.

## Estados

| Registro | Estados | Finais |
|---|---|---|
| Transação | `completed`, `rejected`. Nasce em um deles e nunca muda. "Estornada" é deduzido | Os dois |
| Depósito | `requested` → `awaiting_payment` → `credited`, `declined`, `expired` ou `under_review` → `closed` | `credited`, `closed` |
| Pedido de estorno | `pending` → `approved`, `denied` ou `expired` | Os três |
| Ato com segunda pessoa | `pending` → `applied`, `denied`, `cancelled` (veio uma proteção mais nova, ou quem pediu foi removido) ou `expired` (24 horas) | Os quatro |

## Quedas

| Onde cai | O que fica gravado | Resultado |
|---|---|---|
| `core-api`, antes do COMMIT | Nada. O PostgreSQL desfaz e solta as travas | Repetir com a mesma chave executa uma vez |
| `core-api`, com o COMMIT em curso ou a resposta do banco perdida | Tudo ou nada, sem saber qual | Repetir com a mesma chave: devolve o que gravou ou executa |
| `core-api`, depois do COMMIT e antes da resposta | Tudo | Repetir devolve a mesma transação |
| Qualquer processo congela com contas travadas | Nada. Após 2 s o PostgreSQL encerra a sessão | Os demais esperam até 2 s e concluem |
| `core-admin`, no meio de uma aprovação | Nada, nem a aprovação | O pedido continua pendente; aprovar de novo |
| `core-worker`, depois de criar a cobrança e antes de guardá-la | O pedido segue `requested` | Cria de novo; o provedor devolve a mesma cobrança, com o [mesmo endereço](contratos-eventos.md#endereço-de-pagamento) |
| `core-worker`, no meio de um webhook | O webhook, com a tentativa já contada | Processa de novo; após 8 quedas vai para mensagens mortas, e os demais seguem |
| `core-worker`, entre publicar e anotar que publicou | O evento sai de novo | O broker descarta a cópia em até 2 minutos; depois disso, o consumidor a reconhece pelo id |
| `core-worker` parado | Transferências e estornos seguem. Depósitos, avisos, auditoria e risco atrasam | Tudo sai quando ele voltar |
| `provider` cai | Pedidos esperam | O core consulta quando ele voltar |
| O arquivo do `provider` se perde | O que já foi creditado no core | Pedidos em aberto vão para `under_review`. A auditoria acusa créditos sem cobrança, e é verdade: a origem deles sumiu. Não há recuperação sem backup |
| `provider`, entre debitar a origem e avisar | O webhook, gravado junto com o débito | Envia quando voltar; o core também consulta |
| NATS cai | Eventos ficam em `outbox_events` | Publica na ordem quando voltar |
| NATS perde os dados | O diário e o banco | `flowbank core republish --from <seq>`; a auditoria acusa a lacuna até lá |
| `audit` cai, ou só o banco dele | Eventos ficam no broker, sem limite de entregas | Continua de onde parou; o alerta de atraso dispara. Sem o banco, ele não confirma nenhum evento e a conferência sai com "não conferiu" |
| `audit`, entre assinar uma prova e enviá-la | A prova, no banco dele | Envia ao voltar; o core ignora repetida |
| `core-worker`, entre numerar e publicar | O número, já gravado | Publica com o mesmo número |
| `risk` cai | Nada do núcleo | Continua de onde parou |
| `risk` perde o arquivo | Nada do núcleo | Recusa-se a iniciar, porque os eventos já confirmados não voltariam sozinhos. O operador [recria o leitor](operacao.md#refazer-o-risk), e ele relê tudo; alertas repetidos têm o mesmo id e não duplicam |
| Evento que derruba `audit`, `risk` ou os avisos | O broker conta cada entrega, mesmo se o processo morrer | Na 9ª entrega vai para mensagens mortas. Nos avisos, cada queda leva o `core-worker` inteiro, até oito vezes: publicação e depósitos param por alguns segundos em cada uma. No `audit` isso não ocorre: ele guarda o texto recebido sem interpretá-lo |
| PostgreSQL do core cai | O que teve COMMIT confirmado volta com a recuperação do WAL | 503 enquanto isso |
| Observabilidade cai | Nada se perde no negócio | Operações seguem normais |

## Reconciliação

Há três conferências, de alcance crescente.

| Conferência | Quem faz | Compara | Quando |
|---|---|---|---|
| Interna | `core-worker` | As oito consultas de [data/reconciliation.sql](data/reconciliation.sql): saldos, extrato, lançamentos, soma zero, eventos, depósitos, estornos e os dois usos diários | Ao iniciar, a cada 5 minutos e com `flowbank core reconcile` |
| Core × diário | `audit` | Cada transação do banco com a cópia no diário, nos dois sentidos; saldos com a soma das transações; lacunas | A cada 5 minutos e com `flowbank audit compare` |
| Core × provedor | `audit` | Cada cobrança paga com o depósito creditado, nos dois sentidos, em quantidade e valor | A cada 5 minutos e com `flowbank audit compare` |

- **Como lê o core:** em uma transação `REPEATABLE READ READ ONLY`, então movimento em andamento não gera falso alarme.
- **Atraso não é divergência.** Falta que se explica por algo ainda em trânsito é atraso, e some sozinha. O que se explica assim está em [auditoria](auditoria-e-risco.md#atraso-ou-divergência).
- **Códigos de saída dos comandos:** 0, conferiu e tudo bate; 1, há divergência; 2, não conferiu, por erro ou porque outra execução estava em andamento; 3, sem divergência, mas há atraso. Um teste só passa com 0. `make verify` reúne [todas as conferências](operacao.md#conferir-sem-o-grafana).
- **Se encontrar diferença:** registra, muda a métrica e dispara o alerta. **Não corrige nem bloqueia nada sozinha.** Corrigir em silêncio esconderia a causa.
- **Quem corrige:** depende do que está errado, sempre depois de achar a causa.
  - *Saldo derivado, com os lançamentos certos:* o operador recalcula pelo [procedimento](operacao.md#corrigir-um-saldo-derivado).
  - *Lançamento, transação ou diferença com o diário ou com o provedor:* a decisão é do dono; não há procedimento pronto.
