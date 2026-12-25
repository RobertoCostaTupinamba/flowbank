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

O `core-worker` faz, em laço, com uma trava que deixa **um só publicador** por vez, mesmo havendo dois processos:

1. Numera, em uma transação curta, os eventos sem `seq`, em ordem de `id`, continuando do maior. Como só um numera e a numeração só vale com o COMMIT, não há lacunas.
2. Publica os não publicados, em ordem de `seq`, com `Nats-Msg-Id` igual ao `id`, esperando a confirmação de cada um.
3. Marca `published_at`.

Se cair entre 1 e 2, publica ao voltar, com o número já dado. Se cair entre 2 e 3, publica de novo; o broker descarta cópias por 2 minutos, e depois disso o consumidor as reconhece. Um evento com erro para a fila, em vez de ser pulado, porque pular criaria uma lacuna na auditoria.

### Broker

NATS JetStream, com dois fluxos gravados em disco, sem prazo de retenção e com exclusão de mensagens desligada.

| Fluxo | Assuntos | Leitor | Entregas ao mesmo tempo |
|---|---|---|---|
| `CORE` | `core.>` | `audit` | 1 |
| `CORE` | `core.>` | `risk` | 64 |
| `CORE` | `core.>` | `notifications`, no `core-worker` | 64 |
| `FEEDBACK` | `risk.>`, `audit.>` | `core`, no `core-worker` | 64 |

Cada serviço se identifica com a própria chave NKey e tem lista fechada de assuntos: `risk` só publica `risk.alert.raised.v1`, `audit` só `audit.checkpoint.signed.v1`, `core-worker` só `core.>`. Nenhum consegue ler pelo leitor de outro, criar ou apagar fluxos e leitores. Isso é de `nats-setup`, que roda com uma chave que nenhum serviço tem: uma vez na instalação e, se preciso, para o operador [refazer o `risk`](operacao.md#refazer-o-risk).

### Falha ao consumir

| Entrega que falhou | 1 | 2 | 3 | 4 | 5 | 6 | 7 | 8 |
|---|---|---|---|---|---|---|---|---|
| Próxima em | 2 s | 4 s | 8 s | 16 s | 32 s | 64 s | 128 s | morta |

O broker conta a entrega **ao entregar**, antes de o consumidor fazer qualquer coisa. Por isso um evento que derruba o processo também chega ao fim: após oito quedas, na nona entrega, o consumidor o grava em mensagens mortas sem processá-lo, e o alerta dispara. Entre uma queda e outra os outros passam. A ressalva é o leitor de avisos, que roda no `core-worker`: cada queda dele interrompe também a publicação e os depósitos, até o container reiniciar. Um erro comum, que não derruba o processo, não tem esse efeito.

Cada leitor guarda as suas mensagens mortas: avisos, na tabela `dead_messages` do core; `risk`, na do arquivo dele. Depois de corrigir a causa, `flowbank <serviço> replay <id>` ou `--all-dead` reprocessa a partir da cópia guardada.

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

- **Repetição:** 5 s, 10 s, 20 s, dobrando até 10 minutos, por 24 horas. O `webhook-id` não muda. Depois disso resta a consulta feita pelo core.
- **Destino.** `destino` é um identificador fixo do FlowBank no provedor, combinado na instalação. Ele não vai na mensagem, mas entra na assinatura: um aviso assinado para outro destino não serve aqui.
- **Por que Ed25519, e não um segredo comum (HMAC).** Com HMAC, quem confere também consegue assinar. Com chave pública, invadir o core não permite forjar um pagamento, e a mensagem guardada serve de prova.
- **Troca de chave.** O cabeçalho aceita várias assinaturas e o core aceita duas chaves públicas, então a troca não perde avisos.
- **Guardar antes de responder.** O corpo entra em `webhook_inbox` com os bytes exatos. O processamento confere a assinatura outra vez, sem o prazo, e conta a tentativa antes de começar, pelo mesmo motivo dos eventos: até 8, depois `dead`.

## Chamadas internas por HTTP

Só há uma API interna, a do [provedor](contracts/provider.openapi.yaml), com TLS mútuo. O provedor identifica o chamador pelo certificado: `core-worker` cria e consulta, `audit` só consulta.

| Chamada | Prazo | Se falhar |
|---|---|---|
| Criar cobrança | 5 s | Pedido fica `requested`; tenta em 2 s, dobrando até 5 minutos. A referência torna a repetição segura |
| Consultar cobrança | 5 s | Próxima consulta no intervalo normal, até uma situação final |
| Listar pagas | 10 s | Conferência fica "não executada" e conta como atraso |

O endereço do provedor é fixo, na configuração, e redirecionamentos não são seguidos.

Não há circuit breaker: as chamadas saem de um laço em segundo plano, sem usuário esperando, e o espaçamento já protege o provedor.
