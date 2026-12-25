# ADR 005: Chave de idempotência na própria transação

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** a chave passou a valer para pedidos de depósito e de estorno, que não movem dinheiro na hora.

**Contexto.** O cliente pode repetir um pedido sem saber se o anterior concluiu. Dois pedidos iguais podem chegar juntos.

**Decisão.** `Idempotency-Key` obrigatória para transferir, pedir depósito e pedir estorno. A chave e o resumo do pedido são colunas do próprio registro criado, únicas por pessoa **e tipo de operação**. Uma trava por chave enfileira pedidos simultâneos. A resposta da repetição é remontada a partir do registro. Consultar pela chave diz ao usuário o que aconteceu com um pedido sem resposta. O navegador guarda as pendências em `localStorage`, por usuário.

**Alternativas.** Tabela separada com a resposta copiada e validade: mais uma tabela, uma limpeza e um instante em que a chave expira e o débito pode se repetir. Responder 409 ao segundo pedido simultâneo: obrigaria o cliente a tratar um caso a mais.

Guardar em `sessionStorage`: some ao fechar a aba, e a pessoa pagaria de novo com outra chave.

**Por que o tipo entra.** O crédito de um depósito e o movimento de um estorno usam como chave o id do pedido. Sem o tipo, um cliente que transferisse com esse id como chave impediria o próprio crédito ou estorno.

**Consequências.** A chave vale para sempre e não pode existir sem a transação, nem o contrário. Pedidos recusados antes de gravar não a consomem. Depois de um 5xx, só a consulta ou a repetição dizem o que houve. Confirmar em duas abas são duas intenções.
