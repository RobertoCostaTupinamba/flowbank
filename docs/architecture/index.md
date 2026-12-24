# Arquitetura do FlowBank

**Situação: proposta, aguardando a aprovação do dono.** Nada foi implementado.

O FlowBank simula transferências de dinheiro entre pessoas. A proposta é **um sistema único, dividido em módulos, com dois processos e um PostgreSQL**. O dinheiro se move em uma só transação do banco, então uma operação acontece por inteiro ou não acontece. O aviso a quem recebeu é feito depois, por um processo separado que pode falhar sem afetar nenhum saldo.

## Para decidir

1. Leia a comparação em [alternativas](alternativas.md): por que não microsserviços, e o que mudaria essa escolha.
2. Responda às [três perguntas que mudam a arquitetura](suposicoes-riscos-perguntas.md#perguntas-que-mudam-a-arquitetura).
3. Veja os diagramas abaixo. Os números 2, 5 e 7 mostram o essencial.

## Documentos

| Documento | Responde |
|---|---|
| [Alternativas](alternativas.md) | Quais opções havia e por que esta |
| [Avaliação dos padrões](avaliacao-dos-padroes.md) | O que foi adotado, adiado ou recusado da lista pedida |
| [Regras financeiras](regras-financeiras.md) | O que garante cada regra, idempotência, estorno, quedas e reconciliação |
| [Modelo de dados](modelo-de-dados.md) | Tabelas, permissões e o [DDL](data/schema.sql) |
| [Contratos da API](contratos-api.md) | Rotas, erros, validação, quem vê o quê e o [OpenAPI](contracts/openapi.yaml) |
| [Contratos dos eventos](contratos-eventos.md) | Eventos, entrega e tentativas |
| [Segurança](seguranca.md) | Sessão, ameaças e limites aceitos |
| [Operação](operacao.md) | Containers, configuração, métricas e alertas |
| [Tecnologias](tecnologias.md) | Versões, alternativas descartadas e fontes |
| [Etapas](etapas.md) | Divisão do trabalho em paralelo |
| [Suposições, riscos e perguntas](suposicoes-riscos-perguntas.md) | O que ainda depende do dono |
| [Decisões (ADRs)](adr/README.md) | As 11 decisões, uma por página |
| [Evidências](evidencias.md) | O que foi testado e o que não foi |

## Diagramas

Clique em um diagrama para abri-lo em tamanho cheio. Nos diagramas 1 a 4 e 9, as cores têm o mesmo significado: azul-escuro é pessoa ou navegador, azul é parte do FlowBank que executa, azul-claro é módulo interno, amarelo é dado guardado e cinza é apoio. Neles, linha cheia é chamada que espera resposta e tracejada é comunicação que não segura o usuário. Os demais trazem a própria explicação.

### 1. Contexto

![Contexto](diagrams/01-contexto.svg)

**O que observar.** O FlowBank não depende de nenhum sistema externo: não há banco real, e-mail ou serviço pago. Existem dois papéis humanos. O usuário entra pelo navegador; o operador não tem tela própria, usa painéis e o terminal.

### 2. Containers

![Containers](diagrams/02-containers.svg)

"Container", aqui, é cada parte que roda ou guarda dados, no vocabulário C4. "OTLP" é o protocolo que envia métricas e traces.

**O que observar.** `api` e `worker` não conversam entre si: os dois só falam com o PostgreSQL. Por isso o `worker` pode parar sem impedir transferências. A observabilidade fica fora do FlowBank, que funciona sem ela.

### 3. Componentes internos

![Componentes internos](diagrams/03-componentes.svg)

**O que observar.** Só `ledger` mexe em saldo, e só `payments` pede isso a ele. Cada módulo escreve só nas próprias tabelas; a linha única até o PostgreSQL vale por todos. `reporting` apenas lê. `reconciliation` não depende de nenhum outro módulo, de propósito: ela confere o trabalho dos demais por um caminho próprio.

### 4. Comunicação entre os processos

![Comunicação entre os processos](diagrams/04-comunicacao.svg)

**O que observar.** Dentro de um processo, os módulos se chamam por função, sem rede que possa falhar no meio. A única passagem entre processos é um evento guardado no banco. Isso substitui a "comunicação entre serviços" pedida, porque a proposta não tem microsserviços. A versão com eles está em [alternativas](alternativas.md#c-microsserviços).

### 5. Sequência de uma transferência

![Sequência de uma transferência](diagrams/05-sequencia-transferencia.svg)

Leia de cima para baixo. As colunas são todas da mesma cor. O quadro azul é uma transação do banco; "alt" separa caminhos alternativos; COMMIT é o momento em que tudo passa a valer.

**O que observar.** Tudo dentro do quadro azul vale junto ou não vale. Ana recebe a resposta no passo 14, antes de o aviso de Bia existir. Transferência sem saldo também fica registrada.

### 6. Falhas, novas tentativas e estorno

![Falhas, novas tentativas e estorno](diagrams/06-sequencia-falhas.svg)

São três cenários independentes. A cor de fundo só os separa: azul é o A, amarelo é o B e verde é o C. "alt" separa caminhos alternativos e "loop" é repetição.

**O que observar.** Em A, repetir é seguro porque a chave K identifica o pedido. Em B, o aviso falha ou derruba o worker oito vezes, e nenhum saldo muda. A tentativa é contada antes da entrega, para que nem uma queda a apague. Em C, o estorno nunca deixa saldo negativo e não altera a transferência original.

### 7. Estados de uma transação

![Estados de uma transação](diagrams/07-estados.svg)

Azul: gravado no banco. Amarelo: deduzido a partir de outra transação. Cinza: não fica gravado.

**O que observar.** Não existe estado "pendente" guardado, então nenhuma transação fica presa no meio depois de uma queda. "Estornada" vale só para transferências, e a linha original continua como concluída.

### 8. Entidade-relacionamento do banco

![Entidade-relacionamento](diagrams/08-entidade-relacionamento.svg)

**Este diagrama é para quem desenvolve. Se você é o dono, pode pulá-lo:** a tabela abaixo dá o essencial.

| Tabela | Em português |
|---|---|
| `users` | As pessoas cadastradas |
| `sessions` | Quem está com a sessão aberta |
| `accounts` | As carteiras, com o saldo |
| `transactions` | Cada depósito, transferência e estorno |
| `ledger_entries` | O que saiu e o que entrou em cada carteira |
| `outbox_events` | Avisos que ainda precisam ser entregues |
| `notifications` | Avisos que a pessoa vê |
| `reconciliation_runs` | Cada conferência automática dos saldos |
| `reconciliation_findings` | As diferenças que a conferência encontrou |

As cores não têm significado. PK é a chave que identifica a linha, FK aponta para outra tabela e UK não se repete. Nas ligações, o traço duplo significa "exatamente um", o círculo significa "pode não haver" e o pé de galinha significa "vários". Colunas secundárias foram omitidas; o [DDL](data/schema.sql) tem todas.

**O que observar.** `ledger_entries` é o coração: cada transação concluída tem dois lançamentos, e os saldos vêm deles. As tabelas de reconciliação não se ligam às demais, para continuarem úteis mesmo quando algo estiver errado.

### 9. Infraestrutura

![Infraestrutura](diagrams/09-infraestrutura.svg)

"Papel" é o usuário com que se entra no banco.

**O que observar.** Tudo roda na sua máquina, e as portas só aceitam conexões dela mesma. A do banco nem é publicada. O processo que cria tabelas usa um papel diferente do que atende usuários; este não consegue alterar saldos nem histórico. Só o volume `pgdata` guarda dados que importam.

### 10. Fluxo de eventos

![Fluxo de eventos](diagrams/10-fluxo-eventos.svg)

Azul é o que o FlowBank executa, amarelo é o evento guardado, cinza são etapas da entrega e vermelho é o evento que parou e precisa de uma pessoa.

**O que observar.** O evento nasce junto com o dinheiro, por isso não se perde. Entregar o mesmo evento duas vezes não cria dois avisos. O que falha oito vezes, ou derruba o worker oito vezes, sai da fila, avisa o operador e pode ser reprocessado.
