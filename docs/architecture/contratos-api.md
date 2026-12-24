# Contratos da API

O contrato que gera código é [contracts/openapi.yaml](contracts/openapi.yaml) (OpenAPI 3.0.3). Este texto define o que o arquivo não consegue expressar. Mudou um, muda o outro no mesmo commit.

## Rotas

Prefixo `/v1`. Exceto cadastro e login, todas exigem sessão.

| Rota | O que faz | Sucesso |
|---|---|---|
| `POST /users` | Cadastra e abre sessão | 201 |
| `POST /sessions` | Entra | 200 |
| `DELETE /sessions/current` | Sai | 204 |
| `GET /me` | Quem sou | 200 |
| `GET /wallets` · `POST /wallets` | Lista e cria carteiras | 200 · 201 |
| `GET /wallets/{id}` | Saldo disponível | 200 |
| `GET /recipients/{id}` | Nome do dono da carteira de destino | 200 |
| `POST /deposits` 🔑 | Depósito simulado | 201 |
| `POST /transfers` 🔑 | Transferência | 201 |
| `POST /transactions/{id}/reversal` 🔑 | Estorno | 201 |
| `GET /transactions` · `GET /transactions/{id}` | Histórico e situação | 200 |
| `GET /wallets/{id}/statement` | Extrato com saldo por linha | 200 |
| `GET /dashboard` | Saldo total e 30 dias | 200 |
| `GET /notifications` · `POST /notifications/{id}/read` | Avisos | 200 · 204 |

🔑 exige o cabeçalho `Idempotency-Key`. Fora do prefixo: `GET /healthz` (processo de pé) e `GET /readyz` (banco responde), ambos sem corpo.

## Erros

Formato `application/problem+json`. O cliente decide pelo `code`; `title` é a mensagem em português, pronta para exibir.

```json
{ "title": "Saldo insuficiente.", "status": 422, "code": "insufficient_funds",
  "transaction_id": "019b5170-0a00-7000-8000-000000000002", "trace_id": "4bf92f3577b34da6a3ce929d0e0e4736" }
```

| HTTP | `code` | Quando |
|---|---|---|
| 400 | `invalid_request` | JSON inválido, tipo errado (`10.5` ou `"10"` em centavos), UUID inválido, `Idempotency-Key` ausente ou inválida |
| 401 | `unauthenticated` | Sem sessão, vencida ou encerrada |
| 401 | `invalid_credentials` | E-mail ou senha errados, sem dizer qual |
| 403 | `cross_origin` | Requisição de escrita vinda de outro site |
| 404 | `not_found` | Não existe **ou é de outra pessoa** |
| 409 | `email_taken` | E-mail já cadastrado |
| 409 | `already_reversed` | Já existe estorno concluído |
| 422 | `validation_failed` | Campo fora da regra; `fields` traz todos de uma vez |
| 422 | `insufficient_funds` | Sem saldo; `transaction_id` é a transação rejeitada |
| 422 | `not_reversible` | Não é elegível ou quem pede não é o recebedor |
| 422 | `idempotency_key_reused` | Mesma chave com outro pedido |
| 429 | `rate_limited` | Muitas tentativas de login ou cadastro; traz `Retry-After` |
| 503 | `temporarily_unavailable` | Banco fora ou espera por trava esgotada; repetir com a mesma chave |
| 500 | `internal_error` | Defeito; sem detalhes internos. Também repetir com a mesma chave |

**Ordem das verificações** nas rotas com 🔑: 403, 401, 400, 422 `validation_failed`, repetição ou `idempotency_key_reused`, 404, `not_reversible`, `already_reversed`, `insufficient_funds`. A primeira que falhar responde.

## Validação

Textos passam por `trim` antes de validar e gravar. Tamanho conta caracteres Unicode, não bytes. Caracteres de controle são recusados em todos.

| Campo | Regra |
|---|---|
| `email` | 3 a 254, um `@` com texto dos dois lados, sem espaço; gravado em minúsculas |
| `display_name` | 1 a 80 |
| `password` | 12 a 128; sem `trim` |
| `name` da carteira | 1 a 50; pode repetir |
| `amount_cents` | Inteiro de 1 a 100.000.000 |
| `destination_wallet_id` | Diferente da origem; a origem tem de ser do usuário |
| `wallet_id` do depósito | Tem de ser carteira do próprio usuário; de outro, 404 |
| `description` | Até 140; vazia vira `null` |
| `limit` | 1 a 100; padrão 20 |
| `from`, `to` | Datas reais, `from` ≤ `to`; cada uma é opcional |

Campos desconhecidos no JSON são ignorados.

## Quem vê o quê

| Informação | Dono da carteira | Outra parte da transação | Demais usuários |
|---|---|---|---|
| Carteira, saldo e extrato | Sim | 404 | 404 |
| Transação concluída | Sim | Sim | 404 |
| Transação rejeitada | Só quem pediu | 404 | 404 |
| Nome de exibição | Sim | Sim | Só quem tiver o id de uma carteira da pessoa |
| E-mail | Só o próprio | Não | Não |
| Id da carteira | Sim | Não aparece nas respostas | Não |
| Descrição da transferência | Sim | Sim | 404 |

Toda consulta filtra pelo usuário da sessão no próprio SQL, por exemplo `WHERE id = $1 AND user_id = $2`. Buscar primeiro e conferir depois não é aceito em revisão. A resposta para "é de outro" é idêntica à de "não existe". Um teste percorre todas as rotas com `{id}` usando recursos de outro usuário e espera 404.

O id da carteira é o código que se passa a quem vai transferir. Conhecê-lo permite enviar dinheiro e ver o nome do dono, nada mais. A conta do sistema não é carteira: seu id dá 404 em todas as rotas.

## Detalhes por recurso

**Transação.** `source` e `destination` são descritos do ponto de vista de quem consulta. `reversible` é `true` quando o usuário da sessão pode pedir o estorno agora; não considera saldo.

**Histórico.** Filtros se combinam com E. Ordem por `id` decrescente. `wallet_id` de outra pessoa dá 404.

**Extrato.** Só lançamentos, logo não mostra transações rejeitadas. Ordem por lançamento, do mais novo para o mais antigo.

**Paginação.** `next_cursor` nulo indica a última página. Itens novos não deslocam páginas já lidas. Cursor inválido dá 422.

**Dashboard.** Hoje e os 29 dias anteriores, em America/Sao_Paulo. Entradas são depósitos, transferências recebidas e estornos recebidos; saídas são o inverso. Movimento entre carteiras do próprio usuário não entra em nenhum dos dois.

**Notificações.** `transfer_received` avisa quem recebeu; `transfer_refunded` avisa quem havia enviado e teve o valor devolvido. Quem fez a operação não é avisado, porque já viu o resultado. A tela consulta a cada 15 segundos.

## Contrato no código

- Backend: `oapi-codegen` gera tipos e a interface `StrictServerInterface`. Um método ausente não compila.
- Frontend: `openapi-typescript` gera os tipos e `openapi-fetch` os aplica nas chamadas.
- Os arquivos gerados são versionados. `make generate` seguido de `git diff --exit-code` prova que estão em dia.
