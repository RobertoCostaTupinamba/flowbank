# ADR 003: Partidas dobradas com saldo mantido pelo banco

**Situação:** proposta, aguarda o dono

**Contexto.** É preciso provar que nenhuma operação cria ou some com dinheiro, inclusive se o código tiver defeito.

**Decisão.** Cada transação concluída tem dois lançamentos que somam zero. Um gatilho atualiza o saldo no mesmo `INSERT` do lançamento, e a aplicação não tem permissão para alterá-lo de outro modo. Outro gatilho, no COMMIT, confere a transação. Histórico só aceita `INSERT`.

**Alternativas.** Calcular o saldo somando lançamentos: sempre certo, mas cada vez mais lento, e não daria uma linha para travar. Atualizar o saldo no código Go: mais visível, mas permitiria mudar saldo sem lançamento. TigerBeetle, um banco próprio para ledger: mais um banco, e perderíamos a transação única com o evento e a chave.

**Consequências.** Um defeito em Go vira erro, não dinheiro errado. A proteção vale contra a aplicação, não contra o dono das tabelas, que pode desligar gatilhos; por isso `api` e `worker` só iniciam com `flowbank_app`. Um saldo derivado errado é recalculado à mão a partir dos lançamentos. Parte da regra vive em SQL, longe do código, e precisa de testes próprios. A conta do sistema usada nos depósitos faz os depósitos passarem um por vez.
