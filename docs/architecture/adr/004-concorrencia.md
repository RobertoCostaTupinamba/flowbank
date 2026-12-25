# ADR 004: Travas explícitas em ordem fixa

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** entrou a trava do limite diário, sempre depois das contas.

**Contexto.** Duas transferências simultâneas não podem gastar o mesmo saldo, e A para B com B para A não pode travar.

**Decisão.** `READ COMMITTED` com `SELECT ... FOR UPDATE` nas duas contas, em ordem de `id`, e depois na linha do limite diário da pessoa. Cada comando espera no máximo 3 s (`statement_timeout`), a operação inteira 8 s, e uma transação parada é encerrada em 2 s. Até 3 tentativas em `40P01`, em `40001` e em `FB001`, quando o limite mudou depois de lido: sempre `ROLLBACK` e tudo de novo desde o começo.

**Alternativas.** `SERIALIZABLE`: dispensa pensar em travas, mas aborta transações sob disputa, justamente o caso da mesma carteira, e transforma repetição em rotina. Controle otimista por versão: o mesmo problema. `lock_timeout`: vale para cada trava, e a soma passava de 8 s. Fila por carteira: resolve, mas tira a resposta imediata.

**Consequências.** Operações na mesma carteira formam fila, e as demais seguem em paralelo. Um processo congelado atrasa os outros em até 2 s, sem fazê-los falhar. Quem escrever um caminho novo que trave contas tem de usar `ledger.Lock`.
