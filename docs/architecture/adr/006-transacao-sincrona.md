# ADR 006: Resultado imediato, sem estado pendente e sem saga

**Situação:** proposta, aguarda o dono

**Contexto.** É comum modelar transferências com estados como pendente e processando, resolvidos por um processo em segundo plano.

**Decisão.** A operação inteira acontece na requisição, em uma transação do banco. Só `completed` e `rejected` são gravados. "Estornada" é deduzida.

**Alternativas.** Responder 202 e processar depois: traria estados intermediários, dinheiro reservado e recuperação após quedas, sem ganho, pois a operação leva milissegundos. Saga: serve para coordenar bancos diferentes, e há um só.

**Consequências.** Não existe transação presa no meio. O usuário vê o resultado na hora. Integrar um banco real no futuro exigiria um estado pendente e a revisão deste ADR.
