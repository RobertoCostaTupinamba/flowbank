# ADR 013: NATS JetStream depois do outbox

**Situação:** aprovada pelo dono em 24/12/2026. Substitui o [ADR 007](007-outbox-sem-broker.md)

**Motivo:** prática, a serviço da auditoria e do risco

**Contexto.** `audit`, `risk` e os avisos leem os mesmos eventos, cada um no seu ritmo. Nenhum pode ter acesso de escrita ao core.

**Decisão.** O evento nasce por gatilho, na transação do fato. Um só publicador por vez lhe dá um número sem lacunas e o envia ao NATS JetStream. Cada leitor tem a sua posição, chave e lista de assuntos. Oito entregas com espera crescente; depois, mensagem morta.

**Alternativas.** Cada leitor consultando o outbox: dispensa o broker, mas exige credencial no banco do core para todos. RabbitMQ: bom para filas, porém reler o passado, de que auditoria e risco precisam, só com streams. Kafka: feito para isso e para volumes muito maiores, com mais memória e configuração. Numerar no próprio gatilho: criaria uma fila única para todas as transferências.

**Consequências.** O broker pode parar sem afetar o dinheiro. Todo leitor precisa tolerar repetição. Um evento que não se consegue publicar para a fila, porque pular criaria uma lacuna que a auditoria trataria como fraude. O NATS que o dono já roda não é usado.
