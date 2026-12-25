# Decisões arquiteturais

O dono aprovou todas em 24/12/2026, menos as substituídas. Como o adendo mudou os objetivos, três foram substituídas, com o motivo no topo de cada uma, e o texto original foi mantido. As revistas dizem, na primeira linha, o que mudou.

Nas novas, "Motivo" separa o que é **requisito** do dono do que é **prática** de sistemas distribuídos que ele pediu.

| ADR | Decisão | Em relação à primeira proposta |
|---|---|---|
| [001](001-monolito-modular.md) | Monólito modular com api e worker | Substituída pela 012 |
| [002](002-dinheiro-em-centavos.md) | Dinheiro em centavos inteiros, só em real | Revista |
| [003](003-ledger.md) | Partidas dobradas com saldo mantido pelo banco | Revista |
| [004](004-concorrencia.md) | Travas explícitas em ordem fixa | Revista |
| [005](005-idempotencia.md) | Chave de idempotência na própria transação | Revista |
| [006](006-transacao-sincrona.md) | Resultado imediato, sem estado pendente e sem saga | Revista |
| [007](007-outbox-sem-broker.md) | Outbox no PostgreSQL, sem broker | Substituída pela 013 |
| [008](008-estorno.md) | Estorno pedido por quem recebeu, integral, em transação nova | Substituída pela 014 |
| [009](009-sessao-em-cookie.md) | Sessão no banco, em cookie HttpOnly | Revista |
| [010](010-rest-openapi.md) | REST com o contrato escrito antes do código | Revista |
| [011](011-observabilidade.md) | OpenTelemetry com um container de observabilidade | Revista |
| [012](012-nucleo-e-servicos.md) | Núcleo financeiro indivisível e três serviços ao redor | **Nova**, no lugar da 001 |
| [013](013-nats-jetstream.md) | NATS JetStream depois do outbox | **Nova**, no lugar da 007 |
| [014](014-estorno-com-aprovacao.md) | Estorno pedido por quem enviou e aprovado por administrador | **Nova**, no lugar da 008 |
| [015](015-auditoria-independente.md) | Auditoria em outro serviço, com diário encadeado e provas cruzadas | **Nova** |
| [016](016-risco-depois-do-fato.md) | Detecção de suspeitas depois do fato, sem bloquear | **Nova** |
| [017](017-provedor-e-webhook.md) | Provedor com origem finita e webhook com assinatura assimétrica | **Nova** |
| [018](018-segundo-fator-e-administradores.md) | Administradores separados, segundo fator e segunda pessoa | **Nova** |
| [019](019-limite-e-bloqueio-no-banco.md) | Limite diário e bloqueio garantidos no banco | **Nova** |
| [020](020-identidade-dos-servicos.md) | Cada serviço com identidade própria, sem confiar na rede | **Nova** |
| [021](021-saida-de-rede.md) | Só um container tem saída de rede | **Nova**, complementa a 020 |
| [022](022-endereco-de-pagamento.md) | O endereço de pagamento é calculado, não sorteado | **Nova**, complementa a 017 |

Depois de aceito, um ADR não é reescrito: uma decisão nova o substitui e aponta para ele.
