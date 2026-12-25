# Avaliação dos padrões pedidos

Cada item da seção Arquitetura dos [requisitos](../requirements.md), reavaliado com o [adendo de segurança](../requirements-adendo-seguranca.md).

| Item | Decisão | Motivo |
|---|---|---|
| Microsserviços × monólito modular | **Meio-termo:** núcleo indivisível e três serviços | Reavaliado com o adendo. Veja [alternativas](alternativas.md) e [ADR 012](adr/012-nucleo-e-servicos.md) |
| Clean Architecture e hexagonal | **Em parte** | Fica a ideia útil: regras de elegibilidade e validação são funções puras, sem HTTP nem banco. Recusadas as camadas e interfaces para trocar de banco: as garantias dependem do PostgreSQL, e fingir que ele é trocável as esconderia |
| Domain-Driven Design | **Em parte** | Fica a divisão em contextos com linguagem própria: serviços por fora, módulos por dentro. Recusados agregados, repositórios e fábricas: as regras são poucas e quase todas são restrições do banco |
| Comunicação síncrona e assíncrona | **As duas** | Síncrona para o dinheiro, dentro de um serviço. Assíncrona entre serviços, para que nenhum pare o outro |
| REST | **Adotado** | O consumidor é um navegador |
| gRPC | **Recusado** | Há uma só chamada interna entre serviços nossos e o provedor, que faz o papel de um terceiro; terceiros usam HTTP. Usá-lo só para praticar criaria um contrato sem necessidade |
| Orientação a eventos | **Adotado entre serviços** | Três leitores independentes. Recusados event sourcing e CQRS dentro do core: o ledger já é um histórico imutável, e as leituras cabem em `JOIN` |
| Partidas dobradas | **Adotado** | É o que permite provar que nenhum valor surgiu ou sumiu. [ADR 003](adr/003-ledger.md) |
| Transactional Outbox | **Adotado** | O evento nasce por gatilho, na transação do fato. [ADR 013](adr/013-nats-jetstream.md) |
| Broker de mensagens | **Adotado:** NATS JetStream | Antes havia um leitor; agora há três, em serviços diferentes. [ADR 013](adr/013-nats-jetstream.md) |
| Idempotência | **Adotado** | Obrigatória pelas regras financeiras. [ADR 005](adr/005-idempotencia.md) |
| Controle de concorrência | **Adotado** | Travas em ordem fixa. [ADR 004](adr/004-concorrencia.md) |
| Consistência transacional | **Adotado** | Tudo que envolve dinheiro |
| Consistência eventual | **Nas bordas** | Depósito, aviso, auditoria e risco. Nunca em saldo, limite ou bloqueio |
| Saga | **Recusado** | O depósito tem passos em dois serviços, mas só o último move dinheiro no core, então não há o que desfazer: há repetir e conferir. O estorno é uma transação só |
| Retries e backoff | **Adotado** | Cliente com a mesma chave, transação após deadlock ou limite que mudou no meio, chamada ao provedor, webhook e consumo de evento |
| Dead Letter Queue | **Adotado** | Avisos guardam as suas no banco do core, e o `risk`, no arquivo dele, com métrica própria e comando para reprocessar. O `audit` não tem: guarda tudo como chegou |
| Circuit breaker | **Recusado** | A única chamada externa sai de um laço em segundo plano que já espaça as tentativas |
| Reconciliação | **Adotado, em três níveis** | Interna, core × diário e core × provedor |
| Auditoria e rastreabilidade | **Adotado, em serviço próprio** | Diário encadeado e provas assinadas. [ADR 015](adr/015-auditoria-independente.md) |
| Autenticação e autorização | **Adotado** | Sessão em cookie, segundo fator, dois papéis de pessoa e quatro de processo, com o banco conferindo. Recusados JWT e provedor externo. [ADR 009](adr/009-sessao-em-cookie.md), [ADR 018](adr/018-segundo-fator-e-administradores.md) |
| OpenTelemetry, Prometheus e Grafana | **Adotado, em um container opcional** | [ADR 011](adr/011-observabilidade.md) |
| Cache (Redis) | **Recusado** | As leituras medidas levam milissegundos. Saldo em cache seria mais uma fonte de erro |
| Service mesh, Kubernetes, Vault | **Recusados** | Não estavam na lista, mas costumam vir junto. Resolvem problemas de muitas máquinas e equipes |
