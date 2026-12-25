# ADR 019: Limite diário e bloqueio garantidos no banco

**Situação:** aprovada pelo dono em 24/12/2026

**Motivo:** requisito

**Contexto.** Transferências simultâneas de carteiras diferentes da mesma pessoa poderiam, cada uma, ver espaço no limite e juntas ultrapassá-lo. Um bloqueio pode chegar no meio de uma transferência.

**Decisão.** O limite é por pessoa, em uma linha por dia que a transferência trava e soma na própria transação. O bloqueio é uma coluna da carteira, lida com ela travada. O banco recusa os dois casos mesmo que o Go esqueça de conferir. Só conta o que sai para outras pessoas. Baixar vale na hora e cancela um aumento em aberto; subir e desbloquear exigem duas pessoas. O dia é fixado no início de cada tentativa e gravado na transação. O valor que pede código, R$ 1.000,00, fica só no Go: ele depende da sessão, que o banco não conhece.

**Alternativas.** Somar as transferências do dia a cada pedido: sem trava, deixa passar; conferido, saíram R$ 9.000,00 de um limite de R$ 5.000,00. Limite por carteira: basta criar outra. Contador no Redis: outra fonte de verdade, fora da transação. Serviço de limites: o mesmo, com rede no meio.

**Consequências.** As transferências de uma mesma pessoa passam uma por vez no fim da transação. Estorno não devolve limite, então quem enviou por engano pode ficar sem ele até a meia-noite. O dia é o de São Paulo, e o limite pode ser usado duas vezes em torno da meia-noite.
