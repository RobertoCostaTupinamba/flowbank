# ADR 008: Estorno pedido por quem recebeu, integral, em transação nova

**Situação:** substituída pelo [ADR 014](014-estorno-com-aprovacao.md), porque o dono pediu solicitação e aprovação, e agora existem administradores. O texto abaixo é o original.

**Contexto.** O pedido fala em "transações elegíveis" sem dizer quem pede nem o que é elegível.

**Decisão.** Quem recebeu devolve o valor inteiro, em até 90 dias, uma única vez. É uma transação nova, espelho da original, que não muda. Sem saldo, é rejeitada e pode ser tentada depois.

**Alternativas.** Quem enviou estornar sozinho: permitiria pagar e tomar de volta. Quem enviou pedir e o outro aceitar: justo, mas acrescenta estado pendente, prazo e telas. Operador decidir: exige papéis de acesso e área administrativa. Deixar saldo negativo quando o valor foi gasto: contraria a regra de saldo.

**Consequências.** O banco também confere que quem pede é quem recebeu; se a resposta à pergunta 2 for outra, essa conferência muda junto, por migração. Ninguém perde dinheiro contra a vontade. Quem enviou por engano depende da boa vontade do outro, como em uma transferência real já concluída.
