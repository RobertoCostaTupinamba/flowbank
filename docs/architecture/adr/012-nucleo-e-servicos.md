# ADR 012: Núcleo financeiro indivisível e três serviços ao redor

**Situação:** aprovada pelo dono em 24/12/2026. Substitui o [ADR 001](001-monolito-modular.md)

**Motivo:** requisito para `provider` e `audit`; prática para `risk`

**Contexto.** O dono quer praticar sistemas distribuídos e ter segurança de primeira classe, preservando o ledger. Saldo, limite diário, bloqueio e lançamento precisam mudar no mesmo instante.

**Decisão.** O `core` guarda tudo que decide ou move dinheiro, em um banco só, e roda em três processos com papéis diferentes: `core-api`, `core-admin` e `core-worker`. Fora dele ficam `provider`, a origem externa; `audit`, que precisa estar fora do alcance de quem audita; e `risk`, que monta a própria visão a partir dos eventos.

**Alternativas.** Monólito modular: não dá auditoria independente. Só provedor e auditoria: atende a tudo que é exigido, com um serviço a menos; é a opção se o dono quiser menos peças. Um serviço por domínio: põe a rede entre o limite e o saldo, justamente onde um erro vira dinheiro. Comparação completa em [alternativas](../alternativas.md).

**Consequências.** Toda a dificuldade distribuída fica nas bordas. Com `provider`, `audit`, `risk` e o broker parados, transferências continuam. São nove containers em vez de quatro, e mais segredos para administrar. O `core` continua sendo um ponto único de parada.
