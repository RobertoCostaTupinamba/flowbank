# ADR 005: Chave de idempotência na própria transação

**Situação:** proposta, aguarda o dono

**Contexto.** O cliente pode repetir um pedido sem saber se o anterior concluiu. Dois pedidos iguais podem chegar juntos.

**Decisão.** `Idempotency-Key` obrigatória nas três rotas que movem dinheiro. A chave e o resumo do pedido são colunas de `transactions`, únicas por usuário. Uma trava por chave enfileira pedidos simultâneos. A resposta da repetição é remontada a partir da transação.

**Alternativas.** Tabela separada com a resposta copiada e validade: mais uma tabela, uma limpeza e um instante em que a chave expira e o débito pode se repetir. Responder 409 ao segundo pedido simultâneo: obrigaria o cliente a tratar um caso a mais.

**Consequências.** A chave vale para sempre e não pode existir sem a transação, nem o contrário. Pedidos recusados antes de gravar não a consomem.
