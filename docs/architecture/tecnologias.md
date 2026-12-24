# Tecnologias

Versões consultadas em 24/12/2026 nos registros oficiais (go.dev, proxy.golang.org, registry.npmjs.org, Docker Hub e postgresql.org).

## Fixadas pelo dono

| Tecnologia | Versão | Observação |
|---|---|---|
| Go | 1.27.5 | A máquina tem 1.26.4. O Go baixa a versão pedida no `go.mod`. A 1.26 perde suporte quando sair a 1.28, que já está em teste |
| PostgreSQL | 18.7 | A 19.0 saiu em 19/11/2026, sem nenhuma correção ainda. A 18 já traz `uuidv7()` |
| React | 19.3.1 | |
| TypeScript | **5.9.3** | A atual é 7.1.2, mas `openapi-typescript` 7.13.0 declara compatibilidade só com 5.x |
| Tailwind CSS | 4.3.5 | Pelo plugin `@tailwindcss/vite` |
| Docker Compose | 5.1.4 | Já instalado |

## Backend

| Escolha | Versão | Descartado | Motivo |
|---|---|---|---|
| `net/http` | Go | Gin, Echo, Chi | O roteador padrão já aceita método e parâmetros |
| `oapi-codegen` + `runtime` | 2.9.0 · 1.10.0 | Tipos à mão | O compilador acusa quando o código diverge do contrato |
| `pgx` | 5.13.0 | `database/sql`, GORM, sqlc | Precisamos de travas, parâmetros de sessão e códigos de erro do PostgreSQL. ORM esconde isso. sqlc seria um segundo gerador para cerca de 30 consultas |
| `golang-migrate` | 4.20.1 | goose, Atlas | Já instalado na máquina, SQL puro |
| `google/uuid` | 1.6.0 | | É o tipo que o `oapi-codegen` usa |
| `x/crypto` (Argon2id) | 0.62.0 | bcrypt | Primeira opção da OWASP |
| Contador próprio para o limite de tentativas | | `x/time/rate`, Redis | "5 falhas por minuto, zerando a cada minuto" é um mapa com trava. `x/time/rate` repõe aos poucos, outra regra. Uma réplica, memória basta |
| Outbox próprio | | River 0.51.3, NATS 2.15.4 | River é bom, mas traz tabelas, líder e agendador para dois tipos de evento. NATS só se paga com consumidor externo |
| `log/slog` | Go | zap, zerolog | Está na biblioteca padrão |

## Frontend

| Escolha | Versão | Descartado | Motivo |
|---|---|---|---|
| Vite + `plugin-react` | 8.4.6 · 6.4.0 | Next.js | Não há renderização no servidor |
| React Router | 8.5.5 | TanStack Router | Cerca de dez telas, sem necessidade especial |
| TanStack Query | 5.108.9 | Redux, `useEffect` | Cache, atualização periódica dos avisos e invalidação após transferir |
| `openapi-typescript` + `openapi-fetch` | 7.13.0 · 0.17.0 | Cliente à mão | Tipos vêm do contrato |
| Gráfico em SVG próprio | | Recharts | É um só gráfico de barras com 30 dias |

## Testes e operação

| Escolha | Versão | Descartado | Motivo |
|---|---|---|---|
| `testing` + testcontainers-go | 0.45.0 | Banco falso | As garantias estão no PostgreSQL. Portas aleatórias deixam vários worktrees testarem juntos |
| Vitest + Testing Library | 5.1.2 · 16.3.3 | Jest | Usa a configuração do Vite |
| MSW | 3.0.13 | Servidor falso | O frontend avança sem o backend |
| Playwright | 1.66.1 | Cypress | Dois usuários ao mesmo tempo no mesmo teste |
| k6 pela imagem `grafana/k6` | 2.4.0 | Vegeta | Roteiros com sessão e chave por requisição, sem instalar nada |
| OpenTelemetry Go · `otelhttp` · `otelpgx` | 1.48.0 · 0.73.0 · 0.14.0 | Cliente do Prometheus | Um só padrão para traces e métricas |
| `grafana/otel-lgtm` | 0.44.0 | Coletor, Prometheus, Tempo e Grafana separados | Um container em vez de quatro. O projeto o indica só para desenvolvimento, que é o nosso caso |

## Fontes

[Go](https://go.dev/doc/devel/release) · [PostgreSQL](https://www.postgresql.org/support/versioning/) · [`SELECT ... FOR UPDATE`](https://www.postgresql.org/docs/18/sql-select.html) · [imagem do PostgreSQL](https://hub.docker.com/_/postgres) · [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) · [`CrossOriginProtection`](https://pkg.go.dev/net/http#CrossOriginProtection) · [OWASP, senhas](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) · [otel-lgtm](https://github.com/grafana/docker-otel-lgtm) · [rascunho IETF do Idempotency-Key](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/)
