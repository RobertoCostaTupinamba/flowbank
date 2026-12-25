# Tecnologias

Versões consultadas em 24/12/2026 nos registros oficiais (go.dev, proxy.golang.org, registry.npmjs.org, Docker Hub e postgresql.org). Todas são gratuitas. Os motivos de **requisito** ou **prática** de cada serviço estão em [alternativas](alternativas.md#os-serviços-da-recomendação).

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
| Contador de tentativas em tabela | | `x/time/rate`, Redis | Precisa valer para todas as réplicas e sobreviver a uma reinicialização. O banco já está lá |
| NATS JetStream + `nats.go` | 2.15.4 · 1.56.0 | RabbitMQ, Kafka, tabela no PostgreSQL | Três leitores independentes, permissão por assunto e por serviço, contagem de entregas no servidor e cerca de 30 MB. RabbitMQ faria, com mais memória e sem reler o passado do mesmo jeito. Kafka é desproporcional. Tabela exigiria dar aos outros serviços acesso ao banco do dinheiro |
| Outbox próprio | | River 0.51.3, Debezium | São duas consultas e um laço. River executa tarefas, não publica para outros serviços. Debezium exige Kafka Connect |
| `modernc.org/sqlite` | 1.64.0 | PostgreSQL em cada serviço, bbolt | `provider` e `risk` têm um só processo escrevendo. Go puro, sem compilador C |
| TOTP próprio com `crypto/hmac` | Go | `pquerna/otp` 1.5.0 | São cerca de 20 linhas, conferidas com os vetores da RFC 6238 |
| `crypto/ed25519`, `crypto/tls`, AES-GCM | Go | Bibliotecas de terceiros, Vault | Padrão da linguagem. Vault seria mais um serviço para uma máquina só |
| `golang.org/x/term` | 0.49.0 | `stty` | Senha digitada no terminal sem aparecer, em `admin create` e `admin reset` |
| `rsc.io/qr` | 0.2.0 | Serviço externo de QR code | QR code do segundo fator em texto, no terminal: o segredo não sai da máquina |
| Lista de senhas comuns do [SecLists](https://github.com/danielmiessler/SecLists) | 2026.2 | Consulta a um serviço | As 10.000 mais usadas que têm 12 caracteres ou mais, embutidas no programa. Licença MIT |
| `log/slog` | Go | zap, zerolog | Está na biblioteca padrão |

## Frontend

| Escolha | Versão | Descartado | Motivo |
|---|---|---|---|
| Vite + `plugin-react` | 8.4.6 · 6.4.0 | Next.js | Não há renderização no servidor |
| React Router | 8.5.5 | TanStack Router | Cerca de dez telas, sem necessidade especial |
| TanStack Query | 5.108.9 | Redux, `useEffect` | Cache, atualização periódica dos avisos e invalidação após transferir |
| `openapi-typescript` + `openapi-fetch` | 7.13.0 · 0.17.0 | Cliente à mão | Tipos vêm do contrato |
| `qrcode` | 1.5.4 | Serviço externo de QR code | O segredo do segundo fator não pode sair da máquina |
| Gráfico em SVG próprio | | Recharts | É um só gráfico de barras com 30 dias |

## Verificação de segurança

| Ferramenta | Versão | Uso |
|---|---|---|
| `govulncheck`, `npm audit` | 1.11.0 · do npm | Vulnerabilidades conhecidas nas dependências, em `make check` |
| `syft` | 1.58.0 | Lista de componentes (SBOM) da versão de referência |
| `gitleaks` | 8.30.1 | Segredo em arquivo versionado |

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

[NATS, consumidores](https://docs.nats.io/nats-concepts/jetstream/consumers) · [NATS, autorização](https://docs.nats.io/running-a-nats-service/configuration/securing_nats/authorization) · [Standard Webhooks](https://www.standardwebhooks.com/) · [RFC 6238, TOTP](https://www.rfc-editor.org/rfc/rfc6238) · [OWASP ASVS 5.0.0](https://github.com/OWASP/ASVS/tree/v5.0.0/5.0) · [Go](https://go.dev/doc/devel/release) · [PostgreSQL](https://www.postgresql.org/support/versioning/) · [`SELECT ... FOR UPDATE`](https://www.postgresql.org/docs/18/sql-select.html) · [imagem do PostgreSQL](https://hub.docker.com/_/postgres) · [oapi-codegen](https://github.com/oapi-codegen/oapi-codegen) · [`CrossOriginProtection`](https://pkg.go.dev/net/http#CrossOriginProtection) · [OWASP, senhas](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html) · [otel-lgtm](https://github.com/grafana/docker-otel-lgtm) · [rascunho IETF do Idempotency-Key](https://datatracker.ietf.org/doc/draft-ietf-httpapi-idempotency-key-header/)
