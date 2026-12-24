# Decisões arquiteturais

Todas estão em **proposta** até o dono aprovar. Um ADR aceito não é reescrito: uma decisão nova o substitui e aponta para ele.

| ADR | Decisão |
|---|---|
| [001](001-monolito-modular.md) | Monólito modular com api e worker |
| [002](002-dinheiro-em-centavos.md) | Dinheiro em centavos inteiros, só em real |
| [003](003-ledger.md) | Partidas dobradas com saldo mantido pelo banco |
| [004](004-concorrencia.md) | Travas explícitas em ordem fixa |
| [005](005-idempotencia.md) | Chave de idempotência na própria transação |
| [006](006-transacao-sincrona.md) | Resultado imediato, sem estado pendente e sem saga |
| [007](007-outbox-sem-broker.md) | Outbox no PostgreSQL, sem broker |
| [008](008-estorno.md) | Estorno pedido por quem recebeu, integral |
| [009](009-sessao-em-cookie.md) | Sessão no banco, em cookie HttpOnly |
| [010](010-rest-openapi.md) | REST com o contrato escrito antes do código |
| [011](011-observabilidade.md) | OpenTelemetry com um container de observabilidade |
