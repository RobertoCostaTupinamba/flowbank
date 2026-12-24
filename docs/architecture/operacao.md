# Operação e observabilidade

## Containers

| Serviço | Imagem | Porta em 127.0.0.1 | Observação |
|---|---|---|---|
| `postgres` | `postgres:18.7` | não publicada | Volume em `/var/lib/postgresql`: o caminho mudou na versão 18 |
| `migrate` | `flowbank` | | Roda `flowbank migrate` e sai. `api` e `worker` esperam que termine bem |
| `api` | `flowbank` | `FLOWBANK_PORT`, 8080 | Também serve os arquivos da aplicação web |
| `worker` | `flowbank` | | Eventos e reconciliação |
| `observability` | `grafana/otel-lgtm:0.44.0` | `GRAFANA_PORT`, 3000 | Só com `--profile observability` |

`api` e `worker` usam `restart: unless-stopped`: o processo que cair volta sozinho.

A porta do banco não é publicada, para não disputar com outro PostgreSQL da máquina nem expor o que ninguém precisa. O acesso é `docker compose exec postgres psql -U flowbank_app flowbank`. Quem quiser um cliente gráfico, ou rodar a `api` fora do Docker, publica a porta em um `compose.override.yaml`, que fica fora do git. As outras duas portas são configuráveis no `.env`.

A imagem `flowbank` contém um binário com os comandos `api`, `worker`, `migrate`, `reconcile` e `outbox replay`, mais os arquivos da aplicação web.

Durante o desenvolvimento, o Vite roda fora do Docker em 5173 e repassa `/v1` para `FLOWBANK_PORT`.

## Configuração

| Variável | Padrão | Uso |
|---|---|---|
| `DATABASE_URL` | obrigatória | Papel `flowbank_app`; em `migrate`, `flowbank_owner` |
| `HTTP_ADDR` | `:8080` | `api` |
| `WEB_DIR` | `/web` | Arquivos da aplicação web |
| `COOKIE_SECURE` | `true` | `false` no Compose local |
| `LOGIN_LIMIT_PER_MINUTE`, `IP_LIMIT_PER_MINUTE` | `5`, `30` | [Limites de tentativas](seguranca.md#limite-de-tentativas) |
| `OUTBOX_RETRY_BASE` | `1s` | `worker`. Os testes usam poucos milissegundos |
| `RECONCILE_INTERVAL` | `5m` | `worker` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | vazia | Vazia desliga só o envio. O `trace_id` continua sendo gerado, porque a transação o guarda |

`FLOWBANK_PORT` e `GRAFANA_PORT` são lidas pelo Compose, não pelo programa.

Conexões por processo: 20 na `api`, 5 no `worker`. Quem não consegue uma em 2 s recebe 503. `/readyz` usa uma conexão própria, com limite de 1 s, para que uma carteira disputada não faça a `api` parecer fora do ar. Os [limites de tempo](regras-financeiras.md#limites-de-tempo) são fixados pelo programa ao abrir cada conexão.

**Papel do banco.** Antes de atender, `api` e `worker` conferem `current_user`. Se não for `flowbank_app`, registram o motivo e terminam com erro. `flowbank_app` não é superusuário nem membro de `flowbank_owner`.

## O que se observa

- **Traces:** cada requisição HTTP e cada consulta SQL. O `trace_id` fica na transação, no erro devolvido e no log. O `traceparent` do evento liga a entrega do aviso à transferência que o gerou.
- **Logs:** JSON na saída padrão, com `trace_id`. Lidos com `docker compose logs`. Não vão para o Loki.
- **Métricas:** enviadas por OTLP.

| Métrica | Alerta |
|---|---|
| `flowbank_transactions_total{type,status}` | |
| Duração HTTP por rota, do `otelhttp` | |
| `flowbank_outbox_pending_age_seconds`, idade do pendente mais antigo | Acima de 60 s por 2 min |
| `flowbank_outbox_dead` | Acima de 0 |
| `flowbank_reconciliation_findings` | Acima de 0 |
| `flowbank_reconciliation_last_success_timestamp_seconds` | Mais de 15 min atrás |

**Quem emite as quatro últimas é a `api`**, lendo o banco a cada coleta. Se fosse o `worker`, elas sumiriam justamente quando ele parasse. Os alertas usam `max`, porque duas `api` leem os mesmos números, e **disparam também na ausência de dados**. O QA testa os dois casos: parar o `worker` e parar a `api`.

Os alertas aparecem no Grafana. Não há envio por e-mail ou mensagem, porque exigiria serviço externo.

Nenhum rótulo de métrica leva id de usuário, carteira ou transação: criaria uma série por usuário.

## Quando algo dá errado

| Sintoma | O que fazer |
|---|---|
| Evento morto | Ler `last_error`, corrigir a causa, `flowbank outbox replay <id>` |
| Divergência na reconciliação | Ler `reconciliation_findings` e achar a causa pelo `trace_id`. Saldo derivado errado: procedimento abaixo. Lançamento errado: parar e levar ao dono |
| Avisos atrasados | Conferir se o `worker` está de pé ou reiniciando em laço. Evento que derruba o processo fica morto sozinho após 8 quedas |
| `api` ou `worker` não inicia | Ler o log. O motivo comum é `DATABASE_URL` com papel diferente de `flowbank_app` |
| Muitos 503 | Conferir `/readyz` e as travas em `pg_stat_activity` |

### Corrigir um saldo derivado

Serve quando os lançamentos estão certos e só o saldo guardado, na conta ou nas linhas do extrato, está errado. **Não muda o valor de nenhum lançamento.** Não existe comando no programa de propósito: precisa de uma pessoa que já achou a causa.

1. Parar os processos: `docker compose stop api worker`.
2. Guardar uma cópia: `docker compose exec postgres pg_dump -U flowbank_owner flowbank > antes.sql`.
3. Abrir `docker compose exec postgres psql -U flowbank_owner flowbank` e executar:

```sql
BEGIN;
LOCK TABLE accounts, ledger_entries IN SHARE ROW EXCLUSIVE MODE;
ALTER TABLE ledger_entries DISABLE TRIGGER append_only;
UPDATE ledger_entries e SET balance_after_cents = r.running
  FROM (SELECT id, sum(amount_cents) OVER (PARTITION BY account_id ORDER BY id) AS running FROM ledger_entries) r
 WHERE r.id = e.id AND e.balance_after_cents <> r.running;
ALTER TABLE ledger_entries ENABLE TRIGGER append_only;
UPDATE accounts a SET balance_cents = r.total
  FROM (SELECT c.id, coalesce(sum(e.amount_cents), 0) AS total
          FROM accounts c LEFT JOIN ledger_entries e ON e.account_id = c.id GROUP BY c.id) r
 WHERE r.id = a.id AND a.balance_cents <> r.total;
COMMIT;
```

4. Iniciar com `docker compose start api worker` e rodar `docker compose exec worker flowbank reconcile`. O código de saída tem de ser 0; se for 2, a conferência inicial do worker ainda está rodando: repetir.

Se o passo 3 falhar com `wallet_not_negative`, a pessoa já gastou dinheiro que não existia. Nada foi alterado (executar `ROLLBACK`). A partir daí é decisão do dono, assim como qualquer lançamento errado.

`docker compose down` preserva os dados. `docker compose down -v` apaga o volume e **todo** o histórico. Não há backup nesta versão.
