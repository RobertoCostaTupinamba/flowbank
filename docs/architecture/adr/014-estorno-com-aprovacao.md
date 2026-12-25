# ADR 014: Estorno pedido por quem enviou e aprovado por administrador

**Situação:** aprovada pelo dono em 24/12/2026. Substitui o [ADR 008](008-estorno.md). É a resposta à pergunta 2 de [perguntas](../suposicoes-riscos-perguntas.md)

**Motivo:** requisito

**Contexto.** O adendo pede solicitação e aprovação de estorno. Na proposta anterior, quem recebeu devolvia por vontade própria.

**Decisão.** Quem enviou a outra pessoa pede, com motivo, em até 90 dias. Um administrador aprova até R$ 1.000,00; acima disso, dois diferentes. A última aprovação e o movimento são a mesma transação do banco. Sem saldo, só essa última aprovação é desfeita e o pedido continua pendente. A aprovação de quem deixou de ser administrador antes da decisão não conta. O banco recusa um pedido `approved` sem aprovações ou sem o movimento. Negar é definitivo. Quem recebeu é avisado do pedido e da decisão.

**Alternativas.** Exigir o aceite de quem recebeu: mais justo com essa pessoa, mas quem agiu de má-fé nunca aceitaria, e o estorno voltaria a depender dela. Duas aprovações sempre: mais seguro e mais lento para valores pequenos. Deixar a dívida quando não há saldo: contraria a regra de saldo negativo. Serviço de estornos separado: exigiria saga.

**Consequências.** Um administrador pode tirar dinheiro de quem recebeu sem ouvir essa pessoa. É o ponto mais discutível, contido pelo pedido obrigatório do cliente, pela segunda pessoa, pelo motivo e pela auditoria. Enviar e pedir de volta não rende nada: o estorno não devolve limite.
