# Arquitetura do FlowBank

**Situação: aprovada pelo dono em 24/12/2026, com todos os padrões.** A [etapa 0](etapas.md) está pronta, e a etapa 1, conta e dinheiro, está em construção.

O FlowBank simula transferências de dinheiro entre pessoas, com administradores, provedor de pagamentos, auditoria e detecção de suspeitas. Serve também para praticar sistemas distribuídos e para ser atacado, depois de pronto, por um avaliador independente.

A arquitetura é **um núcleo financeiro que não se divide, o `core`, cercado por três serviços pequenos**: `provider`, de onde o dinheiro entra; `audit`, que vigia o núcleo de fora; e `risk`, que aponta operações suspeitas. O dinheiro se move em uma só transação de um só banco. Se os outros três pararem, transferências continuam.

## O que mudou

| Assunto | Primeira proposta | Agora | Por quê |
|---|---|---|---|
| Estrutura | Um sistema, dois processos, um banco | `core` em três processos, mais `provider`, `audit` e `risk` | Praticar sistemas distribuídos virou objetivo; auditoria independente exige outro serviço |
| Eventos | Lidos direto do banco | NATS JetStream | Um leitor virou três |
| Depósito | Botão que criava saldo | Cobrança paga no provedor fictício e confirmada por webhook assinado | Origem controlada |
| Estorno | Quem recebeu devolvia | Quem enviou pede; um ou dois administradores aprovam | Pedido e aprovação |
| Pessoas | Só clientes | Clientes e administradores, em aplicações separadas, com segundo fator | Pedido no adendo |
| Limites e bloqueio | Não havia | Limite diário por pessoa e bloqueio de carteira, garantidos no banco | Pedido no adendo |
| Adulteração pelo dono do banco | Limite aceito | Detectada pela auditoria, depois que o evento sai do `core` | Diário fora do alcance do `core` |
| Segurança | Lista curta de riscos | Modelo de ameaças com teste para cada controle | Requisito de primeira classe |
| Containers | 2, mais a observabilidade | 10, mais a observabilidade; cerca de 0,5 GB esperados | O custo do que está acima |

**O que não mudou:** centavos inteiros, partidas dobradas, travas em ordem fixa, chave de idempotência na própria transação, histórico que não se altera e resultado imediato da transferência.

## O que foi aprovado

O serviço `risk` entra, um administrador pode estornar sem ouvir quem recebeu, e o segundo fator é opcional para clientes. São os padrões das [três perguntas](suposicoes-riscos-perguntas.md#perguntas-respondidas-pelo-dono). As quatro opções comparadas estão em [alternativas](alternativas.md), e os diagramas 2, 5, 12, 13 e 15 mostram o essencial.

### Valores aprovados

| Assunto | Valor ou escolha |
|---|---|
| Limite diário | R$ 5.000,00 por pessoa, somando as carteiras dela. **Conta só o que sai para outras pessoas:** depósito, estorno e transferência entre carteiras próprias não contam |
| Código do segundo fator | Pedido quando o total do dia passa de R$ 1.000,00. Sem segundo fator, ou nas 24 horas depois de ligar ou trocar, esse é o teto |
| Depósito | Até R$ 10.000,00 **pedidos** por pessoa por dia. Pedido não pago gasta o teto e só libera no dia seguinte |
| Estorno | Um administrador até R$ 1.000,00, dois acima. 90 dias para pedir, 7 para decidir |
| Desbloquear, subir limite, apagar segundo fator | Um administrador pede e outro confirma em 24 horas. São precisos dois administradores |
| Dinheiro no provedor | Três contas fictícias, com R$ 100.000,00, R$ 100.000,00 e R$ 50,00 |
| Avisos de problema | **Os alertas automáticos dependem do Grafana, que é opcional.** Sem ele, ninguém é avisado de uma adulteração até rodar `make verify` |
| Conta tomada | Não há recuperação de senha: quem perde a senha perde a conta |
| Meta de carga | 50 pessoas ao mesmo tempo por 5 minutos, cerca de 50 requisições por segundo, 95% em até 0,5 s, nenhum centavo errado. Mede esta máquina, não produção |
| Backup | Não há. `docker compose down -v` apaga tudo |

Os motivos e as demais escolhas estão em [suposições](suposicoes-riscos-perguntas.md#suposições).

## Documentos

| Documento | Responde |
|---|---|
| [Alternativas](alternativas.md) | Quais opções havia e por que esta |
| [Serviços](servicos.md) | O que cada um faz, quem fala com quem e o que acontece se for invadido |
| [Avaliação dos padrões](avaliacao-dos-padroes.md) | O que foi adotado ou recusado da lista pedida |
| [Regras financeiras](regras-financeiras.md) | Regras, limites, bloqueio, depósito, estorno, quedas e reconciliação |
| [Segurança](seguranca.md) | Contas, administradores, segundo fator e sessão |
| [Modelo de ameaças](modelo-de-ameacas.md) | Quem ataca, o que segura e o que ficou de fora |
| [Auditoria e risco](auditoria-e-risco.md) | Como a adulteração aparece e o que é suspeito |
| [Modelo de dados](modelo-de-dados.md) | Tabelas e permissões. Esquemas: [core](data/core.sql), [audit](data/audit.sql), [provider](data/provider.sql), [risk](data/risk.sql) |
| [Contratos da API](contratos-api.md) | Rotas e erros. OpenAPI: [cliente](contracts/app.openapi.yaml), [administrador](contracts/admin.openapi.yaml), [provedor](contracts/provider.openapi.yaml) |
| [Eventos e webhooks](contratos-eventos.md) | Eventos, broker, webhooks e chamadas internas. [Formato dos eventos](contracts/events.schema.json) |
| [Operação](operacao.md) | Containers, memória, portas, métricas e o que fazer quando algo falha |
| [Tecnologias](tecnologias.md) | Versões, alternativas descartadas e fontes |
| [Etapas](etapas.md) | Ordem, trabalho em paralelo, versão de referência e o que o avaliador recebe |
| [Suposições, riscos e perguntas](suposicoes-riscos-perguntas.md) | O que o dono respondeu e o que pode mudar sem alterar a estrutura |
| [Decisões (ADRs)](adr/README.md) | As 22 decisões, com as substituídas marcadas |
| [Evidências](evidencias.md) | O que foi testado e o que não foi |

## Diagramas

Clique em um diagrama para abri-lo em tamanho cheio. Nos diagramas 1 a 4 e 9 a 11, azul-escuro é pessoa ou navegador, azul é parte do FlowBank que executa, azul-claro é divisão interna, amarelo é dado guardado e cinza é apoio ou o provedor, que faz papel de terceiro. Os demais trazem a própria explicação.

Nos de sequência (5, 6, 13, 15 e 16), leia de cima para baixo: cada coluna é um participante, "alt" separa caminhos alternativos e "COMMIT" é o momento em que tudo passa a valer.

### 1. Contexto

![Contexto](diagrams/01-contexto.svg)

**O que observar.** São três papéis humanos. Cliente e administrador usam aplicações diferentes. O operador é quem tem acesso ao terminal desta máquina, e só ele cria administradores. O provedor é construído por nós, mas tratado como outra empresa.

### 2. Serviços e bancos

![Serviços e bancos](diagrams/02-containers.svg)

Linha cheia é chamada que espera resposta; tracejada não segura ninguém.

**O que observar.** Só o `core` toca no dinheiro. `risk` recebe eventos e não alcança banco nenhum além do seu. `audit` lê o banco do `core`, mas não consegue escrever nele, e o `core` não alcança o banco da auditoria.

### 3. Componentes internos do core

![Componentes internos](diagrams/03-componentes.svg)

As setas mostram o uso principal. `identity` e `reporting` também servem ao `core-admin`, e os pedidos de depósito e de estorno entram pelo `core-api`.

**O que observar.** Três módulos movem dinheiro, cada um a partir de um processo diferente, e todos passam pelo `ledger`. O banco confere isso: o processo do cliente não consegue criar depósito nem estorno, mesmo com defeito. `reconciliation` não usa nenhum outro módulo, para conferir por um caminho próprio.

### 4. Comunicação entre os serviços

![Comunicação entre os serviços](diagrams/04-comunicacao.svg)

**O que observar.** Uma transferência depende só do quadro de cima. Tudo no de baixo pode parar: a pessoa recebe a resposta do mesmo jeito, e o que ficou pendente segue quando voltar.

### 5. Sequência de uma transferência

![Sequência de uma transferência](diagrams/05-sequencia-transferencia.svg)

O fundo azul é uma transação do banco: ou vale inteira, ou não vale.

**O que observar.** Saldo e bloqueio são lidos já travados, então ninguém os altera entre a conferência e a gravação. O limite é conferido outra vez pelo banco ao gravar. O valor de R$ 1.200,00 passa de R$ 1.000,00 no dia e exige um código recente, pedido só depois de se saber que nada mais impede. O aviso a Bia vem depois e não atrasa Ana.

### 6. Falhas e novas tentativas

![Falhas e novas tentativas](diagrams/06-sequencia-falhas.svg)

São três cenários independentes; a cor de fundo só os separa. "loop" é repetição. O estorno está nos diagramas 14 e 15.

**O que observar.** Em A, repetir é seguro porque a chave K identifica o pedido. Em B, o broker parado não impede transferências. Em C, o depósito não depende de o aviso chegar: o `core` pergunta.

### 7. Estados de uma transação

![Estados de uma transação](diagrams/07-estados.svg)

Azul: gravado no banco. Amarelo: deduzido a partir de outra transação. Cinza: não fica gravado.

**O que observar.** Não existe transação "pendente" guardada, então nenhuma fica presa no meio depois de uma queda. Pedidos de depósito e de estorno, que esperam alguém, têm [estados próprios](regras-financeiras.md#estados).

### 8. Entidade-relacionamento do banco

![Entidade-relacionamento](diagrams/08-entidade-relacionamento.svg)

**Este diagrama é para quem desenvolve. Se você é o dono, pode pulá-lo:** a tabela abaixo dá o essencial.

| Tabela | Em português |
|---|---|
| `users` | As pessoas, clientes ou administradores |
| `accounts` | As carteiras, com saldo e bloqueio |
| `daily_usage` | Quanto cada pessoa já movimentou no dia |
| `deposits` | Pedidos de depósito |
| `transactions` | Cada depósito, transferência e estorno |
| `ledger_entries` | O que saiu e o que entrou em cada carteira |
| `reversal_requests`, `reversal_approvals` | Pedidos de estorno e quem aprovou |
| `admin_actions` | Cada ato de administrador, com motivo |

As cores não têm significado. PK é a chave que identifica a linha, FK aponta para outra tabela e UK não se repete. Nas ligações, o traço duplo significa "exatamente um", o círculo significa "pode não haver" e o pé de galinha significa "vários". Sessões, segundo fator, eventos, avisos e colunas secundárias foram omitidos; o [esquema](data/core.sql) tem tudo.

**O que observar.** `ledger_entries` é o coração: cada transação concluída tem dois lançamentos, e os saldos vêm deles. Este é só o banco do `core`; os dos outros três serviços são separados.

### 9. Infraestrutura

![Infraestrutura](diagrams/09-infraestrutura.svg)

"Papel" é o usuário com que se entra no banco, e "volume" é onde os dados ficam. "TLS mútuo" e "NKey" são formas de um serviço provar quem é. Ficaram de fora, para não poluir: os três containers que preparam os bancos e o broker e saem, a consulta do `audit` ao provedor e o envio de métricas.

**O que observar.** Só quatro portas são publicadas, todas na faixa 18000 e apenas para esta máquina. Bancos e broker não publicam nenhuma, então não disputam portas com os containers que você já tem. O `gate` só repassa: é o único, além da observabilidade, que alcança algo fora do projeto, para que um serviço invadido não chegue aos seus outros bancos. Cada processo entra no banco com um papel diferente.

### 10. Fluxo de eventos

![Fluxo de eventos](diagrams/10-fluxo-eventos.svg)

Vermelho é a mensagem que parou e precisa de uma pessoa.

**O que observar.** O evento nasce junto com o fato, por isso não se perde. A contagem é feita na entrega, então até uma mensagem que derruba o processo chega ao fim, em vez de travar as outras. A auditoria é a exceção: lê em ordem e nunca descarta.

### 11. A alternativa com um serviço por assunto

![Alternativa com um serviço por assunto](diagrams/11-alternativa-microsservicos.svg)

**O que observar.** É a opção recusada. Depósitos e estornos passam a depender da rede para mover dinheiro, e o `ledger` continua concentrando saldo, limite e bloqueio, porque separá-los abriria brechas. O motivo completo está em [alternativas](alternativas.md#d-microsserviços-por-domínio).

### 12. Fronteiras de confiança

![Fronteiras de confiança](diagrams/12-fronteiras-de-confianca.svg)

Contorno vermelho tracejado é uma fronteira: quem está dentro confere tudo que chega, mesmo de outra parte nossa. Caixas vermelhas estão fora do nosso controle. Setas grossas vêm de fora.

| Número | O que quem recebe confere |
|---|---|
| 1 e 2 | Quem é a pessoa, se pode e se o recurso é dela. Na 2, também o segundo fator |
| 3 | **O banco confere o processo:** cada um só lê e grava o que lhe cabe, e só cria o seu tipo de movimento |
| 4 | O aviso é mesmo do provedor, é recente e é de um pedido que existe |
| 5 | **O broker confere o serviço:** cada chave só publica e lê os seus assuntos |
| 6 | A auditoria só lê, e compara com o que já guardou |
| 7 | O endereço da cobrança, que é secreto, e se ela ainda pode ser paga |

A tabela completa está no [modelo de ameaças](modelo-de-ameacas.md#fronteiras-de-confiança).

**O que observar.** Entrar no FlowBank não basta. O banco confere de novo cada processo, o broker confere cada serviço, e a auditoria não acredita no `core`.

### 13. Depósito pelo provedor

![Depósito pelo provedor](diagrams/13-sequencia-deposito.svg)

"Webhook" é o aviso que o provedor envia ao `core` pela rede.

**O que observar.** Só vale o que Ana pediu, no valor que pediu, uma única vez. O aviso é guardado antes de ser respondido, e o crédito acontece em seguida. Um valor diferente nunca é creditado, nem por administrador.

### 14. Estados de um pedido de estorno

![Estados de um pedido de estorno](diagrams/14-estados-estorno.svg)

Amarelo: em aberto. Azul: o dinheiro voltou. Cinza: encerrado sem movimento. As três últimas caixas são finais: depois de vencer, a pessoa abre **outro** pedido.

**O que observar.** Não existe "aprovado, mas ainda não estornado": aprovar e devolver são a mesma operação. Negar é definitivo.

### 15. Sequência de um estorno

![Sequência de um estorno](diagrams/15-sequencia-estorno.svg)

O fundo azul é uma transação do banco.

**O que observar.** Acima de R$ 1.000,00 são necessárias duas pessoas, e o banco recusa a segunda aprovação da mesma. Se Bia já gastou o dinheiro, só a última aprovação é desfeita: a primeira permanece, e o pedido continua aberto. A transferência original permanece como estava.

### 16. Login com segundo fator

![Login com segundo fator](diagrams/16-login-dois-fatores.svg)

Mostra quem tem o segundo fator ligado: todo administrador e o cliente que quiser. Para os demais clientes, a sessão fica completa depois da senha.

**O que observar.** A tentativa é contada antes de a senha ser conferida, para que muitos palpites ao mesmo tempo não passem. Um [navegador em que a conta já entrou](seguranca.md#navegador-conhecido) não é barrado quando alguém tenta senhas em muitas contas do mesmo endereço. Cada código vale uma vez. O código do login vale por 5 minutos para ações sensíveis; depois disso, elas pedem outro. Um código de recuperação deixa entrar, mas não vale para elas.
