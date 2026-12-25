# Contratos da API

Os contratos que geram código são três arquivos OpenAPI 3.0.3. Este texto define o que eles não conseguem expressar. Mudou um, muda o outro no mesmo commit.

| Contrato | Quem serve | Quem usa |
|---|---|---|
| [app.openapi.yaml](contracts/app.openapi.yaml) | `core-api`, porta 18080 | Aplicação do cliente |
| [admin.openapi.yaml](contracts/admin.openapi.yaml) | `core-admin`, porta 18081 | Aplicação do administrador |
| [provider.openapi.yaml](contracts/provider.openapi.yaml) | `provider`, só na rede interna | `core-worker` e `audit` |

Eventos e webhooks estão em [contratos dos eventos](contratos-eventos.md).

## Rotas do cliente

Prefixo `/v1`. Exceto cadastro e login, todas exigem sessão completa.

| Rota | O que faz | Sucesso |
|---|---|---|
| `POST /users` | Cadastra e abre sessão | 201 |
| `POST /sessions` · `POST /sessions/current/second-factor` | Senha; depois, código | 200 |
| `POST /sessions/current/step-up` 🔐 | Confirma a identidade de novo, por 5 minutos | 200 |
| `DELETE /sessions/current` · `DELETE /sessions/others` | Sai · encerra as outras | 204 |
| `GET /me` | Quem sou, limite e uso de hoje | 200 |
| `PUT /me/password` 🔐 · `PUT /me/daily-limit` | Troca a senha · baixa o limite | 204 · 200 |
| `POST /me/second-factor` · `.../confirm` · `DELETE` 🔐 | Gera o segredo, para ligar ou trocar · passa a valer · desliga | 200 · 200 · 204 |
| `GET /wallets` · `POST /wallets` · `GET /wallets/{id}` | Carteiras e saldo | 200 · 201 · 200 |
| `GET /recipients/{id}` | Nome do dono da carteira de destino | 200 |
| `POST /deposits` 🔑 | Pede um depósito | **202** |
| `GET /deposits` · `GET /deposits/{id}` | Situação e endereço de pagamento | 200 |
| `POST /transfers` 🔑 | Transferência | 201 |
| `POST /transactions/{id}/reversal-requests` 🔑 | Pede estorno | 201 |
| `GET /reversal-requests` | Pedidos feitos e recebidos | 200 |
| `GET /transactions` · `GET /transactions/{id}` | Histórico e situação | 200 |
| `GET /wallets/{id}/statement` | Extrato com saldo por linha | 200 |
| `GET /dashboard` | Saldo total e 30 dias | 200 |
| `GET /notifications` · `POST /notifications/{id}/read` | Avisos | 200 · 204 |

🔑 exige o cabeçalho `Idempotency-Key`. 🔐 pede um código do aplicativo; código de recuperação não serve. A troca de senha só o pede a quem tem segundo fator. Trocar o segundo fator pede a senha e um código, do aplicativo ou de recuperação, que é gasto ao começar. Fora do prefixo: `GET /healthz` (processo de pé) e `GET /readyz` (banco responde), ambos sem corpo.

## Rotas do administrador

Toda escrita exige código dos últimos 5 minutos; sem ele, 403 `step_up_required`.

| Rota | O que faz |
|---|---|
| `POST /sessions`, `/second-factor`, `/step-up`, `DELETE`, `GET /me`, `PUT /me/password` | Como no cliente |
| `GET /customers?q=` · `GET /customers/{id}` · `.../transactions` | Busca **exata** por e-mail ou id. Cada consulta é auditada, com quem consultou e quem foi consultado |
| `GET /deposits?status=` | Depósitos, em especial os `under_review` |
| `GET /actions` · `POST /actions` | Lista e cria atos: bloquear, desbloquear, limites, sessões, segundo fator, encerrar depósito |
| `POST /actions/{id}/confirm` · `.../deny` | A segunda pessoa confirma ou recusa. Quem pediu só pode desistir. [Regras](seguranca.md#pedidos-que-esperam-outra-pessoa) |
| `GET /reversal-requests` · `POST .../approve` · `.../deny` | Estornos |
| `GET /alerts` · `POST /alerts/{id}/resolve` | Operações suspeitas |
| `GET /system-status` | Atrasos, última prova da auditoria, última reconciliação |

Não existe rota para mover dinheiro, criar administrador, trocar senha de cliente ou ler a auditoria.

## Erros

Formato `application/problem+json`. O cliente decide pelo `code`; `title` é a mensagem em português, pronta para exibir.

```json
{ "title": "Saldo insuficiente.", "status": 422, "code": "insufficient_funds",
  "transaction_id": "019b5170-0a00-7000-8000-000000000002", "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736" }
```

| HTTP | `code` | Quando |
|---|---|---|
| 400 | `invalid_request` | Só três casos: corpo que não é um objeto JSON legível, o que inclui o que passa de 64 KiB; UUID malformado em qualquer lugar; `Idempotency-Key` ausente ou malformada |
| 401 | `unauthenticated` | Sem sessão, vencida, ainda sem o segundo fator, ou encerrada, mesmo que [enquanto o pedido era atendido](seguranca.md#login-que-cruza-com-uma-troca-de-credencial) |
| 401 | `invalid_credentials` | E-mail ou senha errados, sem dizer qual. Também quando a senha é trocada, as sessões são encerradas ou o administrador é removido [durante o login](seguranca.md#login-que-cruza-com-uma-troca-de-credencial) |
| 401 | `invalid_code` | Código errado, vencido, já usado, ou de recuperação onde só serve o do aplicativo, sem dizer qual. A mensagem manda esperar o próximo código. Também ao confirmar um segundo fator que ninguém pediu ou cujo prazo de 10 minutos venceu |
| 403 | `cross_origin` | Requisição de escrita vinda de outro site |
| 403 | `step_up_required` | Falta código dos últimos 5 minutos |
| 403 | `second_factor_required` | A transferência passa de R$ 1.000,00 no dia e a pessoa não ligou o segundo fator |
| 403 | `second_factor_too_new` | O mesmo, com segundo fator ligado ou trocado há menos de 24 horas. `GET /me` diz quando o teto acaba |
| 403 | `second_person_required` | Administrador confirmando o próprio pedido ou concluindo alerta sobre si mesmo |
| 404 | `not_found` | Não existe **ou é de outra pessoa**. Também rota ou método desconhecido, mas só para quem tem sessão: sem ela, 401. Em depósito e transferência, `fields` diz qual carteira: `wallet_id`, `source_wallet_id`, `destination_wallet_id`, ou as duas |
| 409 | `email_taken` | E-mail já cadastrado |
| 409 | `reversal_exists` | Já há pedido de estorno para a transferência |
| 409 | `already_decided` | Pedido, ato ou alerta já concluído, cancelado ou vencido, mesmo que ainda apareça como pendente |
| 409 | `action_exists` | Já há pedido em aberto do mesmo tipo para o mesmo alvo |
| 422 | `validation_failed` | Todo o resto: campo ausente ou fora da regra, tipo errado (`10.5`, `10.0`, `"10"`), número grande demais, data inexistente (`2026-02-30`), `limit=abc`, `type` desconhecido. `fields` diz quais |
| 422 | `insufficient_funds`, `daily_limit_exceeded`, `wallet_frozen` | Transferência recusada; `transaction_id` é a transação rejeitada. Na aprovação de estorno, sem saldo, não há `transaction_id` |
| 422 | `daily_deposit_limit_exceeded` | Mais de R$ 10.000,00 pedidos no dia |
| 422 | `not_reversible` | Não é transferência concluída, passou de 90 dias, quem pede é o recebedor, ou as duas carteiras são da mesma pessoa |
| 422 | `idempotency_key_reused` | Mesma chave com outro pedido |
| 429 | `rate_limited` | Limite de [tentativas](seguranca.md#limite-de-tentativas); traz `Retry-After` |
| 503 | `temporarily_unavailable` | Banco fora ou [limite de tempo](regras-financeiras.md#limites-de-tempo) esgotado. **Resultado desconhecido**; repetir com a mesma chave |
| 500 | `internal_error` | Defeito; sem detalhes internos. **Resultado desconhecido**; repetir com a mesma chave |

**Ordem das verificações** nas rotas com 🔑: `cross_origin`, 401, 400, 422 `validation_failed`, repetição ou `idempotency_key_reused`, 404, `not_reversible`, `reversal_exists`, `wallet_frozen`, `insufficient_funds`, limite diário, `second_factor_required`, `second_factor_too_new`, `step_up_required`. A primeira que falhar responde. O código fica por último de propósito: não se pede código para o que já seria recusado.

**Códigos do banco.** `FB001`, limite: em depósito, 422 `daily_deposit_limit_exceeded`; em transferência, [refazer](regras-financeiras.md#limite-ou-dia-que-muda-no-meio). `FB002`: 422 `not_reversible`. `FB003`: 409 `already_decided`. `FB004`, alvo que não serve: 422 `validation_failed`, com o campo.

**Um campo ou vários.** `fields` traz de uma vez todos os campos fora da regra. A exceção é o erro de tipo: o decodificador do Go para no primeiro, então ele vem sozinho.

**404 em transferências.** A resposta é a mesma para "não existe" e "é de outro", inclusive na origem. No destino, 404 significa que o id não é de nenhuma carteira.

**Implementação do 400 e do 422.** O código gerado entrega os dois casos ao mesmo tratador de erro. `json.UnmarshalTypeError` com `Field` preenchido vira 422. Parâmetro em formato errado (`InvalidParamFormatError`) ou obrigatório e ausente (`RequiredParamError`) também, **salvo os que são UUID**, como os ids e a `Idempotency-Key`. O resto é 400. Campo ausente e `null` chegam como valor zero e são recusados pela validação.

## Validação

Textos passam por `trim` antes de validar e gravar. Tamanho conta caracteres Unicode, não bytes. Caracteres de controle são recusados em todos.

| Campo | Regra |
|---|---|
| `email` | 3 a 254, um `@` com texto dos dois lados, sem espaço; gravado em minúsculas |
| `display_name` | 1 a 80 |
| `password` | 12 a 128; sem `trim`; fora da lista de [senhas comuns](seguranca.md#senha) |
| `name` da carteira | 1 a 50; pode repetir |
| `amount_cents` | Inteiro de 1 a 100.000.000; em depósito, até 1.000.000 |
| `reason`, `resolution` | 1 a 500 |
| `code` | 6 dígitos ou código de recuperação; espaços e hífens são ignorados |
| `destination_wallet_id` | Diferente da origem |
| `description` | Até 140; vazia vira `null` |
| `limit` | 1 a 100; padrão 20 |
| `from`, `to` | Datas reais, `from` ≤ `to`; cada uma é opcional |

Campos desconhecidos no JSON são ignorados. De quem é cada carteira não é validação: carteira alheia na origem ou no depósito dá 404.

## Quem vê o quê

| Informação | Dono da carteira | Outra parte da transação | Demais clientes | Administrador |
|---|---|---|---|---|
| Carteira, saldo e bloqueio | Sim | 404 | 404 | Sim, auditado |
| Extrato, dashboard e avisos | Sim | 404 | 404 | Não |
| Transação concluída | Sim | Sim | 404 | Sim, auditado |
| Transação rejeitada | Só quem pediu | 404 | 404 | Sim, auditado |
| Nome de exibição | Sim | Sim | Só quem tiver o id de uma carteira da pessoa | Sim |
| E-mail | Só o próprio | Não | Não | Sim, auditado |
| Id da carteira | Sim | Não aparece nas respostas | Não | Sim |
| Descrição da transferência | Sim | Sim | 404 | Não |
| Motivo do pedido de estorno | Quem pediu | Sim | 404 | Sim |
| Motivo de bloqueio e alertas | Não | Não | Não | Sim |
| Senha, segredo e códigos | Não, exceto o segredo e os códigos de recuperação uma vez, ao ligar | Não | Não | Não |

Toda consulta filtra pelo usuário da sessão no próprio SQL, por exemplo `WHERE id = $1 AND user_id = $2`. Buscar primeiro e conferir depois não é aceito em revisão. A resposta para "é de outro" é idêntica à de "não existe". Um teste percorre todas as rotas com `{id}` usando recursos de outro usuário e espera 404.

O id da carteira é o código que se passa a quem vai transferir. Conhecê-lo permite enviar dinheiro e ver o nome do dono, nada mais. A conta do provedor não é carteira: seu id dá 404 em todas as rotas.

## Detalhes por recurso

**Transação.** `source` e `destination` são descritos do ponto de vista de quem consulta. `reversal_requestable` é `true` quando o usuário da sessão pode pedir o estorno agora.

**Histórico.** Filtros se combinam com E. Ordem por `id` decrescente. Pedidos de depósito e de estorno têm listas próprias, porque ainda não são movimento de dinheiro. `wallet_id` de outra pessoa dá 404. Não há filtro por período.

**Consulta pela chave.** `?idempotency_key=<uuid>`, em `/transactions`, `/deposits` e `/reversal-requests`, diz o que aconteceu com um pedido que ficou sem resposta. Devolve zero ou um item: em `/transactions`, só transferências, porque depósito e estorno usam como chave o id do pedido. Só enxerga pedidos do próprio usuário: a chave de outra pessoa dá lista vazia. O uso está na [regra para o frontend](regras-financeiras.md#regra-para-o-frontend).

**Cadastro e carteira não têm chave de idempotência.** Se a resposta do cadastro se perder, repetir dá 409 `email_taken`, e a mensagem orienta: "Este e-mail já tem conta. Se você acabou de se cadastrar, entre com ela." Repetir a criação de carteira pode gerar duas, sem efeito sobre dinheiro.

**Extrato.** Só lançamentos, logo não mostra transações rejeitadas. Ordem por lançamento, do mais novo para o mais antigo. Não informa saldo inicial e final do período.

**Paginação.** `next_cursor` nulo indica a última página. Itens novos não deslocam páginas já lidas. Cursor inválido dá 422.

**Dashboard.** Hoje e os 29 dias anteriores, em America/Sao_Paulo. Os dias são os de `business_day`. Entradas são depósitos, transferências recebidas e estornos que devolveram dinheiro à pessoa; saídas são transferências enviadas e estornos que tiraram. Movimento entre carteiras do próprio usuário não entra em nenhum dos dois.

**Notificações.** Avisam o que a pessoa não acabou de fazer: transferência recebida, depósito creditado ou não, pedido e decisão de estorno (aos dois lados), bloqueio, limite e troca de credencial. `transaction_id` e `amount_cents` são nulos quando não há transação.

**Depósito.** Depois do 202, a tela consulta o pedido a cada 2 segundos até aparecer `payment_url`, e a cada 5 enquanto estiver aberta e em uso, como em **Atualização**.

**Atualização.** A tela consulta a cada 15 segundos e ao voltar o foco para a janela. Com a aba oculta, ou depois de 5 minutos sem teclado, ponteiro, toque ou rolagem, toda consulta automática para, inclusive a do depósito, para não [renovar a sessão sem a pessoa](seguranca.md#sessão-parada). Ao interagir, a tela se atualiza na hora e volta aos 15 segundos. Aviso novo recarrega também saldo, extrato, histórico e dashboard, para que "Você recebeu R$ 15,00" nunca apareça ao lado do saldo antigo.

**Troca de usuário entre abas.** O cookie vale para todas as abas. Ao entrar ou sair, o frontend grava o id do usuário em `localStorage`; as outras abas recebem o evento `storage`, limpam o cache e recarregam. Ao voltar o foco, cada aba confere `GET /me`, para o caso de o evento ter se perdido. Quando a sessão acaba sem a pessoa tocar em "Sair", o frontend grava também `flowbank.expired` = `1`, para a tela "Entrar" explicar o motivo, inclusive na outra aba; a próxima entrada o apaga, e ele não diz de quem era a sessão.

## Contrato no código

- Backend: um pacote por contrato. `oapi-codegen` gera tipos e a interface `StrictServerInterface`. Um método ausente não compila.
- **Dois cookies na mesma resposta.** O código gerado escreve um só `Set-Cookie`. As respostas deixam `SetCookie` vazio, e um `StrictMiddleware` escreve o de sessão e o de [navegador conhecido](seguranca.md#navegador-conhecido) com `http.SetCookie`.
- Frontend: `openapi-typescript` gera os tipos e `openapi-fetch` os aplica nas chamadas.
- Os arquivos gerados são versionados. `make generate` seguido de `git diff --exit-code` prova que estão em dia.
