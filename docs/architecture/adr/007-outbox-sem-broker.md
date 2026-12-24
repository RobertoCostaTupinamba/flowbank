# ADR 007: Outbox no PostgreSQL, sem broker

**Situação:** substituída pelo [ADR 013](013-nats-jetstream.md), porque havia um só leitor de eventos e agora há três, em serviços diferentes. O outbox continua; o que muda é o caminho depois dele. O texto abaixo é o original.

**Contexto.** O aviso não pode atrasar nem impedir a transferência, e também não pode se perder.

**Decisão.** O evento é gravado na transação do dinheiro. O worker o reserva com `FOR UPDATE SKIP LOCKED` e conta a tentativa em uma transação curta; em outra, aplica o efeito e marca como entregue. Oito tentativas com espera crescente; depois, situação `dead`.

**Alternativas.** NATS, RabbitMQ ou Kafka: o outbox continuaria necessário, e haveria mais um serviço para um só consumidor. River: fila pronta sobre PostgreSQL, a primeira opção se surgirem mais tipos de trabalho. `LISTEN/NOTIFY`: economiza até 1 s, mas não dispensa a consulta periódica.

Contar a tentativa só ao falhar, em uma transação única com `SAVEPOINT`: mais simples, mas um evento que derruba o processo nunca seria contado e bloquearia os demais.

**Consequências.** Nenhum serviço a mais. Uma queda do banco entre reservar e entregar gasta uma tentativa sem culpa do evento. Há consultas a cada segundo mesmo sem eventos. Um segundo consumidor exigirá controlar a entrega por consumidor.
