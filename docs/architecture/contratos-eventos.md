# Eventos, webhooks e comunicação interna

## Eventos

Um evento é um fato já gravado. No core, ele nasce **por gatilho**, na mesma transação do fato: não existe transação sem evento nem evento de transação desfeita, e o código em Go não pode esquecê-lo. O formato de cada tipo está em [events.schema.json](contracts/events.schema.json).

| Evento | Quando | `audit` | `risk` | Avisos |
|---|---|---|---|---|
| `core.transaction.recorded.v1` | Transação concluída ou rejeitada | ✓ | ✓ | Quem recebeu |
| `core.deposit.changed.v1` | Depósito pedido ou com nova situação | ✓ | | Recusado, vencido ou em análise |
| `core.reversal_request.changed.v1` | Estorno pedido ou decidido | ✓ | | Os dois lados |
| `core.reversal_approval.recorded.v1` | Uma aprovação | ✓ | ✓ | |
| `core.admin_action.changed.v1` | Ato pedido, aplicado, recusado, cancelado ou vencido | ✓ | ✓ | Dono da carteira ou do limite |
| `core.alert.resolved.v1` | Alerta concluído | ✓ | | |
| `core.security.recorded.v1` | Acesso, credencial, carteira criada, limite baixado pela própria pessoa, consulta de administrador | ✓ | ✓ | Troca de senha ou segundo fator; limite baixado |
| `risk.alert.raised.v1` | Regra disparada | | | Vira linha em `risk_alerts` |
| `audit.checkpoint.signed.v1` | Prova assinada | | | Vira linha em `audit_checkpoints` |

Em `core.security.recorded.v1`, `actor_user_id` é quem fez e `subject_user_id`, a conta atingida. Numa consulta, o administrador é o primeiro e o cliente é o segundo; `admin_browsing` conta pelo primeiro. Cada ação tem o seu formato de `details`, definido no esquema.

### Garantias

- **Entrega ao menos uma vez.** Todo consumidor tolera repetição e reconhece o evento pelo `id`.
- **Efeito único.** O consumidor grava o efeito e a marca do evento na mesma transação do seu banco, e só então confirma ao broker. Se cair no meio, recebe de novo e reconhece.
- **Ordem só para a auditoria.** Ela recebe um evento por vez, em ordem de `seq`. Os demais recebem vários e toleram desordem.
- **Versão no nome.** Campo novo opcional mantém a versão. Mudar ou remover campo cria `.v2`, publicado em paralelo até o último leitor mudar.

### Publicação

O `core-worker` faz, em laço, com uma [trava](modelo-de-dados.md#travas-nomeadas) que deixa **um só publicador** por vez, mesmo havendo dois processos. Ela é da conexão com o banco: qualquer erro, também do broker, fecha a conexão, e outra réplica assume.

1. Numera, em uma transação curta, os eventos sem `seq`, em ordem de `id`, continuando do maior. Como só um numera e a numeração só vale com o COMMIT, não há lacunas.
2. Publica os não publicados, em ordem de `seq`, com `Nats-Msg-Id` igual ao `id`, esperando a confirmação de cada um.
3. Marca `published_at`.

Se cair entre 1 e 2, publica ao voltar, com o número já dado. Se cair entre 2 e 3, publica de novo; o broker descarta cópias por 2 minutos, e depois disso o consumidor as reconhece. Um evento com erro para a fila, em vez de ser pulado, porque pular criaria uma lacuna na auditoria.

**Por que todo evento gravado consegue sair.** O banco recusa, na hora de gravar, o que o Go ou o broker recusariam depois:

| Limite | Valor | Onde |
|---|---|---|
| Conteúdo do evento, em texto | 16 KiB | `outbox_events`, no banco |
| `trace_id` | 32 algarismos hexadecimais, ou nulo | `outbox_events`, no banco |
| Transações em um alerta | 100, as mais recentes | Esquema dos eventos e `risk_alerts` |
| Mensagem no broker | 1 MiB | `max_payload`, em `nats.conf` |

No pior caso, em que cada caractere vira seis no JSON, 16 KiB saem com 96 KiB. O limite conta o **texto**, e não o que ocupa no banco: um número de 8 letras, como `1e131000`, vira 131 mil algarismos. Um limite maior, como 64 KiB, caberia no broker, mas não bastaria: 20 KB de listas aninhadas já passam dos 10.000 níveis que o Go aceita. Se mesmo assim a fila parar, veja [operação](operacao.md#fila-de-eventos-parada).

### Broker

NATS JetStream, com dois fluxos gravados em disco, sem prazo de retenção e com exclusão de mensagens desligada. Com `sync_interval: always`, o broker só confirma o que já está no disco: sem isso, uma queda de energia perderia um evento que o core já marcou como publicado.

| Fluxo | Assuntos | Leitor | Entregas ao mesmo tempo |
|---|---|---|---|
| `CORE` | `core.>` | `audit` | 1 |
| `CORE` | `core.>` | `risk` | 64 |
| `CORE` | `core.>` | `notifications`, no `core-worker` | 64 |
| `FEEDBACK` | `risk.>`, `audit.>` | `core`, no `core-worker` | 64 |

Cada serviço tem **uma conta própria no NATS**, com a sua chave NKey e lista fechada de assuntos. Os fluxos ficam em uma conta sem usuário, `BUS`, e cada serviço só alcança o que importa dela. Uma conta comum com permissões não bastaria: o servidor não confere o assunto de *resposta*, e o `risk` gravaria em `core.>` pedindo que a confirmação fosse para lá. O `risk` só publica `risk.alert.raised.v1`, `audit` só `audit.checkpoint.signed.v1`, `core-worker` só `core.>`. Nenhum consegue ler pelo leitor de outro, criar ou apagar fluxos e leitores. Isso é de `nats-setup`, que roda com uma chave que nenhum serviço tem: uma vez na instalação e, se preciso, para o operador [refazer o `risk`](operacao.md#refazer-o-risk).

### Falha ao consumir

| Entrega que falhou | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|---|---|---|---|---|---|---|---|---|
| Próxima em | 2 s | 4 s | 8 s | 16 s | 32 s | 64 s | 128 s | morta |

As esperas ficam gravadas no leitor, por `nats-setup`: é ele que lê `RETRY_BASE`.

O broker conta a entrega **ao entregar**, antes de o consumidor fazer qualquer coisa. Por isso um evento que derruba o processo também chega ao fim: após oito quedas, na nona entrega, o consumidor o grava em mensagens mortas sem processá-lo, e o alerta dispara. Entre uma queda e outra os outros passam. A ressalva é o leitor de avisos, que roda no `core-worker`: cada queda dele interrompe também a publicação e os depósitos, até o container reiniciar. Um erro comum, que não derruba o processo, não tem esse efeito.

Cada leitor guarda as suas mensagens mortas: avisos, na tabela `dead_messages` do core; `risk`, na do arquivo dele. Depois de corrigir a causa, `flowbank <serviço> replay <id>` ou `--all-dead` reprocessa a partir da cópia guardada. Se ela morrer de novo, volta a contar como morta, com a causa nova em `last_error`; a anterior fica no log.

O `audit` é a exceção: guarda o texto recebido como está, mesmo que seja ilegível, e nunca descarta.

## Webhooks do provedor

Seguem a especificação [Standard Webhooks](https://www.standardwebhooks.com/), com assinatura assimétrica `v2a`.

```http
POST /webhooks/provider HTTP/1.1
Host: core-worker:8443
webhook-id: msg_01HZX4T9
webhook-timestamp: 1798135200
webhook-signature: v2a,<base64 de Ed25519(SHA-256("destino.id.timestamp.corpo"))>
content-type: application/json

{"type":"charge.paid","timestamp":"2026-12-24T18:00:00Z",
 "data":{"charge_id":"ch_01","reference":"019b5170-0a00-7000-8000-000000000001","amount_cents":1500}}
```

| Resposta | Quando | O provedor |
|---|---|---|
| 204 | Gravado, ou já conhecido | Encerra |
| 400 | Mais de 5 minutos de diferença no horário, cabeçalho ausente, corpo ilegível ou acima de 16 KiB | Tenta de novo, com novo horário e nova assinatura |
| 401 | Nenhuma assinatura válida | Tenta de novo |
| 5xx ou 10 s sem resposta | Defeito ou core fora | Tenta de novo |

- **Repetição:** 2 s, 4 s, 8 s, dobrando até 10 minutos, por 24 horas. A primeira espera é [`RETRY_BASE`](operacao.md#configuração). O `webhook-id` não muda. Depois disso resta a consulta feita pelo core.
- **Destino.** `destino` é um identificador fixo do FlowBank no provedor, igual nos dois lados: `flowbank-local`. Ele não vai na mensagem, mas entra na assinatura: um aviso assinado para outro destino não serve aqui. Não pode ter ponto, que separa os campos assinados: todo aviso seria recusado. Nem ser vazio: a proteção acabaria. Nos dois casos, `provider` e `core-worker` se recusam a iniciar.
- **Por que Ed25519, e não um segredo comum (HMAC).** Com HMAC, quem confere também consegue assinar. Com chave pública, invadir o core não permite forjar um pagamento, e a mensagem guardada serve de prova.
- **Troca de chave.** O cabeçalho aceita várias assinaturas e o core aceita duas chaves públicas, então a troca não perde avisos.
- **Guardar antes de responder.** O corpo entra em `webhook_inbox` com os bytes exatos. O processamento confere a assinatura outra vez, sem o prazo, e conta a tentativa antes de começar, pelo mesmo motivo dos eventos: até 8, depois `dead`.

## Endereço de pagamento

`payment_url` é `<PROVIDER_PAGE_URL>/pay/<token>`. O token é calculado, para que [repetir o pedido devolva o mesmo endereço](adr/022-endereco-de-pagamento.md):

| Parte | Valor |
|---|---|
| Conta | HKDF-SHA256, sem sal, com 32 bytes de saída |
| Segredo | Os 32 bytes da semente Ed25519 da chave privada de webhook, e não o texto do arquivo. Durante uma troca, com duas chaves, vale a primeira |
| Texto fixo (`info`) | `flowbank-payment-page-v1\n<referência>`, com `\n` como quebra de linha e a referência como UUID em minúsculas |
| No endereço | base64url sem `=`: 43 caracteres |
| No arquivo do provedor | SHA-256 desses 43 caracteres. A página calcula o hash do que recebeu e procura por ele |

Exemplo para conferir a conta, com a semente de bytes `01` a `20`, em hexadecimal, e a referência `019b5170-0a00-7000-8000-000000000001`: `7XZMTQSPVeWM3DCbZfsFcJRpl5JYIreqFPdXiYi2YTk`.

- **Na repetição,** o provedor grava o hash outra vez, junto com a leitura da cobrança. Só muda alguma coisa se a chave foi trocada. Com outro valor, responde 409 e não grava.
- **O core só aceita** endereço que comece por `<PROVIDER_PAGE_URL>/pay/`, com a barra. Sem ela, `http://provider.localhost:18090@outro.example/` passaria, e o navegador abriria `outro.example`.

## Chamadas internas por HTTP

Só há uma API interna, a do [provedor](contracts/provider.openapi.yaml), com TLS mútuo. O provedor identifica o chamador pelo nome no certificado: `core-worker-client` cria e consulta, `audit-client` só consulta.

| Chamada | Prazo | Se falhar |
|---|---|---|
| Criar cobrança | 5 s | Pedido fica `requested`; tenta em 2 s, dobrando até 5 minutos. A referência torna a repetição segura |
| Consultar cobrança | 5 s | Próxima consulta no intervalo normal, até uma situação final |
| Listar pagas | 10 s | Conferência fica "não executada" e conta como atraso |

O endereço do provedor é fixo, na configuração, e redirecionamentos não são seguidos.

Não há circuit breaker: as chamadas saem de um laço em segundo plano, sem usuário esperando, e o espaçamento já protege o provedor.
