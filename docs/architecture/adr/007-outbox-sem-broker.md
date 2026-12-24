# ADR 007: Outbox no PostgreSQL, sem broker

**Situação:** proposta, aguarda o dono

**Contexto.** O aviso não pode atrasar nem impedir a transferência, e também não pode se perder.

**Decisão.** O evento é gravado na transação do dinheiro. O worker o lê com `FOR UPDATE SKIP LOCKED` e aplica o efeito na mesma transação em que o marca como entregue. Oito tentativas com espera crescente; depois, situação `dead`.

**Alternativas.** NATS, RabbitMQ ou Kafka: o outbox continuaria necessário, e haveria mais um serviço para um só consumidor. River: fila pronta sobre PostgreSQL, a primeira opção se surgirem mais tipos de trabalho. `LISTEN/NOTIFY`: economiza até 1 s, mas não dispensa a consulta periódica.

**Consequências.** Nenhum serviço a mais. Há consultas a cada segundo mesmo sem eventos. Um segundo consumidor exigirá controlar a entrega por consumidor.
