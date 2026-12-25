# Operação e observabilidade

## Containers

| Container | Imagem | Endereço em 127.0.0.1 | Memória: esperada · limite |
|---|---|---|---|
| `postgres-core` | `postgres:18.7` | não publicado | 150 MB · 512 MB |
| `postgres-audit` | `postgres:18.7` | não publicado | 60 MB · 256 MB |
| `nats` | `flowbank`, a partir de `nats:2.15.4` | não publicado | 30 MB · 128 MB |
| `gate` | `flowbank` | `APP_PORT`, 18080; `ADMIN_PORT`, 18081; `PROVIDER_PORT`, 18090 | 10 MB · 64 MB |
| `core-api` | `flowbank` | pelo `gate` | 60 MB · 256 MB |
| `core-admin` | `flowbank` | pelo `gate` | 40 MB · 256 MB |
| `core-worker` | `flowbank` | não publicado | 40 MB · 128 MB |
| `provider` | `flowbank` | pelo `gate`, só a página de pagamento | 30 MB · 128 MB |
| `audit` | `flowbank` | não publicado | 30 MB · 256 MB |
| `risk` | `flowbank` | não publicado | 30 MB · 128 MB |
| **Total sempre ligado** | | | **cerca de 0,5 GB · 2,1 GB** |
| `observability`, opcional | `grafana/otel-lgtm:0.44.0` | `GRAFANA_PORT`, 18300 | 1 GB · 1,5 GB |
| `core-migrate`, `audit-migrate`, `nats-setup` | `flowbank` | | Rodam uma vez e saem |

**A memória esperada é uma estimativa.** Na etapa 0, os dez containers ocuparam 154 MB parados e 265 MB depois do `make smoke`, ainda sem login, cujo cálculo de senha ocupa mais. Com tudo ligado, o pior caso é 3,6 GB dos cerca de 8 GB do Docker, que é dividido com outros containers do dono. O Compose aplica os limites, para que o FlowBank nunca tome a memória deles.

**Convivência com o que já roda na máquina.** O projeto do Compose se chama `flowbank`, com redes e volumes próprios. Nenhum banco ou broker publica porta, então as portas padrão de PostgreSQL, NATS, RabbitMQ, Redis e MongoDB não são disputadas. As quatro portas publicadas ficam na faixa 18000 e são configuráveis no `.env`. O FlowBank não usa, não para e não consulta containers de fora do projeto, e só o `gate` e a observabilidade [conseguiriam alcançá-los](servicos.md#saída-de-rede).

**Uma imagem.** `flowbank` tem um binário por serviço (`core`, `provider`, `audit`, `risk` e `gate`) em alvos separados do mesmo `Dockerfile`: a imagem de cada serviço não contém o código dos outros. Roda sem root, com sistema de arquivos só de leitura e sem capacidades do Linux. Todos usam `restart: unless-stopped`, guardam até três arquivos de log de 10 MB e, menos a observabilidade, têm no máximo 256 processos. A do `nats` é a oficial com uma pasta `/data` em que qualquer usuário grava: a oficial não tem a pasta, e o Docker a criaria só para o root.

**Volumes:** `core-data`, `audit-data`, `nats-data`, `provider-data`, `risk-data`.

**Acesso.** `http://flowbank.localhost:18080`, `http://admin.localhost:18081` e `http://provider.localhost:18090`. Nomes terminados em `.localhost` apontam para a própria máquina sem configuração. Para um banco: `docker compose exec postgres-core psql -U core_auditor flowbank`.

Durante o desenvolvimento, o Vite roda fora do Docker em 5173 e 5174 e repassa `/v1`.

## Primeira instalação

Pede Docker 28 ou mais novo, por causa das [redes isoladas](adr/021-saida-de-rede.md).

1. `make secrets` cria `secrets/` com valores novos e grava `FLOWBANK_UID` no `.env`. Recusa-se a rodar se a pasta já existir, ou como root.
2. `docker compose up -d`
3. `docker compose run --rm core-migrate admin create`, duas vezes, para dois administradores.

`make demo` acrescenta clientes fictícios, com senhas aleatórias mostradas no terminal.

## Configuração

Segredos são arquivos, descritos em [serviços](servicos.md#segredos). O resto vem do ambiente:

| Variável | Padrão | Uso |
|---|---|---|
| `APP_PORT`, `ADMIN_PORT`, `PROVIDER_PORT`, `GRAFANA_PORT` | 18080, 18081, 18090, 18300 | Portas publicadas |
| `FLOWBANK_UID` | nenhum: obrigatória | Usuário e grupo de todos os containers, inclusive bancos e broker. `make secrets` grava o de quem o rodou. Os segredos têm modo 0600, e o Compose ignora `uid`, `gid` e `mode` pedidos para eles: só o dono dos arquivos os lê. Sem ela, o Compose recusa; vazia ou 0, `make secrets` recusa. De outro usuário, no Linux os containers falham com `Permission denied`; no Docker Desktop do macOS não faz diferença |
| `COOKIE_SECURE` | `true` | `false` no Compose local |
| `RETRY_BASE` | `2s` | Espera inicial. A dos eventos é lida pelo `nats-setup`, que a grava nos leitores; a dos webhooks, pelo `core-worker` e pelo `provider` |
| `RECONCILE_INTERVAL`, `AUDIT_COMPARE_INTERVAL` | `5m` | Conferências |
| `CHECKPOINT_INTERVAL` | `1m` | Provas da auditoria |
| `PROVIDER_POLL_FAST`, `PROVIDER_POLL_SLOW` | `2m`, `10m` | Consulta ao provedor, na primeira hora e depois |
| `CHARGE_TTL` | `24h` | Vencimento de uma cobrança. É prazo do provedor simulado, que faz papel de outra empresa, e só ele lê |
| `PROVIDER_PAGE_URL` | `http://provider.localhost:18090` | Onde a pessoa abre a página de pagamento, igual no `provider`, que monta o [endereço](contratos-eventos.md#endereço-de-pagamento), e no `core-worker`, que recusa qualquer outro. Só esquema, nome e porta, sem barra no fim. No Compose, a porta segue `PROVIDER_PORT` |
| `PROVIDER_URL` | `https://provider:8443/v1` | API interna do provedor, chamada pelo `core-worker`. O nome é também o conferido no certificado |
| `WEBHOOK_URL` | `https://core-worker:8443/webhooks/provider` | Para onde o `provider` envia os webhooks. O nome é também o conferido no certificado |
| `NATS_URL` | `tls://nats:4222` | Endereço do broker |
| `CORE_DB_HOST`, `AUDIT_DB_HOST` | `postgres-core`, `postgres-audit` | Bancos. É também o nome conferido no certificado |
| `WEBHOOK_DESTINATION` | `flowbank-local` | [Destino](contratos-eventos.md#webhooks-do-provedor) que entra na assinatura dos webhooks, igual no `provider` e no `core-worker`. Vazio ou com ponto, eles não iniciam |
| `HTTP_ADDR` | `:18080`, `:18081`, `:18090` | Onde `core-api`, `core-admin` e a página do `provider` escutam, dentro do container |
| `INTERNAL_ADDR` | `:8443` | Webhook no `core-worker` e API interna no `provider` |
| `DATA_FILE` | `/data/provider.db`, `/data/risk.db` | Arquivo SQLite do `provider` e do `risk` |
| `WEB_DIR` | `/web` | Arquivos da aplicação no `core-api` e no `core-admin`. Vazia não serve nenhum |
| `OTEL_EXPORTER_OTLP_ENDPOINT` | vazia | Vazia desliga só o envio; o `trace_id` continua sendo gerado |

Os tempos acima existem para que os testes usem milissegundos, e os endereços, para que usem portas livres. Regras de negócio do FlowBank (limites, prazos, valores que pedem código ou segunda pessoa) **não** são variáveis: estão no esquema ou no código, para que ninguém as afrouxe sem revisão. As da detecção são um arquivo do `risk`.

Conexões por processo: 20 no `core-api`, 10 no `core-admin`, 8 no `core-worker`, 5 no `audit` (3 no banco dele e 2 no do core). Quem não consegue uma em 2 s recebe 503. `/readyz` usa uma conexão própria, com limite de 1 s. Os [limites de tempo](regras-financeiras.md#limites-de-tempo) são fixados pelo programa ao abrir cada conexão.

**Papel do banco.** Antes de atender, cada processo confere `current_user`. Se não for o seu, registra o motivo e termina com erro.

### Conexões com o banco do core

O PostgreSQL aceita 100, e 3 são só do superusuário. O `init.sh` dá um limite a cada papel, para que um não tome o lugar dos outros:

| Papel | Limite | Conta |
|---|---|---|
| `core_api` | 42 | 2 cópias × (20 + 1 do `/readyz`) |
| `core_admin` | 22 | 2 cópias × (10 + 1) |
| `core_worker` | 20 | 2 cópias × (8 + 1), e 2 para comandos de terminal |
| `core_auditor` | 8 | 2 cópias × 2, e 4 para comandos e `psql` |
| `core_owner` | As 5 que sobram | Migração ou `admin create`, 2; cópia e `psql` |

Quem mudar o conjunto de um processo, ou quiser uma terceira cópia, refaz a conta: a soma não passa de 92.

## O que se observa

- **Traces:** cada requisição HTTP, consulta SQL, publicação e consumo. O `trace_id` fica na transação, no evento, no erro devolvido e no log, e atravessa os serviços: um só trace vai da transferência ao aviso, à auditoria e ao alerta.
- **Logs:** JSON na saída padrão, com `trace_id`. Nunca levam e-mail, senha, código, token, cookie, corpo nem segredo.
- **Métricas:** enviadas por OTLP. Nenhum rótulo leva id de pessoa, carteira ou transação.

| Métrica | Emitida por | Alerta |
|---|---|---|
| Transações por tipo e resultado; duração HTTP por rota | `core-api`, `core-admin` | |
| Idade do evento não publicado mais antigo | `core-admin` | Acima de 60 s por 2 min |
| Mensagens mortas e webhooks mortos do core | `core-admin`, que só conta: não lê o conteúdo | Acima de 0 |
| Mensagens mortas do `risk`; hora do último evento lido | `risk` | Acima de 0; mais de 5 min atrás do último publicado |
| Divergências e última reconciliação interna | `core-admin` | Acima de 0; mais de 15 min atrás |
| Depósitos em análise; depósitos sem resposta do provedor há mais de 2 h | `core-admin` | Acima de 0 |
| Webhooks com assinatura recusada | `core-worker` | Acima de 0 em 5 min |
| Idade da última prova recebida da auditoria | `core-admin` | Acima de 5 min |
| Divergências, lacunas e última conferência da auditoria | `audit` | Acima de 0; mais de 15 min atrás |
| Atrasos: evento não lido, cobrança paga e não creditada há mais de 30 min | `audit` | Acima de 0 por 10 min, com outro nome e outra cor que divergência |
| Alertas de risco abertos há mais de 24 h | `core-admin` | Acima de 0 |

O estado do `core-worker` é medido pelo `core-admin`, lendo o banco: se o próprio emitisse, a métrica sumiria quando ele parasse. Pela mesma razão, o core vigia a auditoria e a auditoria vigia o core. Todos os alertas **disparam também na ausência de dados**. Aparecem no Grafana; não há envio externo.

### Conferir sem o Grafana

**O Grafana é opcional, e sem ele nada avisa sozinho.** O substituto é um comando só:

```
make verify
```

Roda, nesta ordem, `flowbank core reconcile`, `flowbank audit verify`, `flowbank audit compare`, `flowbank core status` e `flowbank risk status`, mostra uma linha por conferência e sai com o pior resultado:

| Saída | Significa | O que fazer |
|---|---|---|
| 0 | Tudo confere | Nada |
| 3 | Atraso: evento parado há mais de 60 s, prova com mais de 5 min, cobrança paga e não creditada há mais de 30 min, mensagem morta | Ver qual processo parou. Não é adulteração, mas é a [janela](auditoria-e-risco.md#a-janela-sem-auditoria) em que uma não seria vista |
| 2 | Não conseguiu conferir alguma coisa | Ver se todos os containers estão de pé e repetir |
| 1 | **Divergência** | Repetir uma vez. Se continuar, seguir a tabela abaixo |

Quando há mais de um, vale o de cima para baixo nesta ordem: 1, 2, 3, 0. Rotina recomendada: depois de cada dia de uso e antes de `docker compose down`. Quem quiser aviso automático liga a observabilidade.

## Quando algo dá errado

| Sintoma | O que fazer |
|---|---|
| Mensagem morta | Ler `last_error`, corrigir a causa, `flowbank <serviço> replay <id>`, que anota `replayed_at` |
| Evento não publicado há mais de 60 s | [Fila de eventos parada](#fila-de-eventos-parada) |
| Nenhum dos três endereços abre | `docker compose logs gate` e `docker compose restart gate`. Se só um não abre, o problema é no serviço atrás dele |
| Uma página espera sem responder, e as outras abrem | As 64 conexões daquela porta podem estar [ocupadas](servicos.md#quem-pode-travar-uma-página). `lsof -nP -iTCP:18080` mostra o programa; fechá-lo libera a página |
| Divergência interna | Ler `reconciliation_findings` e achar a causa pelo `trace_id`. Saldo derivado errado: procedimento abaixo |
| Divergência da auditoria | 1. Rodar `make verify` de novo; se virar 0 ou 3, era atraso. 2. Se continuar 1, guardar cópia dos dois bancos e rodar `audit show <id>` para cada achado. 3. Só então tratar como possível invasão. **Parar o `core-api` é decisão do dono, com os achados na mão**; nenhum alerta manda parar sozinho |
| Atraso da auditoria | Conferir `core-worker`, `nats` e `audit`. Quando voltarem, some sozinho |
| Lacuna no diário | `flowbank core republish --from <seq>`. Se continuar, o evento foi apagado no core |
| Depósito em análise | [Devolver uma cobrança paga](#devolver-uma-cobrança-paga) |
| Contas fictícias sem dinheiro | `docker compose exec provider flowbank provider account fund <conta> <centavos>`. As contas são `a`, `b` e `c` |
| `risk` recusa iniciar: arquivo vazio | [Refazer o `risk`](#refazer-o-risk) |
| Avisos e depósitos atrasados | Conferir se `core-worker` e `nats` estão de pé ou reiniciando em laço |
| Um processo não inicia | Ler o log. Os motivos comuns são segredo ausente e papel de banco errado |
| `core-migrate` ou `audit-migrate` recusa: versão `dirty` | [Migração interrompida](#migração-interrompida) |
| Muitos 503 | Conferir `/readyz` e as travas em `pg_stat_activity`. Se nem o `psql` entra, [conexões esgotadas](#conexões-esgotadas) |

### Fila de eventos parada

As transferências continuam, mas a [auditoria não vê o que acontece](auditoria-e-risco.md#a-janela-sem-auditoria). Os eventos esperam no banco e saem em ordem quando a causa acaba. **Nunca apague, altere, pule nem marque um evento como publicado à mão:** a lacuna apareceria como fraude, e ele pode ser a prova.

1. Ler o motivo em `docker compose logs core-worker`.
2. Ver o primeiro da fila e o tamanho dela, com `docker compose exec postgres-core psql -U core_owner flowbank`:

```sql
SELECT count(*) FROM outbox_events WHERE published_at IS NULL;
SELECT id, seq, type, data->>'process' AS processo, octet_length(data::text) AS tamanho, occurred_at
  FROM outbox_events WHERE published_at IS NULL ORDER BY seq NULLS LAST, id LIMIT 1;
```

| O que se vê | Causa | O que fazer |
|---|---|---|
| Erro de conexão, prazo ou disco | O broker, não o evento | Conferir `nats` e o disco. A fila anda sozinha quando ele volta |
| Nenhum erro, e o primeiro da fila muda | Muitos eventos | Esperar. Se um processo gravou muito mais que o normal, tratar como possível invasão dele |
| O log diz que a trava está com outro | Outra réplica, que pode estar presa | A consulta abaixo mostra quem. Reiniciar o `core-worker` a solta |
| O mesmo evento é recusado, com mais de 16.384 de tamanho | O banco não deixa isso acontecer: alguém tirou a regra | Seguir os passos abaixo |
| O mesmo evento é recusado, com tamanho normal | Defeito no publicador | Corrigir o código. A fila espera |

```sql
SELECT a.pid, a.usename, a.client_addr, a.backend_start FROM pg_locks l JOIN pg_stat_activity a USING (pid)
 WHERE l.locktype = 'advisory' AND (l.classid, l.objid, l.objsubid) = (1, 0, 2);
```

**Evento grande demais.** Só o dono do banco consegue tirar a regra, então trate como possível invasão.

1. Guardar uma cópia: `docker compose exec postgres-core pg_dump -U core_owner flowbank > antes.sql`.
2. Conferir se `outbox_events_data_check` existe: `\d outbox_events`.
3. Em `deploy/nats/nats.conf`, subir `max_payload` acima do tamanho do evento, com folga, e rodar `docker compose restart nats`. O evento sai em segundos, e os outros atrás dele.
4. Voltar `max_payload` a `1048576` e reiniciar o `nats` de novo.
5. Rodar `make verify` e investigar o processo que aparece na coluna `processo`.

### Conexões esgotadas

O log do `postgres-core` diz qual é o caso:

| Mensagem | Causa | O que fazer |
|---|---|---|
| `too many connections for role "…"` | Só esse papel chegou ao limite: conexão que vaza, cópia a mais ou invasão | Reiniciar o processo dele e procurar a causa. Os outros não são afetados |
| `sorry, too many clients already` ou `could not fork new process for connection` | Alguém ocupa o banco sem entrar. [Risco aceito](servicos.md#quem-pode-atrasar-a-fila-de-eventos) | Seguir os passos abaixo |

Nem o superusuário consegue entrar, então a origem se vê de fora, pelos processos do container. Estes comandos não usam `exec`, que pode falhar com `fork: Resource temporarily unavailable`: com centenas de conexões, o container chega ao limite de 256 processos.

```bash
docker compose top postgres-core | grep -oE '[0-9.]+\([0-9]+\) authentication' | cut -d'(' -f1 | sort | uniq -c
docker network inspect flowbank_core-db \
  --format '{{range .Containers}}{{.IPv4Address}} {{.Name}}{{println}}{{end}}'
```

1. O primeiro comando conta, por endereço, as conexões paradas no pedido de senha. O normal é nenhuma ou poucas.
2. O segundo diz de que container é cada endereço. `flowbank-core-api-1` é o serviço `core-api`.
3. Guardar o log dele e pará-lo, com o nome que o segundo comando mostrou: `docker logs <nome> > suspeito.log 2>&1` e `docker stop <nome>`. O `2>&1` guarda também a saída de erro. `docker compose logs` não serve aqui: omite a última linha quando ela não termina. O banco volta na hora, e o dinheiro continua certo com qualquer um deles parado.
4. Tratar como invasão: não religar antes de achar a causa, [trocar os segredos](#trocar-um-segredo) dele e rodar `make verify`.

### Migração interrompida

A ferramenta marca a versão como `dirty` antes de aplicar o arquivo e só desmarca no fim. Se for interrompida no meio, ou se o SQL falhar, toda execução seguinte recusa. Cada arquivo entra inteiro ou não entra, mas **a marca não diz qual dos dois**: quando só o programa cai, o PostgreSQL pode terminar o arquivo sozinho.

1. Não ligar os serviços que usam esse banco. Se eles já tinham dados, guardar uma cópia com `pg_dump`.
2. Rodar a migração outra vez. Ela espera a anterior terminar, e a recusa por `dirty` garante que nada mais está em andamento.
3. Ver a versão e se o arquivo entrou, com `docker compose exec postgres-core psql -U core_owner flowbank` ou `docker compose exec postgres-audit psql -U audit_owner audit`:

```sql
SELECT version, dirty FROM schema_migrations;
\dt
```

A versão 1 entrou se a lista tem outras tabelas além de `schema_migrations`. Nas seguintes, procurar algo que o arquivo `NNNN` daquela versão cria ou muda: basta uma coisa, porque entram todas juntas.

| O arquivo | Comando |
|---|---|
| Entrou | `UPDATE schema_migrations SET dirty = false;` |
| Não entrou, versão 1 | `TRUNCATE schema_migrations;` |
| Não entrou, versão 2 ou maior | `UPDATE schema_migrations SET version = version - 1, dirty = false;` |

4. Se o log da primeira falha mostra erro de SQL, e não queda de conexão, corrigir o arquivo antes: ele falharia de novo.
5. Rodar `docker compose run --rm core-migrate` ou `docker compose run --rm audit-migrate`. Tem de sair com 0. Conferir a versão de novo e ligar os serviços.

**Não marcar como aplicado sem conferir.** Os serviços ligariam em um banco incompleto.

### Trocar um segredo

| Segredo | Como, sem perder dados |
|---|---|
| Senha de papel do banco | `ALTER ROLE`, trocar o arquivo, reiniciar o processo |
| Chave de webhook | Gerar o par novo; incluir a pública no core; o provedor assina com as duas; retirar a antiga. Os endereços de pagamento já entregues continuam abrindo até a cobrança vencer, mesmo que a troca seja por vazamento: quem tem a chave antiga ainda poderia pagar ou recusar essas cobranças, com dinheiro fictício |
| Chave das provas | Gerar o par novo e guardar a pública antiga: ela confere as provas antigas |
| Chave NKey, certificado | Emitir o novo, incluir no servidor, trocar no cliente, retirar o antigo |
| `browser_key_app`, `browser_key_admin` | Trocar o arquivo e reiniciar o processo. Ninguém sai da conta: os navegadores só deixam de ser conhecidos até o próximo login |
| `mfa_key` | `flowbank core rotate-mfa-key`, no terminal, decifra e cifra de novo em uma transação |

### Devolver uma cobrança paga

Serve para o depósito em análise, em que o provedor recebeu e o FlowBank não creditou. A referência é o id do depósito.

1. Comparar o valor e a situação com os do depósito:

```bash
docker compose exec provider flowbank provider charge show <referência>
```

2. Encerrar o depósito na tela do administrador, com o motivo.
3. Devolver o dinheiro à conta fictícia que pagou:

```bash
docker compose exec provider flowbank provider charge return <referência>
```

- **Só com o depósito em análise ou encerrado.** O provedor é outra empresa e não sabe o que o FlowBank creditou: ele devolveria também a cobrança de um depósito creditado, e o dinheiro ficaria no FlowBank sem origem. A auditoria acusaria divergência.
- Só uma cobrança paga pode ser devolvida, e uma vez. Nos outros casos, o comando sai com 1 e não muda nada.
- A devolução e a nova situação entram na mesma transação. A data do pagamento continua, e nenhum webhook é enviado.

### Corrigir um saldo derivado

Serve quando os lançamentos estão certos e só o saldo guardado, na conta ou nas linhas do extrato, está errado. **Não muda o valor de nenhum lançamento.** Não existe comando no programa de propósito: precisa de uma pessoa que já achou a causa.

1. Parar os processos: `docker compose stop core-api core-admin core-worker`.
2. Guardar uma cópia: `docker compose exec postgres-core pg_dump -U core_owner flowbank > antes.sql`.
3. Abrir `docker compose exec postgres-core psql -U core_owner flowbank` e executar:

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

4. Iniciar com `docker compose start core-api core-admin core-worker` e rodar `docker compose exec core-worker flowbank core reconcile` e `docker compose exec audit flowbank audit compare`. Os dois têm de sair com 0; se um sair com 2, outra conferência estava rodando: repetir.

Se o passo 3 falhar com `wallet_not_negative`, a pessoa já gastou dinheiro que não existia. Nada foi alterado (executar `ROLLBACK`). A partir daí é decisão do dono.

### Restaurar uma cópia do banco do core

**Só em um banco vazio criado pelo `init.sh`**, antes do `core-migrate`. Parte da proteção não vem na cópia: os [limites de conexão](#conexões-com-o-banco-do-core) ficam nos papéis, e as [travas nomeadas](modelo-de-dados.md#travas-nomeadas), em funções do sistema, que `core_owner` não pode mudar. Em outro banco, os dados voltam certos e a proteção se perde.

1. Restaurar, com os processos do core parados:

```bash
docker compose exec -T postgres-core psql -v ON_ERROR_STOP=1 -q -U core_owner flowbank < antes.sql
```

2. **Não se guiar pelos avisos.** São 44, `no privileges were granted` ou `could be revoked`, iguais no banco certo e no errado. Qualquer `ERROR` interrompe; o motivo comum é o banco não estar vazio.
3. Conferir, com `docker compose exec postgres-core psql -U core_owner flowbank`:

```sql
SELECT rolname AS papel, rolconnlimit AS conexoes,
       (SELECT string_agg(p.oid::regprocedure::text, ', ') FROM pg_proc p
         WHERE p.pronamespace = 'pg_catalog'::regnamespace AND p.proname LIKE '%advisory%'
           AND has_function_privilege(r.oid, p.oid, 'EXECUTE')) AS travas
  FROM pg_roles r WHERE rolname IN ('core_api', 'core_admin', 'core_worker', 'core_auditor') ORDER BY 1;
```

| `papel` | `conexoes` | `travas` |
|---|---|---|
| `core_admin` | 22 | vazio |
| `core_api` | 42 | `pg_advisory_xact_lock(bigint)` |
| `core_auditor` | 8 | vazio |
| `core_worker` | 20 | `pg_try_advisory_lock(integer,integer)` |

4. Se algo diferir, não ligar os processos: o banco não veio do `init.sh`. Criar outro e restaurar de novo.
5. Ligar os processos e rodar `make verify`. O diário da auditoria guarda o que veio depois da cópia, então a diferença aparece como divergência, e é verdadeira.

### Refazer o risk

Serve quando o arquivo do `risk` se perdeu ou quando uma regra mudou e deve valer para o passado. A posição do leitor fica no NATS: sem recriá-lo, os eventos já confirmados não voltariam.

1. `docker compose stop risk`
2. `docker compose run --rm risk wipe`, que apaga o arquivo.
3. `docker compose run --rm nats-setup reset-reader risk`, que apaga e recria o leitor desde o primeiro evento. Só este container tem a chave para isso.
4. `docker compose start risk`

Alertas que já existem no core não mudam nem se repetem, porque têm o mesmo id.

## Apagar tudo

`docker compose down` preserva os dados. `docker compose down -v` apaga os volumes e **todo** o histórico, inclusive a auditoria. Não há backup nesta versão.
