# ADR 006: Resultado imediato, sem estado pendente e sem saga

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** vale para transferência e para o movimento do estorno. O depósito tem estados, porque depende de outra empresa.

**Contexto.** É comum modelar transferências com estados como pendente e processando, resolvidos por um processo em segundo plano.

**Decisão.** A operação inteira acontece na requisição, em uma transação do banco. Só `completed` e `rejected` são gravados. "Estornada" é deduzida. O **pedido** de depósito e o de estorno têm estados próprios, em tabelas próprias; o movimento de dinheiro que eles produzem, não.

**Alternativas.** Responder 202 e processar depois: traria estados intermediários, dinheiro reservado e recuperação após quedas, sem ganho, pois a operação leva milissegundos. Saga: serve para desfazer passos em bancos diferentes. No depósito, só o último passo altera o core, então basta repetir e conferir.

**Consequências.** Não existe transação presa no meio. O usuário vê o resultado na hora. Uma saída de dinheiro para outra empresa exigiria reservar valor e a revisão deste ADR.
