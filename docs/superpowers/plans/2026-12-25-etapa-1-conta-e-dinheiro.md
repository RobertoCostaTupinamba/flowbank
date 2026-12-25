# FlowBank, etapa 1: conta e dinheiro. Plano de implementação

> **Para agentes:** SUB-SKILL OBRIGATÓRIA: superpowers:subagent-driven-development, coordenada pelo Tech Lead. Cada tarefa vai para um worker e recebe uma revisão independente antes de ser juntada. Os passos usam `- [ ]`. Workers não criam subagentes.

**Objetivo:** duas pessoas usam o FlowBank pelo navegador: criam conta, ligam o segundo fator, depositam pelo provedor simulado, transferem dentro do limite e veem extrato, histórico e avisos.

**Arquitetura:** as frentes de [etapas.md](../../architecture/etapas.md#etapa-1-conta-e-dinheiro), cada uma dona das suas pastas. Duas tarefas curtas abrem o caminho, criando o que mais de uma frente usaria; uma tarefa final junta tudo e prova o fluxo inteiro.

**Tecnologias:** as mesmas da etapa 0. Nenhuma dependência nova.

**Especificação:** `docs/architecture/`, aprovada em 24/12/2026. Quem executa lê as páginas indicadas na tarefa. Se este plano divergir dela, vale a especificação, e a divergência é relatada.

## Restrições globais

- Dinheiro é inteiro em centavos: `int64`, `BIGINT`, `INTEGER STRICT`, inteiro no JSON e no TypeScript. Nenhum `float`, `numeric`, `parseFloat` ou `Number()` sobre texto de dinheiro.
- Toda consulta filtra pela pessoa da sessão no próprio SQL. Buscar e conferir depois não passa na revisão. "É de outro" responde igual a "não existe".
- Contratos, migrações, `core/core.go`, `routes.tsx` e as assinaturas de `ledger` estão congelados. Precisou mudar: parar e perguntar.
- Cada tarefa só edita as próprias pastas. Testes que usam processos de verdade ficam na pasta do próprio módulo, em arquivo próprio, com `coretest.Process`: em `cmd/` o Go não deixa importar `coretest`.
- Ordem das travas: pedido ou chave; contas em ordem de `id`; linha do limite. Em credenciais: `users`, `sessions`, `recovery_codes`, `second_factors`.
- Logs não levam e-mail, senha, código, token, cookie, corpo nem segredo. Erro que possa repetir um valor recebido passa por `telemetry.SafeText`.
- Docker: só o projeto `flowbank` e os containers do testcontainers. Nunca tocar em `mongo`, `nats`, `rabbitmq`, `redis` e `postgres`, do dono, nem usar as portas 4222, 5432, 5672, 6379, 8222, 15672 e 27017 do computador. Vale a [regra de carga](../../architecture/etapas.md#carga-e-ataque-em-máquina-separada).
- Durante o trabalho, testar só os próprios pacotes; `make check` inteiro, uma vez, na entrega. `make smoke` só na tarefa 13.
- Sem push, publicação, serviço externo, instalação global ou telemetria. Nada pago, nada real.
- TDD, com PostgreSQL e NATS reais. Mensagens ao usuário em português; identificadores em inglês. Commits pequenos, em Conventional Commits.

## O que mais pode dar errado

Casos que a especificação supõe sem pedir teste. Cada um tem um teste na tarefa indicada.

1. **Nome, descrição ou nome de carteira só com espaços, com emoji ou com caractere de controle.** Espera-se 422 no campo, ou o texto aparado e contado em caracteres, nunca 500. (Tarefa 1; usada em 3, 6 e 9)
2. **Código colado com espaço ou hífen (`123 456`, recuperação em minúsculas).** Espera-se que valha. (Tarefa 4)
3. **Pessoa sem nenhuma carteira abre transferir, depositar ou o início.** Espera-se um convite para criar a carteira, nunca uma lista vazia sem saída. (Tarefas 11 e 12)
4. **`localStorage` cheio, bloqueado ou com conteúdo estragado ao gravar a pendência.** Espera-se que a operação não seja enviada sem a chave guardada, com aviso; uma pendência ilegível não derruba a tela. (Tarefa 12)
5. **O provedor cai com um pagamento sendo feito, e a pessoa recarrega a página.** Espera-se a situação verdadeira da cobrança, nunca um segundo débito. (Tarefa 8)

## Ordem

```
1 abertura do backend ─┬─ 3 identidade ─ 4 segundo fator e administrador ─┐
                       ├─ 5 ledger ─┬─ 6 carteiras e transferências ──────┤
                       │            └─ 9 depósitos ───────────────────────┤
                       ├─ 7 consultas ─ 10 avisos ────────────────────────┼─ 13 junção e prova ─ Reviwer ─ QA
                       └─ 8 provedor ─────────────────────────────────────┤
2 base das telas ──────┬─ 11 telas da conta ──────────────────────────────┤
                       └─ 12 telas de movimentação ───────────────────────┘
```

As tarefas 1 e 2 correm juntas. Depois, até seis workers ao mesmo tempo: quatro no backend e dois nas telas. O teto de quatro no backend existe porque cada um sobe bancos de teste no mesmo Docker em que estão os containers do dono. A 10 só espera a vaga da 7, não o resultado dela. Cada frente tem a sua worktree, a partir de `rt/flowbank-etapa-1`, que nasce da `main` e recebe cada tarefa já revisada.

| Tarefa | Worker | Por quê |
|---|---|---|
| 3, 4, 5, 6, 9 | Opus 5.6, high | Login, dinheiro e concorrência |
| 1, 13 | Opus 5.6, medium | Pontos comuns e junção |
| 2, 7, 8, 10, 11, 12 | Sonnet 5.6, medium | Telas, consultas, provedor e avisos |
| Revisão de cada uma | Codex, GPT-6.3-Astra, high | Revisor de outra origem, autorizado pelo dono em 25/12/2026 |

Duas correções seguidas sem resolver em Sonnet passam a tarefa para Opus. Se o Codex falhar ou chegar ao limite, a revisão volta para um worker novo do Claude, e o dono é avisado.

---

### Tarefa 1: abertura do backend

**Arquivos**
- Copiar: `docs/architecture/contracts/provider.openapi.yaml` do commit 8c3f050 para `docs/` e `api/`; gerar de novo os três pacotes do provedor.
- Criar: `core/internal/web/text.go`, `core/internal/session/recent.go`, com testes.
- Modificar: `core/internal/web/problem.go`, `pkg/platform/process/process.go`, `compose.yaml` (só as variáveis abaixo).
- Modificar testes: `core/internal/web/web_test.go`, `core/internal/appapi/server/routes_test.go`, `cmd/processes_test.go`.

**Interfaces que produz**

```go
// web: apara, conta caracteres Unicode e recusa caracteres de controle. problem vazio: serve.
func Text(value string, min, max int) (text, problem string)
// web: usados por mais de um módulo.
var ErrNotFound, ErrStepUpRequired Problem
func NotFoundIn(fields ...string) Problem   // 404 com as carteiras em Fields
// session: código do aplicativo aceito nesta sessão há no máximo 5 minutos, pelo relógio do banco.
func RecentCode(ctx context.Context, tx pgx.Tx, s Session) (bool, error)
// process: duração de uma variável; menor que 1ms ou ilegível impede o início.
func Interval(name string, fallback time.Duration) (time.Duration, error)
// coretest: compila cmd/core uma vez por pacote e inicia o processo com testkit.Start, os segredos de que precisa e
// endereços livres. A assinatura final é da tarefa 1.
func Process(t *testing.T, ...) *testkit.Process
// process: PROVIDER_PAGE_URL, só esquema, nome e porta. Padrão http://provider.localhost:18090.
func ProviderPage() (string, error)
```

`compose.yaml`: `PROVIDER_PAGE_URL` no `provider` e no `core-worker`, seguindo `PROVIDER_PORT`; `PROVIDER_URL` (`https://provider:8443/v1`) no `core-worker`. O Architect registra as duas em `operacao.md`.

- [ ] Contrato copiado e código gerado; `make contracts` com 0.
- [ ] Testes de `Text`: `"  Ana  "` → `"Ana"`; só espaços com mínimo 1 → recusa; 80 emojis cabem em 80; `"a\x00b"`, `"a\nb"` → recusa.
- [ ] Testes de `RecentCode`: 4 min 59 s → sim; 5 min e 1 s → não; sem código → não; sessão encerrada → `ErrStale`.
- [ ] Os três testes que esperam 501 deixam de depender de operação não implementada: usam um servidor de teste, ou conferem só o que é deles (401 sem sessão, rota existente, `Problem` do contrato). **Prova:** trocar temporariamente uma operação por uma resposta 200 não quebra nenhum deles.
- [ ] Testes que chamam `appserver.New` ou `adminserver.New` (`routes_test.go`, `web_test.go`) passam a ter `mfa_key`, `browser_key_app` e `browser_key_admin` de teste: a identidade vai lê-los ao iniciar.
- [ ] `cmd/processes_test.go`: o mundo de teste ganha um par Ed25519 de verdade em `webhook.key` e `webhook.pub`.
- [ ] `make check` com 0. Commit.

### Tarefa 2: base das telas, no estilo roxo aprovado

**Arquivos**
- Modificar: `web/shared/src/components/*`, `web/app/src/{App,routes}.tsx`, `web/{app,admin}/src/styles.css`.
- Criar: `web/shared/src/theme.css`, `web/shared/src/format.ts`, `web/app/src/queries.ts`, `web/app/src/pending/PendingNotice.tsx` (vazio, da frente 12).

**Referência:** `flowbank-estilo-roxo-b1.html`, aprovado pelo dono. Roxo `#6d1fb0`, escuro `#4f1485`, claro `#f3ebfa`; topo roxo; saldo grande; atalhos redondos; uma pergunta por vez. **Sem** logo, nome, fonte ou ilustração de marca existente.

**Interfaces que produz**
- Cores só como tokens do Tailwind (`brand`, `brand-dark`, `brand-soft`, `ink`, `muted`, `money-in`). Nenhum `blue-` nem `slate-` sobra em `web/`.
- Peças: `TextField`, `Card`, `QuickAction`, `Amount`, `ListRow`, `Question` (título, conteúdo e botão de uma pergunta por tela), `EmptyState`, `LoadMore`; as atuais, no estilo novo.
- `formatDateTime(iso)` e `formatDate(iso)`, em `America/Sao_Paulo`.
- `queries.ts`: `meQuery` e `walletsQuery`, com `queryKey` `['me']` e `['wallets']`. Consultas repetem a cada 15 s e ao voltar o foco.
- `PendingNotice` entre o cabeçalho e o conteúdo das telas com sessão.

- [ ] Testes das peças: nome acessível, erro ligado ao campo, foco visível. Contraste mínimo de 4,5:1 calculado para cada par de texto e fundo.
- [ ] Menu sem "Estornos" e "Limite", que são da etapa 2; as rotas continuam. Títulos das abas do administrador terminam em "· Administração FlowBank".
- [ ] As duas aplicações em 390 px e 1280 px de largura, sem rolagem horizontal, com foto de cada uma.
- [ ] `npm run check` com 0, inclusive a conferência da CSP: nenhum estilo embutido na página. Commit.

### Tarefa 3: identidade, parte 1 (B1)

**Pasta:** `core/internal/identity`. **Ler:** [seguranca.md](../../architecture/seguranca.md) inteira; [modelo de ameaças, contas e sessões](../../architecture/modelo-de-ameacas.md#contas-e-sessões).

**Entrega:** `RegisterUser`, `Login`, `Logout`, `LogoutOthers`, `GetMe`, `ChangePassword` no cliente; as mesmas, menos cadastro e `LogoutOthers`, no administrador; navegador conhecido; o laço de limpeza em `Loops`.

**Consome:** `attempts.Count`, `credential.*`, `session.*`, `web.ClientIP`, `web.Text`. **Produz para a 4:** a função única que termina um login, com sessão e cookies.

- [ ] Login na ordem da especificação: leitura dos contadores, vaga, contagem, conferência, desconto só na mesma janela. E-mail inexistente custa o mesmo cálculo.
- [ ] `ErrStale` no login vira 401 `invalid_credentials` e continua contado; dentro de uma sessão, 401 `unauthenticated`. Sair com `ErrStale`: 401 sem apagar o cookie e sem registrar saída.
- [ ] Testes de `etapas.md` para B1 que não usam segundo fator: login que cruza com troca, nas duas ordens; duas sessões que encerram as outras; janela que vira; limpeza contra 40 logins; já no limite com as 4 vagas ocupadas.
- [ ] Testes do modelo de ameaças: 50 palpites simultâneos, no máximo 5 conferidos; uma senha em 297 contas, 30 conferidas; cada forma de forjar o cookie de navegador conhecido; tempo igual para e-mail existente e inexistente, com menos de 10% de diferença entre as medianas.
- [ ] `worker_process_test.go`, na pasta do módulo: o processo `core worker` de verdade apaga uma sessão e um contador vencidos.
- [ ] `make check` com 0. Commit.

### Tarefa 4: identidade, parte 2 (B1, mesma worktree)

**Entrega:** `SubmitSecondFactor`, `StepUp`, `StartSecondFactor`, `ConfirmSecondFactor`, `RemoveSecondFactor` no cliente; `SubmitSecondFactor` e `StepUp` no administrador; `admin create` diz que a senha tem no mínimo 12 caracteres e pergunta de novo em vez de encerrar.

- [ ] Código de recuperação aceito sem diferença de maiúsculas, espaços e hífens; serve para entrar e trocar, nunca para `step-up` nem como código recente.
- [ ] Testes: o mesmo código 20 vezes ao mesmo tempo, um aceito; confirmar com prazo vencido; trocar sem a senha; código do aparelho novo no mesmo intervalo do antigo; sessão incompleta em **todas** as rotas dos dois contratos dá 401; token antigo depois do código dá 401.
- [ ] O restante dos cruzamentos de `etapas.md`, inclusive `admin reset`, `admin remove` e a sessão à espera do código, com código não gasto.
- [ ] Ordem das travas: operações de credencial misturadas na mesma conta, com `pg_stat_database.deadlocks` igual antes e depois.
- [ ] `make check` com 0. Commit.

### Tarefa 5: ledger (B2)

**Arquivo:** `core/internal/ledger/ledger.go`. **Ler:** [regras financeiras](../../architecture/regras-financeiras.md); o comportamento está em `ledgertest.Contract`.

**Entrega:** `Lock`, `Transfer`, `CreditDeposit` e `Reverse`, sem mudar assinaturas.

- [ ] `go test ./core/internal/ledger/...` passa com **zero** testes pulados, 3 vezes, com `-race`.
- [ ] Quebrar de propósito a ordem das travas e a leitura sob trava: o contrato falha nos dois casos. Desfazer.
- [ ] `make check` com 0. Commit. **É juntada logo, porque a tarefa 9 espera por ela.**

### Tarefa 6: carteiras e transferências (B2, mesma worktree)

**Pasta:** `core/internal/payments`. **Entrega:** `ListWallets`, `CreateWallet`, `GetWallet`, `GetRecipient`, `CreateTransfer`.

**Consome:** `ledger.*`, `transactionview.Load` na mesma transação da gravação, `session.RecentCode`, `attempts.RecipientLookup`, `db.InTx(..., "FB001")`.

- [ ] Transferência nos nove passos da especificação, e erros na ordem de [contratos-api.md](../../architecture/contratos-api.md#erros). `fault.Point` em `api.locked`, `api.entries`, `api.before_commit` e `api.after_commit`.
- [ ] Regra 3: 50 transferências de R$ 3,00 para carteiras diferentes, com R$ 10,00: 3 × 201, 47 × 422, nenhum 5xx, sobra R$ 1,00.
- [ ] Regra 4: 50 pedidos iguais em dois processos `core-api`: 50 × 201 com o mesmo `id`, um débito; reiniciar e repetir devolve o mesmo.
- [ ] Regra 5: 1000 transferências cruzadas, saldo exato e nenhum deadlock novo.
- [ ] Regra 11: 50 × R$ 300,00 de três carteiras, limite R$ 5.000,00: 16 e 34; de novo sem a conferência do Go: 16; sem código recente: 3 e 47. Limite baixado no meio e virada do dia.
- [ ] Teto de 24 horas: R$ 1.000,01 com 23 h 59 min → 403 `second_factor_too_new`; com 24 h → 201. Código de 6 minutos → 403 `step_up_required`, chave livre para repetir.
- [ ] Quedas do `core-api` da [tabela](../../architecture/regras-financeiras.md#quedas), com os pontos de parada e `SwallowCommit`: exatamente um débito.
- [ ] `coretest.WantReconciled` no fim de cada teste que move dinheiro. `make check` com 0. Commit.

### Tarefa 7: consultas (B3)

**Pasta:** `core/internal/reporting`. **Entrega:** `ListTransactions`, `GetTransaction`, `GetStatement`, `GetDashboard`.

- [ ] Ids da página primeiro, depois `transactionview.Load` uma vez. Cursor é o id da transação. `wallet_id` alheio → 404.
- [ ] `idempotency_key` só acha transferência da própria pessoa; a chave de outra dá lista vazia.
- [ ] Extrato: `balance_after_cents` confere com a soma linha a linha; `from` e `to` inclusivos, no fuso de São Paulo, conferidos em 23:59 e 00:00.
- [ ] Dashboard: 30 dias sempre, por `business_day`; movimento entre carteiras próprias fora dos dois lados.
- [ ] Itens novos no meio da paginação não repetem nem escondem linhas. `EXPLAIN` das três listas com 100 mil transações, sem leitura da tabela inteira.
- [ ] `make check` com 0. Commit.

### Tarefa 8: provedor simulado (P1)

**Pasta:** `provider/`. **Ler:** [depósito](../../architecture/regras-financeiras.md#depósito), [webhooks](../../architecture/contratos-eventos.md#webhooks-do-provedor), [ameaças do provedor](../../architecture/modelo-de-ameacas.md#provedor-e-webhook).

**Entrega:** as três operações da API interna; página `GET /pay/{token}` e o envio dela, para pagar ou recusar; laço de webhooks; vencimento por `CHARGE_TTL`; `flowbank provider account fund <conta> <centavos>`, `charge show <referência>` e `charge return <referência>`, como em [operação](../../architecture/operacao.md).

- [ ] Token de 256 bits calculado como em [ADR 022](../../architecture/adr/022-endereco-de-pagamento.md), conferido com o exemplo de `contratos-eventos.md`, e guardado como hash: repetir a criação, também 20 vezes ao mesmo tempo, devolve uma cobrança e o mesmo endereço. `payment_url` começa com `process.ProviderPage()`. Token errado em um caractere: 404 igual ao inexistente.
- [ ] Débito, situação e webhook na mesma transação do SQLite. 20 pagamentos ao mesmo tempo: um débito. `fault.Point` em `provider.paid`: cai, volta, envia, e a página recarregada mostra "Pago".
- [ ] Envio para `WEBHOOK_URL`. Repetição de `RETRY_BASE` (2 s), dobrando até 10 min, por 24 h, com o mesmo `webhook-id` e assinatura nova a cada tentativa.
- [ ] Página em português, sem JavaScript, com os cabeçalhos de segurança do core, corpo limitado e `http.CrossOriginProtection`: `Origin` alheio → 403. 404 e 400 também em português. Aparência própria, para ficar claro que é outra empresa.
- [ ] `provider/internal/api/api.go` registra erro só por `telemetry.SafeText`. 503 do contrato novo quando não responder em 10 s.
- [ ] `make check` com 0. Commit.

### Tarefa 9: depósitos (B4, depois da 5 juntada)

**Pasta:** `core/internal/deposits`. **Entrega:** `CreateDeposit`, `ListDeposits`, `GetDeposit`; `WebhookHandler`; em `Loops`, criação da cobrança, processamento do webhook e consulta.

**Consome:** `ledger.CreditDeposit`, `messages.VerifyWebhook`, `process.{WebhookDestination,ProviderPage,Interval}`, `coretest.FakeProvider`.

- [ ] Webhook guardado com os bytes exatos antes do 204; 400 e 401 como na tabela; conferido de novo ao processar; tentativa contada antes; morto depois de 8.
- [ ] Uma linha de teste para cada linha da tabela de [situações do depósito](../../architecture/regras-financeiras.md#depósito).
- [ ] Regra 13: o mesmo aviso 20 vezes ao mesmo tempo, e junto com a consulta, credita uma vez. `core_api` e `core_admin` não criam depósito.
- [ ] Provedor que redireciona: nenhuma chamada no destino, pedido continua `requested`. Endereço de pagamento que não comece com `ProviderPage() + "/pay/"`, como `javascript:` ou `http://provider.localhost:18090@outro.example/`: não avança.
- [ ] Teto de R$ 10.000,00 por dia → 422 `daily_deposit_limit_exceeded`, também com pedidos simultâneos.
- [ ] `fault.Point` em `worker.charge_created`, `worker.webhook_claimed` e `worker.before_commit`. `worker_process_test.go`, na pasta do módulo, prova os laços no processo de verdade.
- [ ] `make check` com 0. Commit.

### Tarefa 10: avisos (B4, pasta própria)

**Pasta:** `core/internal/notifications`. **Entrega:** `ListNotifications`, `MarkNotificationRead`; o leitor `notifications` em `Loops`, com `bus.Read`.

- [ ] Um teste por tipo de evento da [tabela](../../architecture/contratos-eventos.md#eventos), inclusive os da etapa 2, gerados direto no banco: quem recebe, qual `kind`, e quem **não** recebe.
- [ ] Evento repetido com outro `Nats-Msg-Id`: um aviso. Fora de ordem: todos os avisos.
- [ ] Mensagem que falha 8 vezes vai para `dead_messages` com `consumer = 'notifications'`, e as outras passam.
- [ ] Marcar aviso alheio → 404. `worker_process_test.go`, na pasta do módulo, prova o leitor no processo de verdade.
- [ ] `make check` com 0. Commit.

### Tarefa 11: telas da conta (F1)

**Pastas:** `web/app/src/features/{auth,security,wallets,dashboard}`.

**Entrega:** entrar, código, cadastro, `SessionGate`, sair, segurança, segundo fator com QR em SVG e códigos de recuperação, carteiras e início.

- [ ] **Primeiro commit: entrar e início.** O Tech Lead manda as fotos ao dono antes do resto.
- [ ] `setSessionUser` ao entrar e sair; troca de usuário em outra aba limpa e recarrega; 401 leva ao login; 401 ao sair chama `GET /me` e repete o `DELETE` se der 200.
- [ ] Trocar de aparelho avisa, antes, que o código é gasto ao começar. Códigos de recuperação mostrados uma vez, com confirmação de que foram guardados.
- [ ] Início sem carteira convida a criar uma. O código da carteira pode ser copiado para quem vai transferir.
- [ ] Testes com MSW para cada `code` de erro que estas rotas devolvem. `npm run check` com 0. Commit.

### Tarefa 12: telas de movimentação (F2)

**Pastas:** `web/app/src/features/{deposits,transfers,transactions,statement,notifications}`, `web/app/src/pending`.

**Entrega:** transferir e depositar, uma pergunta por vez; situação do depósito; histórico, transação e extrato; avisos; pendências.

- [ ] **Primeiro commit: transferir.** O Tech Lead manda as fotos ao dono antes do resto.
- [ ] Uma linha de teste para cada linha da [regra para o frontend](../../architecture/regras-financeiras.md#regra-para-o-frontend): chave gravada antes do envio, repetição em 1, 2 e 4 s, "Verificar", "Enviar de novo" com a mesma chave, "Verificando" até 15 s, pendência de outra pessoa invisível.
- [ ] `localStorage` que recusa gravar: não envia e avisa. Pendência estragada é ignorada sem derrubar a tela.
- [ ] 0,29, 1,15 e 4,35 saem como 29, 115 e 435. Acima do teto, `StepUpDialog` e a mesma chave.
- [ ] Depósito consulta a cada 2 s até ter endereço e a cada 5 s depois; o endereço abre em outra aba com `noopener`.
- [ ] Aviso novo recarrega saldo, extrato, histórico e início. `npm run check` com 0. Commit.

### Tarefa 13: junção e prova

**Arquivos:** `tests/smoke/smoke.sh`, `cmd/flow_test.go`, `README.md`.

- [ ] Juntar na ordem 1, 2, 3, 5, 7, 8, 4, 6, 9, 10, 11, 12, cada uma já revisada. Nenhuma operação da etapa 1 responde 501; as da etapa 2 continuam.
- [ ] `cmd/flow_test.go`, com os processos de verdade e o provedor de verdade: três pessoas, depósito, transferências, rejeição e avisos. Depois de cada passo, o saldo de **cada uma** e a soma (regra 2); `trace_id`, autor e hora de cada transação (regra 7); transferência com o id de um depósito como chave não impede o crédito (regra 4).
- [ ] Ids alheios em todas as rotas com `{id}`: 404. Campos a mais (`role`, `status`, `initiated_by`): nada muda.
- [ ] `make smoke` faz, no Docker, cadastro, depósito pago na página do provedor, transferência e extrato, e continua conferindo rede, memória e sobras.
- [ ] README: como usar as telas, com contas fictícias. `make check` e `make smoke` com 0. Commit.

## Depois das tarefas

1. **Reviwer:** revisão final da etapa inteira.
2. **QA:** em cópia limpa, dois clientes no navegador completam o que `etapas.md` pede em "Pronta quando", e as regras 1 a 7, 11 e 13 são quebradas de propósito para ver o teste falhar.
3. **Dono:** resumo, fotos, riscos e o que não foi testado, com o pedido para levar à `main`.

**Ao abrir:** remover as cinco cópias de trabalho da etapa 0 já contidas na `main` (`docker`, `http`, `ledger`, `processos`, `web`), sem forçar. A `flowbank-fundacao` fica até a etapa 1 ser juntada.

**Fica para depois:** estorno, limite pela própria pessoa e telas do administrador (etapa 2); auditoria e risco (3); carga e ponta a ponta automatizado no navegador (4).
