# Avaliação dos padrões pedidos

Cada item da seção Arquitetura dos [requisitos](../requirements.md), com a decisão e o motivo.

| Item | Decisão | Motivo |
|---|---|---|
| Microsserviços × monólito modular | **Monólito modular** | Veja [alternativas](alternativas.md) e [ADR 001](adr/001-monolito-modular.md) |
| Clean Architecture e hexagonal | **Em parte** | Fica a ideia útil: regras de elegibilidade e validação são funções puras, sem HTTP nem banco. Recusadas as camadas e interfaces para trocar de banco: as garantias dependem do PostgreSQL, e fingir que ele é trocável as esconderia |
| Domain-Driven Design | **Em parte** | Fica a divisão em contextos com linguagem própria (`identity`, `ledger`, `payments`...). Recusados agregados, repositórios e fábricas: as regras são poucas e quase todas são restrições do banco |
| Comunicação síncrona e assíncrona | **As duas** | Síncrona para o dinheiro, porque o usuário precisa do resultado. Assíncrona para o aviso, que pode esperar |
| REST | **Adotado** | O consumidor é um navegador |
| gRPC | **Recusado** | Não há chamada entre serviços nossos. Dentro do processo, é uma função Go |
| Orientação a eventos | **Em parte** | Dois eventos, com um consumidor. Recusados event sourcing e CQRS: o ledger já é um histórico imutável, e as leituras cabem em `JOIN` |
| Partidas dobradas | **Adotado** | É o que permite provar que nenhum valor surgiu ou sumiu. [ADR 003](adr/003-ledger.md) |
| Transactional Outbox | **Adotado** | Sem ele, uma queda entre gravar e avisar perderia o aviso. [ADR 007](adr/007-outbox-sem-broker.md) |
| Broker de mensagens | **Adiado** | Há um só consumidor, no mesmo repositório. Entra quando houver um externo |
| Idempotência | **Adotado** | Obrigatória pelas regras financeiras. [ADR 005](adr/005-idempotencia.md) |
| Controle de concorrência | **Adotado** | Travas em ordem fixa. [ADR 004](adr/004-concorrencia.md) |
| Consistência transacional | **Adotado** | Tudo que envolve dinheiro |
| Consistência eventual | **Só nos avisos** | Atraso normal de até 1 s no worker e 15 s na tela |
| Saga | **Recusado** | Saga coordena transações em bancos diferentes, e há um banco só. O estorno é uma compensação de negócio, pedida por uma pessoa, não o desfazer de uma saga. [ADR 006](adr/006-transacao-sincrona.md) |
| Retries e backoff | **Adotado** | Em três lugares: cliente com a mesma chave, transação após deadlock e entrega de evento |
| Dead Letter Queue | **Adotado, sem fila à parte** | Situação `dead` na tabela de eventos, com alerta e comando para reprocessar |
| Circuit breaker | **Recusado** | Não estava na lista, mas costuma vir junto. Não há serviço externo a proteger |
| Reconciliação | **Adotado** | Confere o que os gatilhos garantem, por um caminho independente deles |
| Auditoria e rastreabilidade | **Em parte** | O ledger imutável é a auditoria financeira. Login, saída e cadastro vão para o log do container, que se perde com ele. Veja [o que é rastreável](suposicoes-riscos-perguntas.md#o-que-é-rastreável). Recusada uma tabela de auditoria genérica |
| Autenticação e autorização | **Adotado, simples** | Sessão em cookie e filtro por dono em toda consulta. Recusados JWT, provedor externo e papéis de acesso. [ADR 009](adr/009-sessao-em-cookie.md) |
| OpenTelemetry, Prometheus e Grafana | **Adotado, em um container opcional** | [ADR 011](adr/011-observabilidade.md) |
| Cache (Redis) | **Recusado** | As leituras medidas levam milissegundos. Saldo em cache seria mais uma fonte de erro |
