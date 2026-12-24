# Operação e observabilidade

## Containers

| Serviço | Imagem | Porta em 127.0.0.1 | Observação |
|---|---|---|---|
| `postgres` | `postgres:18.7` | 5432 | Volume em `/var/lib/postgresql`: o caminho mudou na versão 18 |
| `migrate` | `flowbank` | | Roda `flowbank migrate` e sai. `api` e `worker` esperam que termine bem |
| `api` | `flowbank` | 8080 | Também serve os arquivos da aplicação web |
| `worker` | `flowbank` | | Eventos e reconciliação |
| `observability` | `grafana/otel-lgtm:0.44.0` | 3000 | Só com `--profile observability` |

As portas 5000 e 7000 ficam livres, porque o macOS as usa. A imagem `flowbank` contém um binário com os comandos `api`, `worker`, `migrate`, `reconcile` e `outbox replay`, mais os arquivos da aplicação web.

Durante o desenvolvimento, o Vite roda fora do Docker em 5173 e repassa `/v1` para 8080.

## Configuração

| Variável | Padrão | Uso |
|---|---|---|
| `DATABASE_URL` | obrigatória | Papel `flowbank_app`; em `migrate`, `flowbank_owner` |
| `HTTP_ADDR` | `:8080` | `api` |
| `WEB_DIR` | `/web` | Arquivos da aplicação web |
| `COOKIE_SECURE` | `true` | `false` no Compose local |
| `LOGIN_LIMIT_PER_MINUTE`, `IP_LIMIT_PER_MINUTE` | `5`, `30` | Limites de tentativas |
| `RECONCILE_INTERVAL` | `5m` | `worker` |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | vazia | Vazia desliga só o envio. O `trace_id` continua sendo gerado, porque a transação o guarda |

Conexões por processo: 20 na `api`, 5 no `worker`.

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

Os alertas aparecem no Grafana. Não há envio por e-mail ou mensagem, porque exigiria serviço externo.

Nenhum rótulo de métrica leva id de usuário, carteira ou transação: criaria uma série por usuário.

## Quando algo dá errado

| Sintoma | O que fazer |
|---|---|
| Evento morto | Ler `last_error`, corrigir a causa, `flowbank outbox replay <id>` |
| Divergência na reconciliação | Ler `reconciliation_findings`, achar a causa pelo `trace_id`, só então corrigir |
| Avisos atrasados | Conferir se o `worker` está de pé |
| Muitos 503 | Conferir `/readyz` e as travas em `pg_stat_activity` |

`docker compose down` preserva os dados. `docker compose down -v` apaga o volume e **todo** o histórico. Não há backup nesta versão.
