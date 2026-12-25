# FlowBank, etapa 0: fundação. Plano de implementação

> **Para agentes:** SUB-SKILL OBRIGATÓRIA: superpowers:subagent-driven-development, coordenada pelo Tech Lead. Cada tarefa vai para um worker novo e recebe uma revisão independente antes da seguinte. Os passos usam `- [ ]`.

**Objetivo:** entregar o esqueleto do FlowBank que sobe inteiro no Docker, com contratos, bancos, segurança de transporte e ferramentas de teste prontos, para que as frentes da etapa 1 trabalhem em paralelo sem disputar arquivos.

**Arquitetura:** um módulo Go com quatro serviços (`core`, `provider`, `audit`, `risk`) que não importam o `internal` um do outro; o `core` tem três processos com papéis de banco distintos. Eventos nascem por gatilho e saem por um outbox para o NATS JetStream. Duas aplicações React servidas pelos processos do core.

**Tecnologias:** Go 1.27.5, PostgreSQL 18.7, NATS 2.15.4, SQLite, React 19.3.1, TypeScript 5.9.3, Vite 8.4.6, Tailwind 4.3.5, Docker Compose.

**Especificação:** `docs/architecture/`, aprovada pelo dono em 24/12/2026. Em especial [etapas.md](../../architecture/etapas.md#etapa-0-fundação-uma-pessoa-antes-de-todos), que define a entrega. Quem executa lê os dois. Se este plano divergir da especificação, vale a especificação, e a divergência é relatada.

## Restrições globais

- Versões exatas de `docs/architecture/tecnologias.md`. Nenhuma dependência fora daquela página sem perguntar.
- Dinheiro é `int64` em centavos em Go, `BIGINT` no PostgreSQL, `INTEGER` em tabela `STRICT` no SQLite, inteiro no JSON e no TypeScript. Nenhum `float`, `numeric`, `parseFloat` ou `Number()` sobre texto de dinheiro.
- Contratos e esquemas são cópias dos aprovados. Mudar um exige parar e perguntar; nunca se adapta o contrato ao código.
- Um serviço não importa o `internal` de outro. `pkg/` não tem regra de negócio.
- Segredos só em arquivos, em `secrets/` (fora do git) e `/run/secrets/`. Nunca em variável de ambiente, imagem, log ou argumento de comando.
- Logs não levam e-mail, senha, código, token, cookie, corpo nem segredo.
- Limites de tempo: `idle_in_transaction_session_timeout` 2 s, `statement_timeout` 3 s, espera por conexão 2 s, operação 8 s, requisição HTTP 10 s. Corpo HTTP até 64 KiB; webhook até 16 KiB.
- Portas publicadas só em `127.0.0.1`: 18080, 18081, 18090 e 18300.
- Docker: só o projeto `flowbank` e os containers do testcontainers. **Nunca** parar, remover, reiniciar ou usar `mongo`, `nats`, `rabbitmq`, `redis` e `postgres`, que são do dono. Proibido `docker system prune`, `docker volume prune` e equivalentes.
- Nada de push, publicação ou serviço externo. Baixar dependências, imagens e ferramentas gratuitas da lista é permitido.
- **Nenhuma instalação global** (`brew`, `npm -g`, `go install`, `sudo`). Ferramentas em Go rodam por `go tool` ou `go run <pacote>@<versão>`; as de Node, por `web/node_modules`. Nenhuma telemetria: desligar a de toda ferramenta que a tenha.
- Mensagens ao usuário e documentação em português; identificadores em inglês, como nos contratos. Commits pequenos, em Conventional Commits.
- TDD: o teste falha antes de o código existir. Testes de banco usam PostgreSQL e NATS reais.

## O que mais pode dar errado

Casos que a especificação supõe sem pedir teste. Cada um tem um teste na tarefa indicada.

1. **O banco ou o NATS ainda não subiu** quando o processo inicia. Espera-se que ele tente por até 30 s e depois termine com erro claro; o `core-worker` sem NATS continua de pé e acumula no outbox. (Tarefas 2 e 3)
2. **A conexão que segura a trava do publicador cai.** Espera-se que a outra réplica assuma e que nenhum evento se perca ou pule. (Tarefa 3)
3. **`make secrets` interrompido ou rodado de novo.** Espera-se recusa sem alterar nada, e nunca uma pasta pela metade. (Tarefa 2)
4. **Valor digitado como `1.234,56`, `1234.56`, ` 12 `, `1,2`, `,50` ou `1.23`.** Espera-se centavos exatos ou erro de preenchimento, nunca um valor cem vezes maior. (Tarefa 6)
5. **Corpo acima do limite, JSON truncado ou resposta depois do prazo.** Espera-se `problem+json` com o `code` do contrato, nunca HTML, texto puro ou pilha de erro. (Tarefa 4)

## Ordem e dependências

```
1 contratos e migrações ─┬─ 2 plataforma ─ 3 eventos ─ 4 processos e HTTP ─ 5 testkit e ledger ─┬─ 7 Docker e prova
                         └─ 6 frontend ────────────────────────────────────────────────────────┘
```

A tarefa 6 roda em worktree próprio, ao mesmo tempo que 2 a 5: só toca em `web/`. As demais são sequenciais, no mesmo worktree.

---

### Tarefa 1: repositório, contratos, migrações e código gerado

**Arquivos**
- Criar: `go.mod` (módulo `flowbank`), `Makefile`, `.gitignore`, `.golangci.yml`, `.gitleaks.toml`, `api/{app,admin,provider}.openapi.yaml`, `api/events.schema.json`, `api/generate.go`
- Criar: `core/migrations/{embed.go,0001_init.up.sql}`, `core/migrations/reconciliation.sql`, `audit/migrations/{embed.go,0001_init.up.sql}`, `provider/schema/{embed.go,schema.sql}`, `risk/schema/{embed.go,schema.sql}`
- Criar: `deploy/postgres-core/init.sh`, `deploy/postgres-audit/init.sh`
- Gerar: `core/internal/appapi/gen.go`, `core/internal/adminapi/gen.go`, `provider/internal/providerapi/gen.go` (servidor), `core/internal/deposits/providerclient/gen.go` e `audit/internal/providerclient/gen.go` (clientes)
- Teste: `core/migrations/migrations_test.go`, `audit/migrations/migrations_test.go`, `api/contracts_test.go`

**Interfaces**
- Produz: `migrations.FS embed.FS` em `core/migrations` e `audit/migrations`; `schema.SQL string` em `provider/schema` e `risk/schema`; pacotes gerados com `StrictServerInterface`.
- Produz: `make generate`, `make fmt`, `make lint`, `make test`, `make vuln`, `make leaks`, `make contracts` e `make check`, que roda todos e para no primeiro erro.
- Papéis: `init.sh` cria, como superusuário da imagem, `core_owner` (dono do banco `flowbank`, **sem** superusuário), `core_api`, `core_admin`, `core_worker` e `core_auditor`, cada um com a senha de `/run/secrets/db_<papel>`. O de auditoria cria `audit_owner` (dono do banco `audit`) e `audit_app`.

**Passos**
- [ ] Escrever `migrations_test.go` com testcontainers e `postgres:18.7`: aplicar `init.sh` e a migração como `core_owner`; conferir que `core_owner` não é superusuário (`rolsuper = false`); que `reconciliation.sql` roda como `core_worker` com zero linhas; que `UPDATE accounts SET balance_cents = 1` falha com `42501` para `core_api`, `core_admin` e `core_worker`; que `core_auditor` lê as quatro visões de `audit_export` e recebe `42501` em `users`. Rodar e ver falhar.
- [ ] Copiar `data/*.sql` da especificação para as migrações, sem mudar o conteúdo além do que `golang-migrate` exigir. `contracts_test.go` compara, sem comentários nem espaços, cada cópia com o original, e os YAML e o JSON byte a byte.
- [ ] Não criar migração de volta (`.down.sql`): a especificação só prevê `.up.sql`, e uma delas apagaria o ledger.
- [ ] Escrever os `init.sh`. Rodar os testes: passam. **Se algum gatilho ou política exigir superusuário, parar e relatar**; não dar o privilégio.
- [ ] Gerar os cinco pacotes por `go generate ./api`, com as ferramentas fixadas por diretivas `tool` no `go.mod`. `go build ./...` passa. Um teste percorre os tipos gerados e falha se algum campo terminado em `Cents` não for `int64`, ou se existir `float32` ou `float64`.
- [ ] Incluir no `go.mod` todas as dependências de backend de `tecnologias.md`, com um `internal/deps/deps.go` em branco que as importa até terem uso, para que nenhuma frente mexa no `go.mod`.
- [ ] `make check` passa em cópia limpa. Alterar uma linha de um YAML faz `make contracts` falhar.
- [ ] Commits.

### Tarefa 2: plataforma e segredos

**Arquivos**
- Criar: `pkg/platform/{secrets,db,tlsconf,telemetry,fault,totp}/`, `deploy/secrets/main.go`, `core/internal/identity/credential/credential.go`
- Teste: ao lado de cada pacote.

**Interfaces**
- Consome: papéis e migrações da tarefa 1.
- Produz:

```go
// pkg/platform/secrets: lê de $SECRETS_DIR, padrão /run/secrets. Erro diz o nome, nunca o conteúdo.
func Read(name string) ([]byte, error)

// pkg/platform/db
type Config struct {
    Host, Database, Role string        // a senha vem do segredo db_<Role>
    MaxConns             int32
    StatementTimeout     time.Duration // 0 = 3 s
}
var ErrWrongRole, ErrUnavailable error
func Open(ctx context.Context, c Config) (*pgxpool.Pool, error)      // espera até 30 s; confere current_user = Role
func Acquire2s(ctx context.Context, p *pgxpool.Pool) (*pgxpool.Conn, error) // sem conexão em 2 s: ErrUnavailable
// Até 3 tentativas, com espera de 10 a 50 ms, em 40P01, 40001 e nos códigos de retryOn; 8 s ao todo.
// Tentativas ou prazo esgotados e 57014: ErrUnavailable. Outros erros voltam como vieram.
func InTx(ctx context.Context, p *pgxpool.Pool, fn func(pgx.Tx) error, retryOn ...string) error

// pkg/platform/tlsconf: arquivos ca.crt, <name>.crt e <name>.key do diretório de segredos.
func Server(name string, clientNames ...string) (*tls.Config, error) // com clientNames, exige certificado de um deles
func Client(name string) (*tls.Config, error)                         // confia só na CA local; name vazio: sem certificado

// pkg/platform/telemetry
func Start(ctx context.Context, service string) (shutdown func(context.Context) error, err error)
func TraceID(ctx context.Context) string // sempre 32 caracteres hexadecimais, mesmo sem coletor

// pkg/platform/fault: vazia sem a tag faultinject
func Point(ctx context.Context, name, subject string) error

// pkg/platform/totp: RFC 6238, SHA-1, 30 s, 6 dígitos
func Code(secret []byte, step int64) string
func Match(secret []byte, code string, now time.Time, lastStep int64) (step int64, ok bool) // passo -1, 0 e +1, sempre > lastStep

// core/internal/identity/credential
// Uma das 4 vagas de cálculo do processo. O login pega a vaga, conta a tentativa e só então confere a senha:
// contar quem ainda está na fila recusa pessoas com a senha certa.
func AcquireSlot(ctx context.Context) (*Slot, error)
func (s *Slot) Release()                                     // repetir não tem efeito
func (s *Slot) Hash(password string) (string, error)         // Argon2id 19 MiB, 2, 1
func (s *Slot) Verify(hash, password string) (bool, error)
func SealTOTP(key []byte, userID uuid.UUID, secret []byte) ([]byte, error) // AES-256-GCM, com o id como dado associado
func OpenTOTP(key []byte, userID uuid.UUID, sealed []byte) ([]byte, error)
func NewRecoveryCodes() (codes [10]string, hashes [10][]byte, err error)   // 80 bits cada
```

- Produz: `make secrets`. Nomes dos arquivos: `db_<papel>`, `mfa_key`, `browser_key_app`, `browser_key_admin` (32 bytes aleatórios cada), `webhook.key` e `webhook.pub`, `checkpoint.key` e `checkpoint.pub`, `nkey_<serviço>` com `nkey_<serviço>.pub` (`core-worker`, `audit`, `risk`, `nats-setup`), `ca.crt`, `<nome>.crt` e `<nome>.key` para servidores (`postgres-core`, `postgres-audit`, `nats`, `provider`, `core-worker`) e clientes (`core-worker-client`, `audit-client`); `ca/ca.key` separado.

**Passos**
- [ ] `totp`: teste com os vetores SHA-1 da RFC 6238 (59, 1111111109, 1111111111, 1234567890, 2000000000 e 20000000000 s, truncados a 6 dígitos), passo repetido recusado, passo vizinho aceito. Implementar.
- [ ] `credential`: senha certa, errada e hash adulterado; segredo cifrado para Ana não abre com o id de Bia; com 20 pedidos de vaga simultâneos, nunca mais de 4 a têm, e quem desiste pelo contexto não a consome. Implementar.
- [ ] `db`: papel errado dá `ErrWrongRole`; `SHOW` confirma 2 s e 3 s; `InTx` refaz em `40P01` e só refaz em `FB001` se pedido; na terceira falha, `ErrUnavailable`; erro comum não é refeito; banco que sobe 5 s depois é aguardado; banco ausente termina em até 31 s com erro que não contém a senha. Implementar.
- [ ] `tlsconf`: servidor com `clientNames` recusa quem não tem certificado, certificado de outra CA e nome fora da lista. Implementar.
- [ ] `telemetry`: sem `OTEL_EXPORTER_OTLP_ENDPOINT`, `TraceID` ainda é válido e o log JSON o contém; um `traceparent` recebido é mantido. Implementar.
- [ ] `fault`: na compilação normal, `FAULT=api.locked:kill` não tem efeito, e o nome da variável não aparece no binário (`strings`); com a tag, `kill`, `pause` e `error` funcionam e o assunto filtra. Formato: `FAULT=<ponto>:<ação>[:<assunto>]`. Implementar.
- [ ] `make secrets`: gera em pasta temporária e renomeia no fim; arquivos `0600`, pastas `0700`; segunda execução sai com erro e não altera nenhum byte; interrompida no meio, não deixa `secrets/`. Implementar.
- [ ] `make check` passa. Commits.

### Tarefa 3: eventos, NATS e assinatura de webhook

**Arquivos**
- Criar: `pkg/messages/{event.go,webhook.go}`, `pkg/platform/bus/{connect.go,reader.go}`, `core/internal/messaging/{publisher.go,setup.go,feedback.go}`, `deploy/nats/nats.conf`
- Teste: ao lado, com `nats:2.15.4` e `postgres:18.7` reais.

**Interfaces**
- Consome: `db`, `tlsconf`, `secrets`, `telemetry` e `fault` da tarefa 2.
- Produz:

```go
// pkg/messages
type Event struct {
    ID         uuid.UUID       `json:"id"`
    Seq        int64           `json:"seq"`
    Type       string          `json:"type"`
    OccurredAt time.Time       `json:"occurred_at"`
    TraceID    string          `json:"trace_id"`
    Data       json.RawMessage `json:"data"`
}   // campos e nomes seguem api/events.schema.json; se divergir, vale o esquema
func SignWebhook(key ed25519.PrivateKey, destination, id string, at time.Time, body []byte) string // "v2a,<base64>"
func VerifyWebhook(keys []ed25519.PublicKey, destination, id string, at time.Time, body []byte, header string) bool

// pkg/platform/bus
func Connect(ctx context.Context, service string) (*nats.Conn, jetstream.JetStream, error)
type Handler interface {
    Handle(ctx context.Context, e messages.Event) error                       // efeito e marca na mesma transação
    Dead(ctx context.Context, eventID string, raw []byte, lastErr string) error // nona entrega ou evento ilegível
}
func Read(ctx context.Context, js jetstream.JetStream, stream, reader string, h Handler) error

// core/internal/messaging
type Publisher struct{ /* pool, js */ }
func (p *Publisher) Run(ctx context.Context) error // só uma réplica publica por vez
func Setup(ctx context.Context, js jetstream.JetStream) error // cria fluxos e leitores; repetir não muda nada
func ResetReader(ctx context.Context, js jetstream.JetStream, reader string) error
// Leitor FEEDBACK do core-worker. B5 fornece OnAlert e B7 fornece OnCheckpoint; até lá, guardam em dead_messages.
type Feedback struct { OnAlert, OnCheckpoint func(ctx context.Context, tx pgx.Tx, e messages.Event) error }
```

**Passos**
- [ ] `webhook`: assinar e conferir; trocar corpo, id, hora ou destino invalida; várias assinaturas no cabeçalho e duas chaves aceitas; chave alheia recusada. Implementar conforme `contratos-eventos.md`.
- [ ] `nats.conf` e `Setup`: fluxos, leitores, entregas simultâneas e assuntos da tabela "Broker"; TLS e NKey obrigatórios. Teste por serviço: publica só no assunto próprio; não lê pelo leitor de outro; não cria nem apaga fluxo ou leitor; ninguém apaga mensagem.
- [ ] `Publisher`: 500 eventos criados por 10 conexões, com dois publicadores: `seq` de 1 a 500 sem lacuna, uma mensagem por evento. Repetir matando a conexão que segura a trava e com `worker.numbered` e `worker.published` em `kill`: nenhum evento perdido, nenhuma lacuna. NATS fora por 10 s: nada se perde e o processo continua de pé.
- [ ] `bus.Read`: evento repetido chega ao `Handler`, que é quem reconhece; erro segue as esperas 2, 4, 8… s a partir de `RETRY_BASE`; na nona entrega chama `Dead` sem chamar `Handle`; evento ilegível vai direto a `Dead`.
- [ ] Cada evento gerado pelo banco no teste é validado contra `api/events.schema.json`.
- [ ] `make check` passa. Commits.

### Tarefa 4: processos, HTTP e administradores pelo terminal

**Arquivos**
- Criar: `cmd/{core,provider,audit,risk}/main.go`, `core/internal/web/{problem.go,middleware.go,static.go,health.go}`, `core/internal/session/session.go`, `core/internal/appapi/server/server.go`, `core/internal/adminapi/server/server.go`, `core/internal/identity/cli/admin.go`
- Criar: `handler.go` em cada módulo de `core/internal/`, e o esqueleto de `provider/internal`, `audit/internal` e `risk/internal`
- Teste: ao lado, e `core/internal/appapi/server/routes_test.go`

**Interfaces**
- Consome: tudo das tarefas 1 a 3.
- Produz: o binário de cada serviço se chama `flowbank` e recebe o nome do serviço: `flowbank core api|admin|worker|migrate|nats-setup|reset-reader <leitor>|admin create|admin reset|admin remove`, `flowbank provider serve`, `flowbank audit migrate|serve`, `flowbank risk serve`. Comandos das etapas seguintes ainda não existem.
- Produz:

```go
// core/internal/session
type Session struct { UserID uuid.UUID; Audience, Stage string; StrongAuthAt *time.Time; TokenHash [32]byte }
// Credenciais mudaram desde que foram lidas, ou a sessão já foi encerrada. Quem chama recusa o login.
var ErrStale error
// browserEpoch é o users.browser_epoch lido junto com o hash da senha. Insere a partir de
// SELECT ... FROM users WHERE id = $1 AND browser_epoch = $2 AND disabled_at IS NULL FOR SHARE; zero linhas dá ErrStale.
func Create(ctx context.Context, tx pgx.Tx, userID uuid.UUID, browserEpoch int32, audience, stage string, strong bool) (token string, err error)
func Rotate(ctx context.Context, tx pgx.Tx, s Session, stage string, strong bool) (token string, err error)
func Revoke(ctx context.Context, tx pgx.Tx, s Session) error
func RevokeOthers(ctx context.Context, tx pgx.Tx, s Session) error // na mesma transação, soma 1 a users.browser_epoch
func From(ctx context.Context) (Session, bool) // posta pelo middleware

// core/internal/web
type Problem struct { Status int; Code, Title string; TransactionID *uuid.UUID; Fields []Field; RetryAfter time.Duration }
func (p Problem) Error() string
// Guarda um cookie para a resposta. O código gerado só escreve um Set-Cookie; as respostas deixam SetCookie vazio,
// e o StrictMiddleware já ligado em server.go escreve todos os guardados, antes do corpo.
func AddCookie(ctx context.Context, c *http.Cookie)
func Handler(audience string, api http.Handler, static fs.FS, pool *pgxpool.Pool) http.Handler
```

- Cada módulo exporta `AppHandler`, `AdminHandler` ou os dois, com os métodos gerados. `server.Server` só os incorpora; ninguém mais edita esses arquivos na etapa 1.

| Módulo | Cliente | Administrador |
|---|---|---|
| `identity` | `registerUser`, `login`, `logout`, `logoutOthers`, `submitSecondFactor`, `stepUp`, `getMe`, `changePassword`, `startSecondFactor`, `confirmSecondFactor`, `removeSecondFactor` | `login`, `logout`, `submitSecondFactor`, `stepUp`, `getMe`, `changePassword` |
| `payments` | `listWallets`, `createWallet`, `getWallet`, `getRecipient`, `createTransfer` | |
| `deposits` | `listDeposits`, `createDeposit`, `getDeposit` | |
| `reporting` | `listTransactions`, `getTransaction`, `getStatement`, `getDashboard` | |
| `notifications` | `listNotifications`, `markNotificationRead` | |
| `reversals` | `requestReversal`, `listReversalRequests` | `listReversalRequests`, `approveReversal`, `denyReversal` |
| `administration` | `lowerDailyLimit` | `findCustomer`, `getCustomer`, `listCustomerTransactions`, `listDeposits`, `listActions`, `createAction`, `confirmAction`, `denyAction`, `listAlerts`, `resolveAlert` |
| `reconciliation` | | `getSystemStatus` |

**Passos**
- [ ] `web`: um teste por linha da tabela de erros que a camada HTTP decide: 400 (três casos), 401, 403 `cross_origin`, 422 de tipo errado (`10.5`, `10.0`, `"10"`, `limit=abc`), corpo de 64 KiB + 1, JSON truncado, pânico no tratador (500 sem detalhes, com `trace_id`), `ErrUnavailable` (503 com `Retry-After: 1`), prazo de 10 s. Todos em `application/problem+json`. Cabeçalhos do navegador e `Cache-Control: no-store` conforme `seguranca.md`. A ordem é a de `contratos-api.md`.
- [ ] `session`: cookie `flowbank_app` ou `flowbank_admin`, `HttpOnly`, `SameSite=Strict`, `Path=/`, `Secure` conforme `COOKIE_SECURE`; o banco guarda só o SHA-256; prazos de 30 min e 12 h para cliente, 15 min e 8 h para administrador; `Rotate` invalida o token anterior e dá `ErrStale` se a sessão já foi encerrada; `Create` dá `ErrStale` se a senha foi trocada ou as outras sessões foram encerradas ou o administrador foi removido entre a leitura do hash e a gravação, com o teste nas duas ordens; sessão em `password` só alcança as rotas de segundo fator e saída; uma sessão de cliente nunca vale no `core-admin`, nem o contrário; `RevokeOthers` encerra as outras, preserva a atual e soma 1 a `browser_epoch`. As travas seguem a ordem `users`, `sessions`, `recovery_codes`, `second_factors`. Quem vai mudar `users` começa pelo `UPDATE`, nunca por `FOR SHARE`; depois de travar, `RevokeOthers` e `Rotate` conferem se a própria sessão ainda existe (`ErrStale`). Teste: duas sessões que se encerram ao mesmo tempo, em que só uma é aceita e essa sobra, sem deadlock.
- [ ] `AddCookie`: dois cookies guardados por um tratador saem em dois `Set-Cookie`, inclusive em resposta 204; em resposta de erro, nenhum sai. Emitir e conferir o cookie de navegador conhecido é da frente B1.
- [ ] `routes_test.go`: percorre os contratos e confere que toda operação está ligada, que as protegidas respondem 401 sem sessão e que, com sessão, respondem 501 em `problem+json`.
- [ ] Processos: cada um inicia com o seu papel e se recusa com outro; `core api` não recebe chave do NATS nem do provedor; `/healthz` e `/readyz` conforme a especificação; `SIGTERM` termina as requisições em andamento em até 10 s. O `core-worker` escuta webhooks em 8443 com TLS e responde 501; o `provider` publica a página em uma porta e a API interna, com TLS mútuo, em outra; `audit` e `risk` conectam aos seus dados e ao broker e não consomem nada ainda.
- [ ] `admin create`: lê do terminal, sem eco na senha; mostra QR code em texto e os 10 códigos; nada é gravado antes de um código correto; e-mail repetido e senha fraca são recusados com mensagem clara. `admin reset` refaz o segundo fator e soma 1 a `browser_epoch`. `admin remove` usa `remove_admin`. Todos deixam evento de segurança.
- [ ] `make check` passa. Commits.

### Tarefa 5: testkit, ledger congelado e contratos de teste

**Arquivos**
- Criar: `pkg/testkit/{postgres.go,nats.go,sqlite.go,proxy.go,process.go,clock.go}`, `core/internal/coretest/{people.go,money.go,provider.go}`, `core/internal/ledger/{ledger.go,ledger_test.go}`, `core/internal/ledger/ledgertest/{contract.go,fake.go}`

**Interfaces**
- Produz, **congelado a partir daqui**:

```go
// core/internal/ledger. Todas exigem uma transação aberta e não fazem COMMIT.
var ErrNotImplemented, ErrAccountNotFound error
type Account struct { ID uuid.UUID; UserID *uuid.UUID; BalanceCents int64; FrozenAt *time.Time }
type TransferParams struct {
    InitiatedBy, SourceID, DestinationID uuid.UUID
    AmountCents    int64
    Description    *string
    IdempotencyKey uuid.UUID
    RequestHash    [32]byte
    TraceID        string
    RejectionCode  string // vazio: concluída, com dois lançamentos. Preenchido: rejeitada, sem lançamento
}
// Trava em ordem de id; devolve na ordem pedida. Um id inexistente dá ErrAccountNotFound.
func Lock(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) ([]Account, error)
func Transfer(ctx context.Context, tx pgx.Tx, p TransferParams) (transactionID uuid.UUID, err error)
// Quem chama já travou o pedido e muda a situação dele para 'credited' ou 'approved' na mesma transação.
func CreditDeposit(ctx context.Context, tx pgx.Tx, depositID uuid.UUID, traceID string) (transactionID uuid.UUID, err error)
func Reverse(ctx context.Context, tx pgx.Tx, reversalRequestID uuid.UUID, traceID string) (transactionID uuid.UUID, err error)

// core/internal/ledger/ledgertest
type Ledger struct { Lock func(...); Transfer func(...); CreditDeposit func(...); Reverse func(...) } // as assinaturas acima
func Contract(t *testing.T, l Ledger)
var Fake Ledger // SQL direto, sem conferências do Go; é o que B4 e B6 usam até B2 terminar
```

- Produz, para as frentes: `testkit.Postgres(t, service) *PG`, `testkit.NATS(t)`, `testkit.Proxy(t, target)` com `Cut`, `Delay` e `SwallowResponse`, `testkit.Start(t, binary, args, env) *Process` com `Kill` e `Restart`, `coretest.Customer(t, pg, ...Option)`, `coretest.Admin(t, pg)`, `coretest.Fund(t, pg, wallet, cents)`, `coretest.At(t, pg, when, fn)` para registros no passado, `coretest.FakeProvider(t)`.

**Passos**
- [ ] `Contract`, com estes casos: transferência move os dois saldos exatos; rejeitada não move nada e grava o motivo; 1000 transferências cruzadas em 20 conexões, com saldos exatos e `pg_stat_database.deadlocks` igual; saldo insuficiente que escape da conferência dá violação de `wallet_not_negative`; depósito credita uma vez e a segunda chamada falha; papel errado para cada tipo é recusado; estorno é o espelho e a linha original fica idêntica; `Lock` com id inexistente e com ordem invertida.
- [ ] `Contract(t, Fake)` passa com PostgreSQL real e os papéis reais.
- [ ] `ledger.go` devolve `ErrNotImplemented`. `ledger_test.go` chama `Contract` com as funções reais e **pula com mensagem** enquanto receber `ErrNotImplemented`. B2 termina quando nada é pulado.
- [ ] Um teste para cada recurso do `testkit` da especificação, inclusive meia-noite em segundos, evento duplicado com outro `Nats-Msg-Id`, ordem trocada e resposta de `COMMIT` engolida.
- [ ] Cinco execuções seguidas de `go test ./... -count=1 -race` passam, sem container do testcontainers sobrando.
- [ ] `make check` passa. Commits.

### Tarefa 6: frontend vazio, em paralelo

**Arquivos**
- Criar: `web/package.json` (workspaces `app`, `admin`, `shared`), `web/shared/src/{money.ts,api.ts,problem.ts,session.ts}`, `web/shared/src/components/`, `web/{app,admin}/src/{main.tsx,routes.tsx}`, `web/{app,admin}/src/mocks/handlers.ts`, `web/{app,admin}/src/features/<frente>/` com uma tela vazia por rota

**Interfaces**
- Consome: `api/app.openapi.yaml` e `api/admin.openapi.yaml` da tarefa 1.
- Produz: `parseCents(text: string): number | null`, `formatCents(cents: number): string`, `createClient<paths>(baseUrl)`, `ApiProblem` com `code` e `fields`; rotas já registradas para todas as telas, para que F1 a F4 só editem as suas pastas.

**Passos**
- [ ] `money.test.ts`: `0,29`→29, `1,15`→115, `4,35`→435, `1.234,56`→123456, `12`→1200, `1,2`→120, ` 12 `→1200, `,50`→50; `1234.56`, `1.23`, `1,234`, `-1`, `1e3`, vazio e texto→`null`; acima de `100000000`→`null`. `formatCents(123456)`→`R$ 1.234,56`, com espaço comum normalizado no teste. Implementar sem `parseFloat` nem `Number()` sobre o texto com decimais.
- [ ] Tipos gerados por `openapi-typescript`; `npm run generate` seguido de `git diff --exit-code` passa.
- [ ] MSW responde a todas as operações dos dois contratos com dados fictícios válidos; um teste percorre os contratos e falha se faltar uma.
- [ ] Componentes compartilhados: campo de dinheiro, botão, aviso de erro a partir de `ApiProblem`, esqueleto de carregamento e diálogo, com nome acessível, foco visível e uso só pelo teclado, testados. Interface em português.
- [ ] Vite em 5173 e 5174 repassando `/v1`; `npm run build` sem script embutido no HTML, para respeitar a CSP; espera máxima de 15 s por chamada.
- [ ] `npm run check` (tipos, lint, testes, build, `npm audit --audit-level=high`) passa. Commits. Não editar nada fora de `web/`.

### Tarefa 7: Docker, integração e prova da etapa

**Arquivos**
- Criar: `Dockerfile`, `.dockerignore`, `compose.yaml`, `.env.example`, `deploy/observability/`, `README.md`, `tests/smoke/smoke.sh`
- Alterar: `Makefile` (`make check` passa a incluir `web`; `make smoke`)

**Passos**
- [ ] `Dockerfile` com um alvo por serviço: sem root, sistema de arquivos só de leitura, sem capacidades, sem código de outro serviço e sem `faultinject`. As duas aplicações web entram nas imagens de `core-api` e `core-admin`, cada uma só a sua.
- [ ] `compose.yaml` conforme `operacao.md` e `servicos.md`: projeto `flowbank`, quatro redes, cinco volumes, limites de memória, `restart: unless-stopped`, segredos só para quem precisa, portas só em `127.0.0.1`, perfil `observability` opcional.
- [ ] `smoke.sh` começa guardando `docker ps` e os horários de início dos containers alheios ao projeto. Depois: `docker compose up -d --wait`; `/healthz` e `/readyz` nas portas; página do cliente e do administrador carregam; rota protegida responde 401; dois administradores criados por entrada automatizada de teste; cada container só alcança as redes da tabela; nenhuma porta fora de `127.0.0.1`; `docker inspect` sem segredo em variável; memória por container comparada com a tabela; reinício do `postgres-core` sem intervenção; `docker compose down` e novo `up` preservam os administradores. Termina conferindo que os containers alheios têm os mesmos horários de início.
- [ ] Abrir as duas aplicações no navegador e guardar uma captura de cada.
- [ ] `README.md`: instalação, comandos, portas, como parar e apagar, e o que ainda não funciona.
- [ ] `core-api` recebe só `browser_key_app`, e `core-admin` só `browser_key_admin`.
- [ ] `make check` e `make smoke` passam em clone limpo. Commits.

---

## Pronta quando

`docker compose up` sobe os nove containers, os endereços respondem, `make check` passa, a memória medida cabe na estimativa, nenhum container de fora foi afetado, o Reviwer aprova o conjunto e o QA repete a prova a partir de um clone limpo. Só então abrem as sete frentes da etapa 1.

## Cobertura

| Item da especificação, etapa 0 | Tarefa |
|---|---|
| Dependências fixas, migrações, contratos, código gerado | 1 |
| Segredos, TLS, limites de tempo, papel do banco | 2 |
| Eventos, fluxos, retornos com ponto de encaixe | 3 |
| HTTP, sessão, erros, 501, `admin create` | 4 |
| Pontos de parada | 2 (mecanismo), 3 (`worker.*`), demais em quem escreve o fluxo |
| Testkit e assinaturas do ledger | 5 |
| Frontend | 6 |
| Compose, `make check`, memória | 1, 7 |
