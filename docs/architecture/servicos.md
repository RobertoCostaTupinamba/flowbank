# Serviços e confiança entre eles

Um **serviço** tem dados próprios e pode ser publicado sozinho. Um **processo** é um programa em execução. O `core` é um serviço com três processos, da mesma imagem, cada um com um papel diferente no banco.

| Serviço | Processo | Faz | Fala com |
|---|---|---|---|
| `core` | `core-api` | Atende o cliente: cadastro, carteiras, transferências, pedidos | Banco do core |
| `core` | `core-admin` | Atende o administrador: bloqueios, limites, estornos, alertas | Banco do core |
| `core` | `core-worker` | Depósitos com o provedor, publicação e leitura de eventos, vencimentos, reconciliação | Banco do core, broker, provedor |
| `provider` | `provider` | Contas fictícias, cobranças, página de pagamento, webhooks | Seu arquivo SQLite, `core-worker` |
| `audit` | `audit` | Diário, provas, conferência independente | Seu banco, broker, visões de leitura do core, provedor |
| `risk` | `risk` | Regras de suspeita | Seu arquivo SQLite, broker |

`core-admin` é separado do `core-api` por **requisito** de segurança, não por prática: a página do cliente e a do administrador não dividem processo, endereço, cookie nem permissão de banco.

## Quem conversa com quem

| De → para | Meio | Como prova quem é | Se o destino não responder |
|---|---|---|---|
| Navegador → `core-api`, `core-admin` | HTTP em 127.0.0.1 | Cookie de sessão | Tela oferece repetir com a mesma chave |
| Navegador → `provider` | HTTP em 127.0.0.1 | Endereço da cobrança com token de 256 bits, como um boleto | A pessoa tenta depois |
| Processos do `core` → PostgreSQL | TLS | Papel e senha próprios de cada processo | 503; nada é gravado pela metade |
| `core-worker` → `provider` | HTTPS com TLS mútuo | Certificado de cliente `core-worker-client` | Depósito fica `requested` e é tentado de novo |
| `provider` → `core-worker` | Webhook em HTTPS | Assinatura Ed25519 da mensagem | Repete por 24 h; o core também consulta |
| `core-worker` → NATS | TLS | Chave NKey do serviço | Eventos esperam na tabela `outbox_events` |
| `audit`, `risk` → NATS | TLS | Chave NKey do serviço | Reconectam e continuam de onde pararam |
| `audit` → PostgreSQL do core | TLS | Papel `core_auditor`, só leitura, só quatro visões | Conferência atrasa e gera alerta |
| `audit` → `provider` | HTTPS com TLS mútuo | Certificado de cliente `audit-client`, só consulta | Conferência de depósitos atrasa |

**Por que mecanismos diferentes.** Entre processos que controlamos, basta provar a identidade da conexão. No webhook é preciso provar a **mensagem**: ela é guardada, processada depois e conferida de novo, quando a conexão já não existe.

**Certificados.** Uma autoridade certificadora local, criada por `make secrets`, emite um certificado por servidor e um por cliente. Cada cliente confia só nela. Não se usa a rede como prova: estar na rede do Docker não dá acesso a nada.

**Conexão sem TLS.** Só entre o navegador e 127.0.0.1. Está nas [exclusões](modelo-de-ameacas.md#o-que-ficou-de-fora-da-asvs).

## Redes do Docker

| Rede | Quem participa |
|---|---|
| `core-db` | Processos do core, `audit`, `postgres-core`, `gate` |
| `audit-db` | `audit`, `postgres-audit` |
| `bus` | `core-worker`, `audit`, `risk`, `nats` |
| `partner` | `core-worker`, `audit`, `provider`, `gate` |
| `publish` | `gate` e, se ligada, a observabilidade |

`risk` não alcança nenhum banco nem o provedor. `provider` não alcança broker nem bancos. `core-api` e `core-admin` não alcançam broker nem provedor. Ninguém dessas redes alcança o outro lado passando pelo `gate`, que só escuta em `publish`. A observabilidade, quando ligada, está em todas.

### Saída de rede

`publish` é a única rede com saída. As outras quatro são internas e isoladas: quem está só nelas não alcança a internet, o computador, nem containers de outros projetos, e não resolve nomes de fora. O `gate` publica as três portas em 127.0.0.1 e repassa os bytes, sem ler, para `core-api`, `core-admin` e a página do `provider`. O motivo e as opções recusadas estão na [ADR 021](adr/021-saida-de-rede.md).

**Risco aceito:** quem invadir o `gate` ou a observabilidade alcança a internet e as portas abertas no computador, inclusive as dos bancos que o dono usa em outros projetos. Lá, o que segura é a senha de cada um. O `gate` não tem segredo nem interpreta o que recebe. A observabilidade é um pacote grande de terceiros, roda como root e é alcançada por todos os processos: só fica ligada em desenvolvimento. Quem chega ao painel é só leitor (`Viewer`), porque quem edita consegue fazê-lo chamar endereços de outra rede. Os coletores atendem sem senha: um serviço invadido lê e falsifica métricas e logs, mas não o diário da auditoria.

### Quem pode travar uma página

O `gate` atende 64 conexões por porta, com memória limitada em cada uma. A próxima espera vaga. Quem para de ler é solto em 15 s, quem não envia nada, em cerca de 20 s, e uma conexão ociosa depois de um pedido, em cerca de 75 s. Os tempos medidos estão nas [evidências](evidencias.md#o-gate-entregue-com-64-conexões-por-porta).

Com as três portas cheias de conexões que enviam até 256 KB e não leem, o `gate` ocupou 42 dos 64 MB, também na segunda vez seguida, e não caiu. **Isso não garante que ninguém o derrube:** envio sem fim, uso prolongado e reabertura em massa não foram testados nesta versão. Se cair, o Docker o religa sozinho; as conexões abertas se perdem, e o dinheiro não é afetado.

**Risco aceito:** quem abre conexões sem parar ocupa as 64 e trava aquela página para os outros, ou deixa cada pedido levando uns 15 s, enquanto quiser. As outras duas portas continuam, nada é lido nem alterado, e as operações em andamento terminam ou se desfazem inteiras. Só alcança a porta quem já está neste computador. Um limite por pessoa não resolveria: [pelo `gate`, todos têm o mesmo endereço](seguranca.md#limite-de-tentativas). **Fora do uso local, isso deixa de ser aceitável**, e a entrada precisaria de um intermediário com limite por origem.

## O que cada um alcança se for invadido

Supõe que o atacante controla o processo inteiro, com suas credenciais.

| Invadido | Consegue | Não consegue | Quem percebe |
|---|---|---|---|
| `core-api` | Agir como qualquer cliente: transferir até o limite diário de cada um, pedir depósitos e estornos, trocar senhas de clientes, ler seus dados; atrasar a auditoria e o `risk`, [enchendo a fila de eventos](#quem-pode-atrasar-a-fila-de-eventos) | Criar depósito ou estorno, desbloquear, subir limite, mudar saldo, ver ou alterar contas, sessões e contadores de tentativa de administrador, gravar sem gerar evento, parar a fila com um evento que não sai ou com a trava do publicador | `risk`, pelos padrões; o alerta de evento parado; o próprio cliente, pelo extrato |
| `core-admin` | Fingir ser dois administradores e aprovar estornos **pedidos por clientes**, bloquear, desbloquear e mudar limites; ler dados de clientes; encher a fila de eventos | Transferir, depositar, inventar pedido de estorno, ler a senha cifrada ou o segundo fator de clientes, trocar senha ou segundo fator de cliente sem deixar ato registrado | `audit`, que guarda cada ato; `risk`, pela quantidade |
| `core-worker` | Creditar depósito **já pedido** por um cliente e não pago; atrasar tudo; publicar eventos falsos | Inventar pedido de depósito, mudar o valor dele, transferir, estornar, aprovar ou negar pedido | `audit`, que compara com o provedor e com o banco |
| `provider` | Dizer que foi pago o que não foi | Creditar algo que ninguém pediu, outro valor, ou acima de R$ 10.000,00 por pessoa por dia | Ninguém por dados: ele é a origem do dinheiro. O teto limita o dano |
| `audit` | Ler transações e saldos, sem nomes nem e-mails; parar de auditar; mentir daqui em diante; [impedir novas conexões](#quem-pode-atrasar-a-fila-de-eventos) ao banco do core | Alterar o core; reescrever o passado sem contradizer as provas guardadas no core | `core`, que tem as provas; alerta de atraso |
| `risk` | Ler os eventos, sem nomes, e-mails nem textos; criar alertas falsos ou calar | Bloquear, mover dinheiro, publicar evento do core, apagar eventos | Administradores, ao tratar os alertas |
| `gate` | Ler e alterar o que passa entre o navegador e as três páginas, porque é HTTP: senhas, códigos e cookies de quem estiver usando; [impedir novas conexões](#quem-pode-atrasar-a-fila-de-eventos) ao banco do core; alcançar a internet e as portas do computador | Entrar no banco, no broker ou na API do provedor; agir por quem não passou por ele | `audit` e `risk`, pelos atos; o próprio cliente, pelo extrato |
| NATS | Atrasar, apagar ou forjar eventos | Alterar qualquer saldo | `audit`, por lacuna ou por diferença com o banco |

Os limites desta tabela são impostos pelo banco e pelo broker, não pelo código de cada serviço, e foram testados com a credencial de cada processo.

### Quem pode atrasar a fila de eventos

Nenhum papel além do `core_worker` consegue **parar** o publicador: não alcança a [trava](modelo-de-dados.md#travas-nomeadas), e o banco recusa [o evento que não sairia](contratos-eventos.md#publicação). Restam dois modos de **atrasar**, aceitos como risco:

- **Encher a fila.** `core_api` e `core_admin` podem gravar eventos de acesso válidos, dezenas de milhares por segundo. Saem cerca de 900 por segundo, então um minuto disso esconde por mais de uma hora o que vier depois. Nada se perde: tudo chega à auditoria, atrasado.
- **Ocupar as conexões sem entrar.** Cada papel tem um [limite de conexões](operacao.md#conexões-com-o-banco-do-core), então quem usa a própria senha não toma o lugar dos outros. Mas o PostgreSQL só confere o limite depois da senha. Quem alcança o banco pela rede (`core-api`, `core-admin`, `core-worker`, `audit` e `gate`) pode abrir 100 conexões e parar no pedido de senha. Elas bloqueiam todos, inclusive o superusuário, por 60 segundos, e basta reabri-las. Quem já está conectado continua; quem precisar entrar, não consegue. Atinge o core inteiro, não só a fila.

O segundo não lê nem altera nada, e [parar o processo suspeito](operacao.md#conexões-esgotadas) resolve na hora. Diminuir o prazo da senha não adianta, porque basta reabrir. Fechar de verdade pede um intermediário na frente do banco, com limite por origem: é uma peça a mais para um ataque que já exige um processo invadido.

Nos dois casos, o evento parado há mais de 60 segundos dispara o [alerta](operacao.md#o-que-se-observa), que também dispara se o `core-admin` não conseguir medir, e `make verify` acusa.

## Segredos

Arquivos em `secrets/`, fora do git, criados por `make secrets` com valores aleatórios novos em cada máquina. O Compose monta cada um em `/run/secrets/` **só no container que precisa**. Nenhum segredo vai em variável de ambiente, imagem ou log.

| Segredo | Quem recebe |
|---|---|
| Senha de cada papel do banco | O processo daquele papel; `core_owner` e `audit_owner`, só os containers de migração |
| `mfa_key`, cifra dos segredos de dois fatores | `core-api`, `core-admin` e `core-migrate`, para `admin create` e `admin reset` |
| `browser_key_app` e `browser_key_admin`, assinam o cookie de [navegador conhecido](seguranca.md#navegador-conhecido) | `core-api`, a primeira; `core-admin`, a segunda |
| Chave privada de webhook, que também calcula o [endereço de pagamento](contratos-eventos.md#endereço-de-pagamento) | `provider`. O `core-worker` tem só a pública |
| Chave privada das provas | `audit`. A pública fica na página de operação |
| Chaves NKey | Cada serviço, a sua. O NATS tem só as públicas, em `nats_nkeys.conf`, que o `nats.conf` inclui |
| Certificados de cliente `core-worker-client` e `audit-client` | `core-worker`, o primeiro; `audit`, o segundo |
| Chave da autoridade certificadora | Ninguém: fica em `secrets/ca/`, não é montada |

`make check` procura segredos em arquivos versionados. A troca de cada segredo está em [operação](operacao.md#trocar-um-segredo).
