# ADR 004: Travas explícitas em ordem fixa

**Situação:** proposta, aguarda o dono

**Contexto.** Duas transferências simultâneas não podem gastar o mesmo saldo, e A para B com B para A não pode travar.

**Decisão.** `READ COMMITTED` com `SELECT ... FOR UPDATE` nas duas contas, em ordem de `id`. Espera máxima de 3 s. Até 3 tentativas em `40P01` e `40001`.

**Alternativas.** `SERIALIZABLE`: dispensa pensar em travas, mas aborta transações sob disputa, justamente o caso da mesma carteira, e transforma repetição em rotina. Controle otimista por versão: o mesmo problema. Fila por carteira: resolve, mas tira a resposta imediata.

**Consequências.** Operações na mesma carteira formam fila, e as demais seguem em paralelo. Quem escrever um caminho novo que trave contas tem de usar `ledger.Lock`.
