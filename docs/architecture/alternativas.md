# Alternativas arquiteturais

## Recomendação

**Opção B: monólito modular com dois processos, `api` e `worker`, sobre um PostgreSQL.** Uma transferência mexe em duas carteiras, no histórico e no evento. Com um banco só, isso é uma transação: ou tudo acontece, ou nada. Separar em serviços trocaria essa garantia por um protocolo que teríamos de construir e testar, sem que o projeto ganhe algo que precise. O segundo processo existe por um motivo concreto: o aviso ao usuário pode falhar ou atrasar sem tocar no dinheiro.

## As quatro opções

| | A. Monólito, um processo | **B. Monólito modular + worker** | C. Microsserviços | D. B + notificações separadas |
|---|---|---|---|---|
| Processos nossos | 1 | 2, da mesma imagem | 5 | 3 |
| Bancos | 1 | 1 | 4 | 2 |
| Mensageria | Nenhuma | Tabela no PostgreSQL | NATS JetStream | NATS JetStream |
| Contratos a manter | 1 OpenAPI | 1 OpenAPI, 2 eventos | 1 OpenAPI, 4 protobuf, cerca de 5 eventos | 1 OpenAPI, 2 eventos |
| Transferência | Uma transação | Uma transação | Uma transação, se carteiras e ledger ficarem juntos | Uma transação |
| Aviso falha | Falha a transferência, ou o aviso se perde | Tenta de novo, sem afetar o dinheiro | Igual a B | Igual a B |
| Extrato e dashboard | `JOIN` | `JOIN` | Cópia dos dados, com atraso | `JOIN` |
| Custo de desenvolvimento | Menor | Pouco acima de A: outbox e worker | Muito maior: gateway, autenticação entre serviços, cópias, testes entre serviços | Acima de B: broker, segundo banco e deploy |
| Custo de operação local | 2 containers | 3, mais o de migração, que sai | 10 ou mais | 6 |
| Trabalho em paralelo | Bom, por pacote | Bom, por pacote | Bom, por serviço, depois de fechar mais contratos | Bom |

Os containers de observabilidade não entram na conta, pois seriam iguais em todas.

### A. Monólito em um processo

- **A favor:** o mínimo possível. O aviso poderia ser gravado junto com a transferência.
- **Contra:** um defeito no aviso impediria a transferência. Não haveria onde exercitar tentativas, fila de mortos e mensagem duplicada, que o pedido manda o QA testar.

### B. Monólito modular com worker

- **A favor:** a garantia financeira é do banco, não de um protocolo nosso. Uma chamada entre módulos é uma função, que não cai nem expira. Uma falha do worker não derruba a api.
- **Contra:** nada impede fisicamente um módulo de ler a tabela de outro; a disciplina vem de revisão. `api` e `worker` são publicados juntos. O banco é ponto único de falha.

### C. Microsserviços

![Alternativa em microsserviços](diagrams/11-alternativa-microsservicos.svg)

*Azul: processo nosso. Amarelo: banco. Cinza: mensageria. Linha cheia: chamada que espera resposta. Tracejada: evento.*

- **A favor:** cada parte escala, falha e é publicada sozinha. É a melhor opção para praticar sistemas distribuídos.
- **Contra:** cada chamada passa a poder falhar pela metade. O extrato depende de uma cópia que atrasa. São 10 ou mais containers para um usuário.
- **Mesmo aqui, carteiras, transferências e ledger ficariam no mesmo serviço.** Separá-los exigiria uma saga para algo que o banco resolve em uma transação, e criaria momentos em que o dinheiro saiu de um lado e não chegou ao outro.

### D. Monólito com notificações separadas

- **A favor:** pratica broker e serviço independente na única parte em que uma falha não envolve dinheiro.
- **Contra:** mais um banco, um broker e um deploy para um módulo pequeno.

## O que me faria mudar de ideia

| Se isto for verdade | Eu mudaria para |
|---|---|
| Praticar microsserviços é um objetivo em si, e não um meio | D. O ledger continua inteiro |
| Outro sistema, fora deste repositório, precisar dos eventos | B com broker no lugar do laço do worker. O outbox permanece e passa a publicar |
| Equipes diferentes precisarem publicar em ritmos diferentes | Extrair o módulo dessa equipe |
| Uma parte precisar de muito mais recursos que as outras | Extrair essa parte. Antes disso, subir mais réplicas de `api` ou `worker` |

B não fecha portas. As fronteiras já existem como pacotes, os eventos já têm contrato, e `notifications` só conhece o evento que recebe.
