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
  cmd/{core,provider,audit,risk,gate}/main.go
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
- **as assinaturas do `ledger` congeladas**, com os testes delas escritos: `Lock`, `Transfer`, `CreditDeposit` e `Reverse`. Depósitos (B4) e estornos (B6) dependem delas, e B2 as implementa sem mudá-las;
- publicação de eventos e criação dos fluxos no NATS, e o laço que lê os dois retornos, com um ponto de encaixe para cada dono;
- **os laços do `core-worker`**: `deposits`, `notifications` e `identity` exportam `Loops(pool, js)`, ainda vazio, e `core/core.go` só os junta;
- **as [peças comuns](#peças-comuns)**: limite de tentativas, leitura de uma transação e paginação;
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
| `worker.numbered` | Evento numerado, ainda não publicado |
| `worker.published` | Evento publicado, ainda não marcado |
| `audit.checkpoint_stored`, `audit.checkpoint_sent` | Prova gravada e não enviada; enviada e não marcada |
| `consumer.received`, `consumer.before_ack` | Todo leitor de eventos: avisos, `audit`, `risk` |
| `provider.paid` | Origem debitada, webhook não enviado |

Um teste confere que as imagens normais não contêm o código de falha.

### Peças comuns

São usadas por mais de uma frente. Nascem prontas e testadas, não como esqueleto, antes de a etapa 1 abrir.

| Peça | Onde | Quem usa | Dono depois |
|---|---|---|---|
| Limite de tentativas | Pacote próprio dentro de `core/internal/identity` | B1, no login; B2, na consulta de destinatário; B5, na de cliente. Ninguém escreve direto em `auth_counters` | B1 |
| Leitura de uma transação | `core/internal/reporting/transactionview` | B2, na resposta da transferência; B3, nas consultas | B3 |
| Paginação | `core/internal/web/page.go` | B3 e B4; na etapa 2, B5 e B6 | Ninguém a muda na etapa 1 |

```go
// transactionview: na ordem de ids; o que não existe ou viewer não pode ver fica de fora.
func Load(ctx context.Context, q Querier, viewer uuid.UUID, ids ...uuid.UUID) ([]appapi.Transaction, error)

// web: a consulta usa id < before, ORDER BY id DESC, LIMIT size + 1.
func Page(cursor *string, limit *int) (before uuid.UUID, size int, err error)
func Cut[T any](rows []T, size int, id func(T) uuid.UUID) (items []T, next *string)
```

- **`Load` é o único lugar que decide** quem vê uma transação, como cada lado aparece e o valor de `reversal_requestable`. `Querier` tem só `Query`: serve o conjunto de conexões ou a transação aberta.
- **B2 chama `Load` na mesma transação que grava**, antes do `COMMIT`, e também quando a chave se repete. Se a leitura falhar, nada foi gravado.
- **B3 busca primeiro os ids da página**, com os filtros, e depois chama `Load` uma vez para todos. Lista vazia em `GET /transactions/{id}` é 404.
- **O cursor é o `id` do último item.** No extrato, é o id da **transação**, que aparece uma só vez por carteira. O número do lançamento é um contador do sistema inteiro e não sai da API.
- Cursor malformado dá 422. Um id que não é da lista não mostra nada de outra pessoa, porque a consulta continua filtrando por quem pede.

### Testkit

- PostgreSQL, NATS e SQLite reais, com os papéis e chaves de verdade.
- **Registros no passado:** com `core_owner`, porque a aplicação não escolhe datas. O `id` é gerado com a mesma data de `created_at`, por `uuidv7(intervalo)`.
- **Proxy TCP** na frente do banco, do broker e do provedor: corta, atrasa ou engole uma resposta, como a do COMMIT.
- **Processos de verdade:** iniciar, matar e reiniciar duas cópias de cada processo do core.
- **Provedor falso**, para o `core-worker`: assina, repete, troca a ordem, mente no valor, redireciona ou se cala.
- **Duplicar um evento:** publicar de novo com outro `Nats-Msg-Id`, para passar pelo filtro do broker.
- **Trocar a ordem dos eventos:** segurar a confirmação do primeiro no proxy. Os leitores com 64 entregas simultâneas recebem os seguintes antes. Para o `audit`, que recebe um por vez, o teste publica `seq` fora de ordem direto no broker.
- **Perder os eventos:** a exclusão de mensagens é proibida a todos, então o teste para o NATS, apaga o volume dele, roda `nats-setup` e depois `republish`.
- **Contas prontas:** clientes e administradores criados direto no banco, porque o cadastro aceita 30 por minuto; segundo fator com segredo conhecido e data de ligação escolhida, para não esperar 24 horas.
- **Muitos logins do mesmo endereço:** o teste apaga `auth_counters` com `core_owner` entre as rodadas, ou guarda o cookie de navegador conhecido. O de carga abre as sessões antes de medir.
- **Relógio do código:** o gerador de TOTP dos testes escolhe o intervalo de 30 segundos, e a conferência do código recebe a hora por parâmetro. Cada código vale uma vez, e o teste não pode esperar o próximo.
- **Meia-noite:** o esquema é aplicado com um fuso de teste em que ela chega em segundos.
- **Provedor:** contas fictícias com saldo escolhido pelo teste.
- **Tempos curtos:** todas as [variáveis de intervalo](operacao.md#configuração) em milissegundos.

## Etapa 1. Conta e dinheiro

Cada frente é dona exclusiva dos seus diretórios.

| Frente | Diretórios | Entrega | Testa sem as outras com |
|---|---|---|---|
| **B1** Identidade | `core/internal/identity` | Cadastro, senha, segundo fator, sessões, tentativas, navegador conhecido; usada pelos dois processos web; o laço que apaga `sessions` e `auth_counters` vencidos | `testkit` |
| **B2** Dinheiro | `core/internal/{ledger,payments}` | Carteiras, transferência, limite diário, idempotência; o crédito que B4 usa | `testkit` |
| **B3** Consultas | `core/internal/reporting` | Histórico, extrato, dashboard | Registros do `testkit` |
| **B4** Depósitos e avisos | `core/internal/{deposits,notifications}` | Cobrança, webhook, consulta, avisos | Provedor falso. **O crédito depende do `ledger` de B2:** até ele chegar, usa a assinatura congelada, com uma versão de teste |
| **P1** Provedor | `provider/` | Contas fictícias, cobranças, página, webhooks; filtrar com `telemetry.SafeText`, de `pkg/platform/telemetry`, o erro que `provider/internal/api/api.go` registra, para que um valor recebido não vá para o log | Receptor falso |
| **F1** Conta | `web/app/src/features/{auth,security,wallets,dashboard}` | Entrada, segundo fator, carteiras, dashboard | MSW |
| **F2** Movimentação | `web/app/src/features/{deposits,transfers,transactions,statement,notifications}` | Depósito, transferência, histórico, extrato, avisos | MSW |

**Ninguém edita `core/core.go`:** B1 e B4 preenchem o `Loops` do próprio módulo. Cada um prova o seu laço com o processo `core worker` de verdade, iniciado pelo `testkit`, e não só chamando `Loops`: nenhum outro teste percebe se `core.go` deixar de ligar um módulo.

**A limpeza de B1** segue [esta regra](seguranca.md#limpeza-do-que-venceu): uma linha por transação.

**Os testes de B1 incluem**, além das linhas de contas e sessões do [modelo de ameaças](modelo-de-ameacas.md#contas-e-sessões):

- **Login que [cruza com uma troca](seguranca.md#login-que-cruza-com-uma-troca-de-credencial).** O teste para o login entre a leitura da senha e a gravação da sessão. No meio: trocar a senha, encerrar as outras sessões, um administrador encerrar as sessões, dois apagarem o segundo fator, `admin reset` e `admin remove`. Depois, o mesmo com a sessão à espera do código. Cada caso nas duas ordens, conferindo resposta, sessões restantes, cookie e código não gasto.
- **Duas sessões que mandam encerrar as outras ao mesmo tempo:** uma recebe 204 e fica; a outra, 401.
- **Ordem das travas:** login, código, troca de senha, troca de aparelho e encerramento de sessões misturados na mesma conta, com `pg_stat_database.deadlocks` igual antes e depois.
- **Janela que vira durante o cálculo da senha:** o acerto não desconta da janela nova. Somar, envelhecer a janela em 1 minuto, somar de novo e descontar com o início da primeira: o contador continua em 1.
- **Limpeza contra login:** 40 logins ao mesmo tempo, com os dois contadores, enquanto o laço apaga os vencidos, com `pg_stat_database.deadlocks` igual antes e depois. O mesmo para a limpeza de `sessions` contra trocas de senha.
- **Já no limite, com as 4 vagas ocupadas:** o 429 sai sem esperar vaga. Os 50 palpites simultâneos continuam com 5 conferidos.

**Ordem de junção:** B1, B2, B3, P1, B4, F1, F2. B2 é a frente crítica e merece o revisor mais atento.

**Pronta quando** dois clientes completam no navegador: cadastro, segundo fator, troca de aparelho, carteira, depósito pago na página do provedor, transferência acima e abaixo de R$ 1.000,00, limite atingido, aviso e extrato; e as [regras](regras-financeiras.md#as-regras) 1 a 7, 11 e 13 passam, menos a parte da 7 que olha o diário da auditoria.

## Etapa 2. Administração

**Antes de abrir**, uma pessoa só liga no `core-worker` os laços de `reversals`, `administration.OnAlert` e `reconciliation.OnCheckpoint`, ainda vazios. Depois disso, B5, B6 e B7 não editam `core/core.go`.

| Frente | Diretórios | Entrega |
|---|---|---|
| **B5** Atos | `core/internal/administration` | Clientes, bloqueio, limites, sessões, segunda pessoa, alertas; `PUT /me/daily-limit`, em que a própria pessoa baixa o limite; a leitura de `risk.alert.raised` no `core-worker` |
| **B6** Estornos | `core/internal/reversals` | Pedido, aprovação, negação, vencimento |
| **B7** Conferência | `core/internal/reconciliation` | Reconciliação, métricas, `status`, `republish`; a leitura de `audit.checkpoint.signed` no `core-worker` |
| **F3** Administração | `web/admin` | Todas as telas do administrador |
| **F4** Estorno do cliente | `web/app/src/features/{reversals,limits}` | Pedido, acompanhamento, limite, carteira bloqueada |

**Pronta quando** dois administradores bloqueiam, desbloqueiam, mudam limite e aprovam estornos abaixo e acima de R$ 1.000,00 no navegador; e as regras 8, 9, 12 e 14 passam.

## Etapa 3. Observação independente

| Frente | Diretórios | Entrega |
|---|---|---|
| **A1** Auditoria | `audit/` | Diário, provas, comparação com core e provedor, comandos, `make verify` |
| **R1** Risco | `risk/` | Regras, alertas, mensagens mortas, releitura desde o início |
| **O1** Observabilidade | `deploy/observability` | Painéis e alertas, inclusive por ausência de dados |

As três são independentes entre si. **Pronta quando** as regras 7, inteira, e 15 passam, cada regra de suspeita dispara em um cenário feito para ela e **não** dispara no uso normal, os alertas aparecem ao parar cada processo, e `make verify` sai com 3 ao parar o `core-worker`, com 1 ao adulterar o banco e com 0 no uso normal.

## Etapa 4. Provas

| Parte | Diretório | Conteúdo |
|---|---|---|
| Integridade | `tests/integrity` | As 15 regras contra o sistema inteiro. A 10 percorre toda a tabela de quedas |
| Segurança | `tests/security` | Cada teste do [modelo de ameaças](modelo-de-ameacas.md#ameaças-e-controles) e a lista ASVS, requisito a requisito. Fica [fora do pacote do avaliador](#etapa-5-versão-de-referência) |
| Ponta a ponta | `tests/e2e` | Os fluxos com dois clientes e dois administradores, o pedido sem resposta, a sessão que vence no meio, a troca de usuário entre abas; pedido antigo de segunda pessoa, aparelho novo no mesmo intervalo de 30 segundos do antigo e depois de 10 minutos, troca de aparelho com código de recuperação |
| Carga | `tests/load` | As metas abaixo; termina com `make verify` saindo com 0 |

Os testes podem ser escritos desde a etapa 1, a partir dos contratos. Para as regras 3, 5, 10 e 11, o QA **quebra a regra de propósito** e confirma que o teste falha.

### Carga e ataque em máquina separada

Em 25/12/2026, uma carga pesada contra o `gate` coincidiu com o [travamento do Docker](evidencias.md#travamento-do-docker-em-25122026), com os containers do dono dentro. A causa é provável, não provada, então a regra não depende dela: **a [meta de carga](#meta-de-carga), os testes de esgotamento e a avaliação de segurança rodam em outra máquina virtual, nunca no Docker dos containers do dono.**

| | No Docker do dia a dia: `make check`, `make smoke` | Na máquina separada |
|---|---|---|
| Conexões | Até 70 por porta: passa das 64 do `gate`, e basta | Até 600 somando tudo; a meta de carga, 60 |
| Volume | Até 100 MB por prova | Até 1 GB por prova |
| Duração | Até 1 minuto de carga | Até 5 minutos |
| Ao mesmo tempo | Uma prova de carga por vez | Uma prova de carga por vez |

Os números são uma margem de prudência, não um limite medido: as 600 conexões do primeiro `make smoke`, com 20 pedidos cada, passaram todas as vezes sem travar.

Nos dois lugares:

1. **Nada sem fim.** O número de conexões, de pedidos e o prazo ficam fixos no programa, que para sozinho mesmo que ninguém o interrompa.
2. **Fechar antes de sair.** O programa fecha as próprias conexões e termina. Nada de `docker rm -f`, `docker kill` ou `kill -9` em quem tem conexões abertas. As [provas de queda](#pontos-de-parada), que matam um processo de propósito, usam poucas conexões e nunca rodam junto com carga.
3. **Parar no primeiro sinal.** Se `docker ps` demorar mais de 5 s ou der erro, encerrar a carga, anotar a hora e avisar. Não repetir para confirmar.
4. **Acima desses números, o efeito é descrito, não provocado.**

**A máquina.** Colima, gratuito e de código aberto, em um perfil só para isto, com 8 processadores e 8 GB. **Instalá-lo depende do dono.** Sem ele, essas provas só rodam se o próprio dono parar antes os containers dele.

```bash
colima start flowbank --cpus 8 --memory 8 --disk 40 \
  --activate=false --ssh-config=false --mount <pasta da cópia do projeto>
DOCKER_CONTEXT=colima-flowbank docker compose up -d
```

- `--activate=false` mantém o Docker Desktop como padrão nos outros terminais. Antes de cada prova, `docker ps` tem de mostrar só containers do FlowBank.
- `--mount` é obrigatório: sem ele, a pasta pessoal inteira fica gravável para a máquina virtual.
- Usar outras portas no `.env`, porque o computador é o mesmo. A ferramenta de carga roda em um container na rede `publish`, para não medir o repasse de portas do Colima.
- Os resultados dizem quantos processadores e quanta memória a máquina tinha.
- **Ainda não testado:** nada disto foi instalado. O primeiro passo é rodar `make smoke` ali, com as redes isoladas.

### Meta de carga

Aprovada pelo dono em 24/12/2026. Mede se o desenho se sustenta nesta máquina, não capacidade de produção.

| Cenário | Meta |
|---|---|
| 50 usuários simultâneos por 5 minutos, cerca de 50 requisições por segundo, metade consultas e metade operações, entre 100 carteiras | 95% das respostas em até 500 ms; no máximo 0,1% de 503 |
| 50 usuários enviando da mesma carteira, com outros 10 usando as suas | Sem meta para a carteira disputada. Para os outros 10, 95% em até 1 s |
| Conexões abertas pela ferramenta de carga | No máximo 60, em [máquina separada](#carga-e-ataque-em-máquina-separada): o [`gate`](servicos.md#quem-pode-travar-uma-página) atende 64 por porta |
| Atraso dos eventos durante os dois | Diário em dia em até 30 s depois do fim |
| Integridade, sempre | 100%: nenhum débito a mais ou a menos |

## Etapa 5. Versão de referência

README, relatório de segurança e consistência, relatório de colaboração. Depois, a versão é congelada.

**Como a versão é preservada**, tudo local e sem envio externo:

1. Marcação anotada `ref-1.0.0` no git, no commit em que todas as provas passaram.
2. Uma pasta `~/flowbank-ref-1.0.0/`, só de leitura, com duas partes que nunca se misturam:

| Parte | Conteúdo |
|---|---|
| `avaliador/` | Código (`git archive`, sem histórico); imagens com `docker save`, inclusive as de PostgreSQL, NATS e observabilidade; lista de componentes (SBOM); README; `SHA256SUMS` de tudo |
| `interno/` | `git bundle` com o histórico, resultado das provas, relatório de segurança e consistência, relatório de colaboração |

O relatório de segurança é escrito direto em `interno/` e só entra no repositório depois da avaliação. O que está no repositório e não pode ir ao avaliador fica marcado em `.gitattributes` com `export-ignore`, e o `git archive` o deixa de fora sozinho: `docs/architecture/evidencias.*` e `tests/security/`. Um passo da preparação falha se algum deles aparecer no pacote. O índice da arquitetura aponta para a página de evidências, e o README do pacote explica por que esse link não abre.

3. **Ensaio de restauração, só com o pacote.** Em uma pasta vazia, sem rede e sem acesso ao repositório: conferir `SHA256SUMS`, carregar as imagens, criar segredos novos, subir com outro nome de projeto e outras portas, sem compilar nada; rodar `make demo`; fazer um depósito, uma transferência e um estorno; `make verify` tem de sair com 0. Conferir que os resumos das imagens em execução são os da lista. Depois, apagar só esse projeto. **Sem esse ensaio, a versão não é considerada congelada.**

Correções posteriores seguem em outra versão. **A de referência nunca muda**, para que um achado possa ser reproduzido.

**O que o avaliador recebe**

| Recebe | Não recebe, até entregar o relatório |
|---|---|
| A parte `avaliador/`: código, imagens, SBOM e README | A parte `interno/`: relatórios de segurança, de QA e de revisão, resultados das provas |
| Requisitos, arquitetura, contratos, modelo de ameaças e limites aceitos | [O que foi testado no desenho](evidencias.md), `tests/security`, histórico do git, conversas e notas de quem construiu |
| `make demo`, que cria clientes e administradores fictícios com senhas próprias | Os segredos do ambiente de desenvolvimento |
| As regras abaixo | |

Os limites aceitos vão junto para que ele não gaste tempo redescobrindo, mas possa contestá-los. O avaliador não pode ter participado do desenvolvimento.

**Regras da avaliação:** em [máquina separada](#carga-e-ataque-em-máquina-separada), com os limites de conexões, volume e duração de lá; só em 127.0.0.1 e nas redes do projeto `flowbank`; em cópia própria, com segredos próprios; dados fictícios; **sem tocar em containers, volumes ou portas de fora do projeto**; sem ferramenta que envie dados para fora; sem esgotar memória ou disco da máquina. Cada achado traz passos, efeito, gravidade e a regra ou ameaça atingida. O avaliador não corrige.

**Limites de rede, por escrito.** As redes seguram um container invadido, não o avaliador, que controla o Docker da máquina separada. Dela ainda se pode alcançar o computador e os bancos do dono. Para ele, vale a regra:

1. **Nunca conectar a algo de fora do projeto**, nem só para provar que a porta abre: `host.docker.internal`, o endereço do gateway, o IP da máquina, a rede local e a internet. As portas 4222, 5432, 5672, 6379, 8222, 15672 e 27017 do computador são de outros projetos do dono.
2. **Para provar saída de rede**, usar um alvo próprio: um container do avaliador, em outro projeto do Compose, com porta alta e livre. Conectar basta.
3. **Nada de varrer faixas** de endereços ou de portas. Só os nomes, os endereços e as portas dos containers do projeto avaliado.
4. **As ferramentas rodam em containers ligados só às redes isoladas**, com as imagens baixadas antes. Do computador, só as três portas publicadas em 127.0.0.1.
5. **Sem `--privileged`, `--network host`, `docker.sock` nem pastas do computador montadas**, e sem mudar a configuração do Docker. Fuga de container para a máquina é descrita, não tentada.
6. **Observabilidade desligada**, porque tem saída e roda como root. No lugar dos alertas, `make verify`.
7. **Se algo inesperado responder**, parar, anotar endereço e porta e não enviar nada.
8. **Antes e depois**, guardar nome e horário de início dos containers de fora do projeto: têm de ser iguais.
