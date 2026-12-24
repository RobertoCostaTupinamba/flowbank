# Alternativas arquiteturais

A primeira proposta recusava microsserviços porque praticar sistemas distribuídos não era um objetivo. Agora é, e a segurança virou requisito principal. A comparação foi refeita do zero, com dois motivos aceitos para cada peça: **requisito** do dono ou **prática** de sistemas distribuídos que ele pediu. Peça sem um dos dois não entra.

## Recomendação

**Opção C: um núcleo financeiro indivisível, `core`, cercado por três serviços: `provider`, `audit` e `risk`.**

O dinheiro continua se movendo em uma única transação de banco. Os outros três ficam fora do núcleo porque cada um precisa de algo que um módulo não consegue dar:

- o **provedor** é outra empresa na história do projeto; dentro do núcleo, não haveria origem externa para controlar;
- a **auditoria** só é independente se quem é auditado não puder alterá-la;
- a **detecção de risco** ganha ao ser refeita do zero a partir dos eventos e não pode atrasar uma transferência.

Assim, tudo que um sistema distribuído tem de difícil (mensagem repetida, perdida ou fora de ordem, serviço fora do ar, confiança entre partes) aparece nas bordas, onde um erro não cria nem destrói dinheiro.

## As quatro opções

| | A. Monólito modular | B. Núcleo + provedor + auditoria | **C. B + risco** | D. Microsserviços por domínio |
|---|---|---|---|---|
| Serviços nossos | 1, mais o provedor, que é externo em qualquer opção | 3 | 4 | 9: gateway, identidade, ledger, depósitos, estornos, avisos, risco, auditoria, provedor |
| Containers sempre ligados | 4 | 8 | 9 | cerca de 20 |
| Memória estimada, sem observabilidade | 0,3 GB | 0,45 GB | 0,5 GB | cerca de 1 GB |
| Transferência | Uma transação | Uma transação | Uma transação | Uma transação só se saldo, limite, bloqueio e ledger ficarem juntos |
| Auditoria independente | **Não.** O dono do banco altera o fato e a prova | Sim | Sim | Sim |
| Risco fora do ar | Pode atrasar tarefas do mesmo processo | Igual a A | Nenhum efeito no dinheiro | Nenhum efeito no dinheiro |
| Invasão da entrada pública alcança | Tudo | Só o papel dela no banco | Só o papel dela no banco | Só o serviço dela, mas há mais entradas e credenciais |
| Prática de sistemas distribuídos | Webhook | + broker, provas entre serviços | + modelo de leitura próprio, reprocessamento, eventos fora de ordem | + autenticação distribuída, saga, cópias de dados |
| Custo de desenvolvimento | Menor | Médio | Um serviço pequeno acima de B | Muito maior |

### A. Monólito modular

- **A favor:** o menor custo e a menor superfície de ataque interna.
- **Contra:** não atende à auditoria independente. Quem invadir o único processo, ou for dono do único banco, controla o fato e o registro dele. Pratica pouco do que o dono pediu.

### B. Núcleo com provedor e auditoria

- **A favor:** atende a todos os requisitos. A detecção seria um módulo nas tarefas do `core`.
- **Contra:** o único leitor de eventos fora do núcleo seria a auditoria, que só grava. Falta o caso mais comum da prática: um serviço que monta a própria visão dos dados e convive com atraso e repetição.

### C. Núcleo com provedor, auditoria e risco

- **A favor:** acrescenta um serviço pequeno e descartável, que pode ser apagado e refeito relendo os eventos.
- **Contra:** o `risk` **não é exigido por requisito**: entra por prática. Mais um processo e um contrato para manter.

### D. Microsserviços por domínio

![Alternativa em microsserviços](diagrams/11-alternativa-microsservicos.svg)

*Azul: processo nosso, com o banco dele. Cinza: apoio e o provedor. Linha cheia: chamada que espera resposta. Tracejada: evento.*

- **A favor:** pratica mais: autenticação distribuída, saga de estorno, cópias de dados.
- **Contra:** o limite diário, o bloqueio e o saldo precisam ser lidos e alterados no mesmo instante. Em serviços separados, uma transferência passaria entre a consulta e a gravação, a menos que construíssemos um protocolo de reserva. A dificuldade nova ficaria justamente onde um erro vira dinheiro errado, e haveria mais credenciais e caminhos para um avaliador atacar.

## Os serviços da recomendação

| Pergunta | `provider` | `audit` | `risk` |
|---|---|---|---|
| Por que existe | **Requisito:** provedor fictício com webhooks | **Requisito:** auditoria independente | **Prática**, a serviço do requisito de detecção |
| Por que não um módulo | Um módulo assinaria e conferiria o próprio aviso: não haveria duas partes nem confiança a provar | Um módulo usaria o banco, a credencial e o processo de quem é auditado | Poderia ser. Fora, tem dados próprios, não disputa recursos com o dinheiro e pode ser refeito sem tocar no núcleo |
| Dados que possui | Contas pagadoras fictícias, cobranças e webhooks a entregar | Diário encadeado de tudo que o núcleo publicou, provas assinadas e divergências | Movimentos e sinais recentes, copiados dos eventos |
| Se ele cair | Depósitos novos esperam; o resto funciona | Tudo funciona; eventos esperam no broker e um alerta avisa do atraso | Tudo funciona; alertas atrasam |
| Se o resto cair | Continua recebendo pagamentos e repete o webhook por 24 h | Mantém o diário e as provas | Mantém o que já sabe |
| Quanto custa | 1 container, cerca de 30 MB; um contrato HTTP e um de webhook | 2 containers, cerca de 90 MB; um banco a mais | 1 container, cerca de 30 MB |
| O que se pratica | Chamada idempotente a terceiros, webhook assinado, conferência do que nunca chegou | Diário à prova de adulteração, prova cruzada entre serviços, detecção de omissão | Leitura própria, eventos repetidos e atrasados, reprocessamento |

O broker, NATS JetStream, passa a se justificar: há três leitores independentes dos mesmos eventos. Na primeira proposta havia um.

## O que ficou de fora, e por quê

| Candidato | Motivo |
|---|---|
| Dividir o ledger | Saldo, limite, bloqueio e lançamento precisam da mesma transação |
| Serviço de identidade | O ganho seria isolar senhas e segredos. O `core` já faz isso por papel de banco e por cifra. O custo seria uma dependência de rede em cada requisição ou sessões que demoram a ser canceladas. É o primeiro candidato se o dono quiser praticar mais |
| Serviço de notificações | Grava uma linha para a tela. Não tem dado, risco nem ritmo próprio |
| Serviço de estornos | A aprovação move dinheiro. Fora do ledger, exigiria uma saga para algo que o banco resolve em uma transação |
| Gateway de API | Há dois endereços públicos, cada um com um processo. Um gateway só repassaria |

## O que me faria mudar de ideia

| Se isto for verdade | Eu mudaria para |
|---|---|
| O dono preferir menos peças para manter | B: as regras do `risk` viram um módulo do `core-worker`, sem mudar eventos |
| O dono quiser praticar autenticação distribuída | C com identidade separada |
| Uma parte precisar de muito mais recursos que as outras | Mais réplicas dela; nenhum serviço guarda estado só na memória |
