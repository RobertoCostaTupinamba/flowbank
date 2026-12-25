# Modelo de dados

Cada serviço tem o seu banco, e nenhum escreve no de outro. Os quatro esquemas estão completos, comentados e foram executados.

| Serviço | Banco | Esquema |
|---|---|---|
| `core` | PostgreSQL 18.7, `postgres-core` | [core.sql](data/core.sql) · [reconciliation.sql](data/reconciliation.sql) |
| `audit` | PostgreSQL 18.7, `postgres-audit` | [audit.sql](data/audit.sql) |
| `provider` | SQLite, um arquivo | [provider.sql](data/provider.sql) |
| `risk` | SQLite, um arquivo que pode ser apagado e refeito | [risk.sql](data/risk.sql) |

O diagrama do core é o [número 8 do índice](index.md#8-entidade-relacionamento-do-banco).

**Por que SQLite em dois.** São pequenos, com um só processo escrevendo. Um PostgreSQL para cada custaria dois containers a mais sem dar garantia nova. A auditoria fica em PostgreSQL porque ali importa separar quem grava de quem é dono das tabelas.

## Tabelas do core e quem escreve em cada uma

| Tabela | Guarda | Módulo |
|---|---|---|
| `users`, `sessions`, `second_factors`, `recovery_codes`, `auth_counters` | Pessoas, sessões, segundo fator e tentativas | `identity` |
| `accounts`, `ledger_entries`, `daily_usage` | Carteiras, lançamentos e uso diário | `ledger` |
| `transactions` | Todo movimento de dinheiro, concluído ou rejeitado | `ledger` |
| `deposits`, `webhook_inbox` | Pedidos de depósito e avisos do provedor | `deposits` |
| `reversal_requests`, `reversal_approvals` | Pedidos de estorno e aprovações | `reversals` |
| `admin_actions`, `risk_alerts` | Atos de administradores e alertas | `administration` |
| `outbox_events`, `dead_messages` | Eventos a publicar e mensagens que falharam | `messaging` |
| `notifications` | Avisos ao cliente | `notifications` |
| `reconciliation_runs`, `reconciliation_findings`, `audit_checkpoints` | Conferências e provas da auditoria | `reconciliation` |

Cada módulo escreve só nas suas tabelas. Ler tabelas de outro por `JOIN` é permitido dentro do core.

## Papéis do banco do core

| Papel | Quem usa | Pode | Movimento que pode criar |
|---|---|---|---|
| `core_owner` | Migração e comandos de administrador no terminal | Tudo; é o dono | |
| `core_api` | `core-api` | Cadastros, sessões e pedidos de clientes. Não enxerga administradores | Transferência |
| `core_admin` | `core-admin` | Atos e aprovações. Não vê senha nem segundo fator de clientes; de mensagens mortas e webhooks, só conta | Estorno aprovado |
| `core_worker` | `core-worker` | Situação de depósitos, eventos, avisos, conferências; marcar pedidos como vencidos | Depósito de um pedido |
| `core_auditor` | `audit` | Ler quatro visões, sem nome, e-mail nem texto livre | |

Nenhum papel da aplicação altera saldo, transação, lançamento ou uso diário, desliga gatilho, escolhe `id` ou data de transação, nem grava evento direto.

## Escolhas que não são óbvias

- **O saldo é guardado, não calculado a cada consulta.** O gatilho `apply_entry` o atualiza junto com o lançamento e preenche `balance_after_cents`.
- **A ordem do extrato é o `id` do lançamento**, gerado com a conta travada. O relógio não serve: duas operações podem começar em uma ordem e terminar em outra.
- **`transactions.id` é UUID v7.** Cresce com o tempo e permite paginar o histórico por `id`.
- **O tipo de movimento é preso ao papel.** `check_transaction` compara `session_user`, quem conectou, com o tipo. Um processo invadido continua só com o seu.
- **O evento nasce por gatilho.** O Go não grava eventos de negócio. Só o que não tem linha própria usa uma função, `record_security_event`, que carimba o processo de origem.
- **Todo evento gravado consegue sair.** O publicador para no primeiro que o broker recusa, então o banco recusa antes: o conteúdo, em texto, tem no máximo 16 KiB, e o `trace_id` segue o formato. O maior evento legítimo tem 7,4 KB: a conclusão de um alerta com 100 transações e um texto de 500 caracteres de controle. Uma cobrança com id gigante, vinda do provedor, deixa só aquele depósito em `requested`.
- **O ato de administrador é o próprio registro.** Inserir em `admin_actions` bloqueia a carteira; não há permissão para bloquear sem inserir. Os três atos que aliviam uma proteção só têm efeito quando `decided_by` é outra pessoa, e `admin_actions_single` deixa um só em aberto por alvo e tipo. Atos novos sobre o mesmo alvo passam um por vez, por uma trava que `lower_own_limit` também usa, e quem pede é travado contra `remove_admin`. Sem isso, uma proteção não enxergaria um pedido ainda não gravado, e ele sobreviveria a ela.
- **`daily_usage` é uma linha por pessoa e dia**, e é ela que enfileira transferências da mesma pessoa.
- **`business_day` é gravado, não deduzido da hora.** Vem de `now()`, que é a hora do início da transação do banco e não muda durante ela: leitura, recusa e soma do limite usam o mesmo dia, mesmo passando da meia-noite. A aplicação não o escolhe.
- **Quatro funções dão a um processo só o que ele precisa.** `admin_credentials` devolve o hash de senha apenas de administrador ativo; `has_second_factor`, um sim ou não; `lower_own_limit` só baixa, cancela o aumento em aberto e grava o evento; `remove_admin`, só pelo terminal, desativa um administrador e o que ele deixou em aberto.
- **`seq` do evento é numerado na publicação, não na gravação.** Numerar ao gravar faria todas as operações do sistema passarem uma por vez, ou deixaria lacunas em transações desfeitas.
- **As visões de `audit_export` são um contrato versionado.** O auditor lê o banco, e não uma rota do core, porque uma aplicação comprometida poderia mentir na resposta.
- **Não há coluna de moeda nem exclusão lógica.** Nada no pedido as usa.

## Migrações

- Arquivos `NNNN_nome.up.sql` por serviço, aplicados por `flowbank <serviço> migrate` com golang-migrate. No SQLite, o próprio serviço aplica ao iniciar.
- A primeira de cada serviço é o arquivo deste diretório, sem mudanças.
- Só avançam. Desfazer é escrever outra migração.
- Cada arquivo entra inteiro ou não entra: sem `BEGIN`, `COMMIT` nem `CONCURRENTLY`. Disso depende o procedimento para uma [migração interrompida](operacao.md#migração-interrompida).
- Quem precisar de migração pede ao Tech Lead, para não haver dois arquivos com o mesmo número.

## Travas nomeadas

O PostgreSQL deixa qualquer papel usar as travas `pg_advisory_*`, que valem para o banco inteiro. Com isso, até o `core_auditor`, só de leitura, tomaria a vez do publicador de eventos. Aqui, cada papel só recebe a função que usa:

| Papel | Função | Para quê |
|---|---|---|
| `core_api` | `pg_advisory_xact_lock(bigint)` | Requisições com a mesma chave, uma por vez |
| `core_worker` | `pg_try_advisory_lock(integer, integer)`, com a chave `(1, 0)` | Um só publicador |
| `core_admin`, `core_auditor` | Nenhuma | As de `run_admin_action` rodam como `core_owner` |
| `core_owner` | Todas | Migrações, que travam sozinhas, e gatilhos |

As chaves de um `bigint` e as de dois `integer` [nunca se encontram](https://www.postgresql.org/docs/18/functions-admin.html#FUNCTIONS-ADVISORY-LOCKS), então nada que o `core_api` segure alcança a do publicador.

Só o superusuário muda funções do sistema. Por isso este trecho fica em `deploy/postgres-core/init.sh`, logo depois de `CREATE DATABASE`, e não na migração:

```bash
# As travas nomeadas valem para o banco inteiro, e o PostgreSQL deixa todos usarem.
# Aqui, cada papel só recebe a que usa.
# As de um bigint e as de dois integer nunca se encontram:
# core_api não alcança a do publicador, que é do core_worker.
# Só o superusuário muda funções do sistema; por isso não está na migração.
sql --dbname "$database" <<'SQL'
DO $$
DECLARE f regprocedure;
BEGIN
  FOR f IN
    SELECT oid FROM pg_proc
    WHERE pronamespace = 'pg_catalog'::regnamespace AND proname LIKE '%advisory%'
  LOOP
    EXECUTE format('REVOKE EXECUTE ON FUNCTION %s FROM PUBLIC', f);
    EXECUTE format('GRANT EXECUTE ON FUNCTION %s TO core_owner', f);  -- migrações e gatilhos
  END LOOP;
END $$;
GRANT EXECUTE ON FUNCTION pg_advisory_xact_lock(bigint) TO core_api;                -- repetição da mesma chave
GRANT EXECUTE ON FUNCTION pg_try_advisory_lock(integer, integer) TO core_worker;    -- um só publicador
SQL
```
