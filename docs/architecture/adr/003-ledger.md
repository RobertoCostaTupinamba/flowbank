# ADR 003: Partidas dobradas com saldo mantido pelo banco

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** o banco passou a conferir quem pode criar cada tipo de movimento, e a proteção contra o dono das tabelas ganhou resposta no [ADR 015](015-auditoria-independente.md).

**Contexto.** É preciso provar que nenhuma operação cria ou some com dinheiro, inclusive se o código tiver defeito.

**Decisão.** Cada transação concluída tem dois lançamentos que somam zero. Um gatilho atualiza o saldo no mesmo `INSERT` do lançamento, e a aplicação não tem permissão para alterá-lo de outro modo. Outro gatilho, no COMMIT, confere a transação. Histórico só aceita `INSERT`. Depósito só pode ser criado pelo `core-worker`, transferência só pelo `core-api` e estorno só pelo `core-admin`.

**Alternativas.** Calcular o saldo somando lançamentos: sempre certo, mas cada vez mais lento, e não daria uma linha para travar. Atualizar o saldo no código Go: mais visível, mas permitiria mudar saldo sem lançamento. TigerBeetle, um banco próprio para ledger: mais um banco, e perderíamos a transação única com o evento e a chave.

**Consequências.** Um defeito em Go vira erro, não dinheiro errado. Invadir um processo não dá acesso aos movimentos dos outros. O dono das tabelas ainda pode desligar gatilhos; isso é detectado de fora, pela auditoria, e nenhum processo inicia com esse papel. Um saldo derivado errado é recalculado à mão a partir dos lançamentos. Parte da regra vive em SQL, longe do código, e precisa de testes próprios. A conta do provedor, comum a todos os depósitos, faz os depósitos passarem um por vez.
