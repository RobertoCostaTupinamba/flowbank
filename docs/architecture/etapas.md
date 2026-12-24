# Etapas e trabalho em paralelo

Esta página divide o trabalho. O plano detalhado, tarefa a tarefa, é do Tech Lead.

## Estrutura do repositório

```
flowbank/
  go.mod  Makefile  Dockerfile  compose.yaml  .env.example
  cmd/flowbank/main.go        comandos api, worker, migrate, reconcile, outbox
  migrations/0001_initial.up.sql
  api/openapi.yaml            cópia de trabalho do contrato aprovado
  internal/
    api/                      código gerado do OpenAPI
    httpapi/                  servidor, sessão, erros, arquivos web
    platform/                 config, conexão, telemetria
    testkit/                  PostgreSQL de teste e dados prontos
    identity/  ledger/  payments/  reporting/
    outbox/  notifications/  reconciliation/
  deploy/                     papéis do banco, painéis e alertas do Grafana
  web/src/
    api/                      tipos gerados, cliente, dublês MSW
    app/                      rotas e moldura das telas
    shared/                   dinheiro, datas, componentes comuns
    features/{auth,wallets,dashboard,payments,transactions,statement,notifications}/
  tests/{integrity,e2e,load}/
```

## Etapa 0. Fundação: uma pessoa, antes de todos

Entrega tudo que seria disputado por mais de um worker:

- `go.mod`, `package.json` e lockfiles com **todas** as dependências das duas etapas seguintes;
- migração inicial, contrato e código gerado dos dois lados;
- `httpapi` completo: sessão, tradução de erros, limite de corpo e proteção de origem;
- cada módulo com seu `handler.go` respondendo 501 e todas as rotas já ligadas. O worker substitui o arquivo sem tocar em `main.go`;
- as interfaces abaixo;
- `testkit` com PostgreSQL real e funções para criar usuário, carteira e transação;
- no frontend: rotas com telas vazias, cliente, MSW para todas as rotas e `parseCents`/`formatCents` testados;
- `Dockerfile`, `compose.yaml` e `make check` (formatação, lint, testes e contrato em dia).

**Pronta quando** `make check` passa e `docker compose up` mostra a aplicação em `127.0.0.1:8080` com login respondendo 501.

### Interfaces entre módulos

```go
// ledger
type Account struct {
	ID           uuid.UUID
	Kind         string     // "wallet" ou "simulated_funding"
	UserID       *uuid.UUID // nil na conta do sistema
	BalanceCents int64
}

var FundingAccountID = uuid.MustParse("00000000-0000-0000-0000-000000000001")

// Lock trava as duas contas em ordem de id. A que não existir fica fora do mapa.
func Lock(ctx context.Context, tx pgx.Tx, a, b uuid.UUID) (map[uuid.UUID]Account, error)

// Post grava os dois lançamentos. Exige Lock antes, na mesma tx.
func Post(ctx context.Context, tx pgx.Tx, transactionID, source, destination uuid.UUID, amountCents int64) error

// reporting: transação vista por viewer; ErrNotFound se ele não puder vê-la.
func (r *Reader) Transaction(ctx context.Context, viewer, id uuid.UUID) (api.Transaction, error)

// httpapi: usuário da sessão, posto no contexto pelo middleware.
func UserID(ctx context.Context) uuid.UUID
```

`outbox.Append` e `outbox.Handler` estão em [contratos dos eventos](contratos-eventos.md#interface-interna).

## Etapa 1. Seis frentes ao mesmo tempo

Cada frente é dona exclusiva dos seus diretórios.

| Frente | Diretórios | Entrega | Testa sem as outras com |
|---|---|---|---|
| **B1** Identidade | `internal/identity` | Cadastro, login, saída, limites | `testkit` |
| **B2** Dinheiro | `internal/ledger`, `internal/payments` | Carteiras, depósito, transferência, estorno, idempotência | `testkit` e um `Reader` falso |
| **B3** Consultas | `internal/reporting` | Histórico, extrato, dashboard | Transações criadas pelo `testkit` |
| **B4** Eventos e conferência | `internal/outbox`, `internal/notifications`, `internal/reconciliation`, `deploy/grafana` | Entrega, avisos, reconciliação, painéis e alertas | Eventos criados pelo `testkit` |
| **F1** Conta e visão geral | `web/src/features/{auth,wallets,dashboard}` | Entrada, carteiras, dashboard | MSW |
| **F2** Movimentação | `web/src/features/{payments,transactions,statement,notifications}` | Depósito, transferência, estorno, histórico, extrato, avisos | MSW |

`outbox.Append` é entregue pronto na etapa 0, porque B2 depende dele: fica em `internal/outbox/append.go`, congelado. B4 cria os demais arquivos do pacote.

B2 é a frente crítica. Merece o revisor mais atento e deve ser revisada antes de B3 e B4.

**Congelados na etapa 1:** tudo fora dos diretórios da tabela, inclusive contrato, migração, manifestos e lockfiles. Quem precisar mudar pede ao Tech Lead; a mudança entra na base e todas as frentes se atualizam.

O QA pode escrever `tests/integrity` e `tests/e2e` em paralelo a partir dos contratos, mas só executa na etapa 2.

## Etapa 2. Integração

Juntar B1, B2, B3, B4, F1 e F2, nessa ordem, com `make check` a cada junção. Pronta quando dois usuários completam no navegador: cadastro, carteira, depósito, transferência, aviso, extrato e estorno.

## Etapa 3. Provas

| Parte | Diretório | Conteúdo |
|---|---|---|
| Integridade | `tests/integrity` | As dez regras, a tabela de quedas, eventos duplicados e envenenados |
| Ponta a ponta | `tests/e2e` | Os fluxos com dois usuários e o acesso a recursos alheios |
| Carga | `tests/load` | Transferências cruzadas e concentradas em uma carteira; termina com `flowbank reconcile` igual a zero |

## Etapa 4. Fechamento

README, relatório de segurança e consistência, relatório de colaboração. Um documento por pessoa.
