# Modelo de dados

O DDL completo, comentado e já executado em PostgreSQL 18.7 está em [data/schema.sql](data/schema.sql). As consultas de conferência estão em [data/reconciliation.sql](data/reconciliation.sql). O diagrama é o [número 8 do índice](index.md#8-entidade-relacionamento-do-banco).

## Tabelas e quem escreve em cada uma

| Tabela | Guarda | Único módulo que escreve |
|---|---|---|
| `users`, `sessions` | Pessoas e sessões abertas | `identity` |
| `accounts` | Carteiras e a conta do sistema, com saldo | `ledger` |
| `ledger_entries` | Lançamentos: o histórico que define os saldos | `ledger` |
| `transactions` | Depósitos, transferências e estornos | `payments` |
| `outbox_events` | Eventos a entregar | `outbox` |
| `notifications` | Avisos ao usuário | `notifications` |
| `reconciliation_runs`, `reconciliation_findings` | Resultado das conferências | `reconciliation` |

Cada módulo escreve só nas suas tabelas. Ler tabelas de outro módulo por `JOIN` é permitido: é a vantagem de ter um banco só, e o preço é que mudar uma coluna exige procurar quem a lê.

## Escolhas que não são óbvias

- **O saldo é guardado, não calculado a cada consulta.** O gatilho `apply_entry` o atualiza junto com o lançamento e preenche `balance_after_cents`. Assim nenhum caminho de código consegue mudar um sem o outro.
- **A ordem do extrato é o `id` do lançamento.** Ele é gerado com a conta travada, então segue a ordem real dentro de cada conta. O relógio não serve para isso: duas operações podem começar em uma ordem e terminar em outra.
- **`transactions.id` é UUID v7**, gerado pelo PostgreSQL 18. Ele cresce com o tempo, o que permite paginar o histórico por `id`.
- **A chave de idempotência está em `transactions`.** Não há tabela separada para limpar nem resposta copiada para guardar.
- **O evento guarda situação e tentativas na própria linha.** `status = 'dead'` é a fila de mortos.
- **A autoria é conferida pelo banco.** `check_transaction` recusa uma transação cujo `initiated_by` não seja o dono da carteira que paga (no depósito, da que recebe), e `trace_id` é obrigatório.
- **Não há coluna de moeda, tabela de auditoria nem exclusão lógica.** Nada no pedido as usa; `transactions` já registra quem, quando e o quê.

## Papéis do banco

| Papel | Quem usa | Pode |
|---|---|---|
| `flowbank_owner` | `migrate` | É o dono do banco `flowbank`: cria e altera tabelas |
| `flowbank_app` | `api` e `worker` | O mínimo, coluna a coluna. Não altera saldo, transação nem lançamento, e ao inserir uma transação não escolhe `id` nem `created_at` |

Os dois são criados pelo script de inicialização do container do PostgreSQL, antes da primeira migração. `api` e `worker` conferem o papel ao iniciar e param se não for `flowbank_app`. Senhas vêm do arquivo `.env`, fora do git.

## Migrações

- Arquivos `NNNN_nome.up.sql` em `migrations/`, aplicados por `flowbank migrate` com a biblioteca golang-migrate.
- A primeira é o `schema.sql` deste diretório, sem mudanças.
- Só avançam. Desfazer é escrever outra migração.
- Cada worker que precisar de migração pede ao Tech Lead, para não haver dois arquivos com o mesmo número.
