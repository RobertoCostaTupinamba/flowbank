# Etapas e trabalho em paralelo

Esta página divide o trabalho. O plano detalhado, tarefa a tarefa, é do Tech Lead, depois da aprovação.

| Etapa | Entrega | Já dá para usar? |
|---|---|---|
| 0. Fundação | Esqueleto que sobe inteiro, contratos, bancos, ferramentas de teste | Não |
| 1. Conta e dinheiro | Cadastro, segundo fator, depósito pelo provedor, transferência com limite, extrato, avisos | **Sim, pelo cliente** |
| 2. Administração | Bloqueio, limites, estorno com aprovação | **Sim, completo para as duas pessoas** |
| 3. Observação independente | Auditoria, detecção de suspeitas, painéis | **Sim, com tudo que o dono pediu** |
| 4. Provas | Testes de integridade, falha, segurança e carga | Confiável |
| 5. Referência | Versão congelada e pacote do avaliador | Pronto para avaliar |

Os eventos existem desde a etapa 1, porque nascem no banco. A auditoria da etapa 3 lê todo o passado ao ser ligada.

## Estrutura do repositório

```
flowbank/
  go.mod  Makefile  Dockerfile  compose.yaml  .env.example  secrets/ (fora do git)
  api/                          cópias de trabalho dos contratos aprovados
  cmd/{core,provider,audit,risk}/main.go
  core/
    migrations/
    internal/{identity,ledger,payments,reporting}/       etapa 1
    internal/{deposits,messaging,notifications}/         etapa 1
    internal/{administration,reversals,reconciliation}/  etapa 2
    internal/{appapi,adminapi}/                          código gerado e servidores
  provider/internal/            cobranças, página, webhooks
  audit/{migrations,internal}/
  risk/internal/
  pkg/
    platform/                   config, segredos, banco, TLS, telemetria, papel do banco
    platform/fault/             pontos de parada, só em compilação de teste
    messages/                   tipos dos eventos e assinatura de webhook
    testkit/                    bancos, broker, proxies e processos para teste
  web/{app,admin,shared}/       duas aplicações e o que elas dividem
  deploy/                       papéis dos bancos, NATS, painéis e alertas
  tests/{integrity,security,e2e,load}/
```

Um serviço **não importa** o `internal` de outro: o compilador do Go impede. O que dividem está em `pkg`, e nenhum deles tem regra de negócio ali.

## Etapa 0. Fundação: uma pessoa, antes de todos

Entrega tudo que seria disputado por mais de um worker:

- todas as dependências das etapas seguintes, com versões fixas;
- migrações completas dos quatro serviços, inclusive tabelas das etapas 2 e 3, contratos e código gerado;
- `platform` com segredos, TLS, [limites de tempo](regras-financeiras.md#limites-de-tempo) e conferência do papel do banco; `make secrets`; `admin create`;
- servidores HTTP com sessão, tradução de erros, limite de corpo, origem e cabeçalhos do navegador;
- cada módulo com seu `handler.go` respondendo 501 e todas as rotas ligadas;
- publicação de eventos e criação dos fluxos no NATS;
- [pontos de parada](#pontos-de-parada) e [`testkit`](#testkit);
- no frontend: as duas aplicações com telas vazias, cliente gerado, MSW para todas as rotas e `parseCents`/`formatCents` testados;
- `compose.yaml` com redes, limites de memória e portas; `make check` com formatação, lint, testes, contrato em dia, vulnerabilidades e segredos.

**Pronta quando** `docker compose up` sobe todos os containers, os endereços respondem, `make check` passa, a memória medida cabe na [estimativa](operacao.md#containers) e nenhum container de fora do projeto foi afetado. Merece revisão antes de abrir a etapa 1.

### Pontos de parada

`platform/fault` tem uma função, `fault.Point(ctx, nome, assunto)`. Na compilação normal ela é vazia. Com `-tags faultinject`, a variável `FAULT` escolhe o ponto, a ação (`kill`, `pause` ou `error`) e, se quiser, o assunto, que é uma chave ou um id.

| Ponto | Fica em |
|---|---|
| `api.locked`, `api.entries`, `api.before_commit`, `api.after_commit` | Transferência |
| `admin.approved`, `admin.before_commit` | Aprovação de estorno |
| `worker.charge_created` | Cobrança criada no provedor, ainda não guardada |
| `worker.webhook_claimed`, `worker.before_commit` | Processamento de webhook |
| `worker.published` | Evento publicado, ainda não marcado |
| `consumer.received`, `consumer.before_ack` | Todo leitor de eventos: avisos, `audit`, `risk` |
| `provider.paid` | Origem debitada, webhook não enviado |

Um teste confere que as imagens normais não contêm o código de falha.

### Testkit

- PostgreSQL, NATS e SQLite reais, com os papéis e chaves de verdade.
- **Registros no passado:** com `core_owner`, porque a aplicação não escolhe datas. O `id` é gerado com a mesma data de `created_at`, por `uuidv7(intervalo)`.
- **Proxy TCP** na frente do banco, do broker e do provedor: corta, atrasa ou engole uma resposta, como a do COMMIT.
- **Processos de verdade:** iniciar, matar e reiniciar duas cópias de cada processo do core.
- **Provedor falso**, para o `core-worker`: assina, repete, troca a ordem, mente no valor ou se cala.
- **Duplicar um evento:** publicar de novo com outro `Nats-Msg-Id`, para passar pelo filtro do broker.

## Etapa 1. Conta e dinheiro

Cada frente é dona exclusiva dos seus diretórios.

| Frente | Diretórios | Entrega | Testa sem as outras com |
|---|---|---|---|
| **B1** Identidade | `core/internal/identity` | Cadastro, senha, segundo fator, sessões, tentativas; usada pelos dois processos web | `testkit` |
| **B2** Dinheiro | `core/internal/{ledger,payments}` | Carteiras, transferência, limite diário, idempotência | `testkit` |
| **B3** Consultas | `core/internal/reporting` | Histórico, extrato, dashboard | Registros do `testkit` |
| **B4** Depósitos e avisos | `core/internal/{deposits,notifications}` | Cobrança, webhook, consulta, avisos | Provedor falso |
| **P1** Provedor | `provider/` | Contas fictícias, cobranças, página, webhooks | Receptor falso |
| **F1** Conta | `web/app/src/features/{auth,security,wallets,dashboard}` | Entrada, segundo fator, carteiras, dashboard | MSW |
| **F2** Movimentação | `web/app/src/features/{deposits,transfers,transactions,statement,notifications}` | Depósito, transferência, histórico, extrato, avisos | MSW |

**Ordem de junção:** B1, B2, B3, P1, B4, F1, F2. B2 é a frente crítica e merece o revisor mais atento.

**Pronta quando** dois clientes completam no navegador: cadastro, segundo fator, carteira, depósito pago na página do provedor, transferência acima e abaixo de R$ 1.000,00, limite atingido, aviso e extrato; e as [regras](regras-financeiras.md#as-regras) 1 a 7, 11 e 13 passam, menos a parte da 7 que olha o diário da auditoria.

## Etapa 2. Administração

| Frente | Diretórios | Entrega |
|---|---|---|
| **B5** Atos | `core/internal/administration` | Clientes, bloqueio, limites, sessões, segunda pessoa, alertas |
| **B6** Estornos | `core/internal/reversals` | Pedido, aprovação, negação, vencimento |
| **B7** Conferência | `core/internal/reconciliation` | Reconciliação, métricas, `republish` |
| **F3** Administração | `web/admin` | Todas as telas do administrador |
| **F4** Estorno do cliente | `web/app/src/features/{reversals,limits}` | Pedido, acompanhamento, limite, carteira bloqueada |

**Pronta quando** dois administradores bloqueiam, desbloqueiam, mudam limite e aprovam estornos abaixo e acima de R$ 1.000,00 no navegador; e as regras 8, 9, 12 e 14 passam.

## Etapa 3. Observação independente

| Frente | Diretórios | Entrega |
|---|---|---|
| **A1** Auditoria | `audit/` | Diário, provas, comparação com core e provedor, comandos |
| **R1** Risco | `risk/` | Regras, alertas, reprocessamento |
| **O1** Observabilidade | `deploy/observability` | Painéis e alertas, inclusive por ausência de dados |

As três são independentes entre si. **Pronta quando** as regras 7, inteira, e 15 passam, cada regra de suspeita dispara em um cenário feito para ela e **não** dispara no uso normal, e os alertas aparecem ao parar cada processo.

## Etapa 4. Provas

| Parte | Diretório | Conteúdo |
|---|---|---|
| Integridade | `tests/integrity` | As 15 regras contra o sistema inteiro. A 10 percorre toda a tabela de quedas |
| Segurança | `tests/security` | Cada teste do [modelo de ameaças](modelo-de-ameacas.md#ameaças-e-controles) e a lista ASVS, requisito a requisito |
| Ponta a ponta | `tests/e2e` | Os fluxos com dois clientes e dois administradores, o pedido sem resposta, a sessão que vence no meio, a troca de usuário entre abas |
| Carga | `tests/load` | As metas abaixo; termina com as três conferências saindo com 0 |

Os testes podem ser escritos desde a etapa 1, a partir dos contratos. Para as regras 3, 5, 10 e 11, o QA **quebra a regra de propósito** e confirma que o teste falha.

### Meta de carga

**Sujeita à confirmação do dono.** Mede se o desenho se sustenta nesta máquina, não capacidade de produção.

| Cenário | Meta proposta |
|---|---|
| 50 usuários simultâneos por 5 minutos, cerca de 50 requisições por segundo, metade consultas e metade operações, entre 100 carteiras | 95% das respostas em até 500 ms; no máximo 0,1% de 503 |
| 50 usuários enviando da mesma carteira, com outros 10 usando as suas | Sem meta para a carteira disputada. Para os outros 10, 95% em até 1 s |
| Atraso dos eventos durante os dois | Diário em dia em até 30 s depois do fim |
| Integridade, sempre | 100%: nenhum débito a mais ou a menos |

## Etapa 5. Versão de referência

README, relatório de segurança e consistência, relatório de colaboração. Depois, a versão é congelada.

**Como a versão é preservada**, tudo local e sem envio externo:

1. Marcação anotada `ref-1.0.0` no git, no commit em que todas as provas passaram.
2. `git bundle` com o histórico até ela, um arquivo que se clona sem servidor.
3. Imagens exportadas com `docker save`, com o resumo de cada uma, inclusive as de PostgreSQL, NATS e observabilidade.
4. Lista de componentes (SBOM), resultado das provas e `SHA256SUMS` de tudo, em `~/flowbank-ref-1.0.0/`, só de leitura.

Correções posteriores seguem em outra versão. **A de referência nunca muda**, para que um achado possa ser reproduzido.

**O que o avaliador recebe**

| Recebe | Não recebe, até entregar o relatório |
|---|---|
| O código da versão (`git archive`, sem histórico), as imagens, a SBOM e o README | Relatórios internos de segurança, de QA e de revisão, que ficam fora da marcação |
| Requisitos, arquitetura, contratos, modelo de ameaças e limites aceitos | Histórico do git, conversas e notas de quem construiu |
| `make demo`, que cria clientes e administradores fictícios com senhas próprias | Os segredos do ambiente de desenvolvimento |
| As regras abaixo | |

Os limites aceitos vão junto para que ele não gaste tempo redescobrindo, mas possa contestá-los. O avaliador não pode ter participado do desenvolvimento.

**Regras da avaliação:** só em 127.0.0.1 e nas redes do projeto `flowbank`; em cópia própria, com segredos próprios; dados fictícios; **sem tocar em containers, volumes ou portas de fora do projeto**; sem ferramenta que envie dados para fora; sem esgotar memória ou disco da máquina. Cada achado traz passos, efeito, gravidade e a regra ou ameaça atingida. O avaliador não corrige.
