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
| `core-worker` → `provider` | HTTPS com TLS mútuo | Certificado de cliente `core-worker` | Depósito fica `requested` e é tentado de novo |
| `provider` → `core-worker` | Webhook em HTTPS | Assinatura Ed25519 da mensagem | Repete por 24 h; o core também consulta |
| `core-worker` → NATS | TLS | Chave NKey do serviço | Eventos esperam na tabela `outbox_events` |
| `audit`, `risk` → NATS | TLS | Chave NKey do serviço | Reconectam e continuam de onde pararam |
| `audit` → PostgreSQL do core | TLS | Papel `core_auditor`, só leitura, só quatro visões | Conferência atrasa e gera alerta |
| `audit` → `provider` | HTTPS com TLS mútuo | Certificado de cliente `audit`, só consulta | Conferência de depósitos atrasa |

**Por que mecanismos diferentes.** Entre processos que controlamos, basta provar a identidade da conexão. No webhook é preciso provar a **mensagem**: ela é guardada, processada depois e conferida de novo, quando a conexão já não existe.

**Certificados.** Uma autoridade certificadora local, criada por `make secrets`, emite um certificado por servidor e um por cliente. Cada cliente confia só nela. Não se usa a rede como prova: estar na rede do Docker não dá acesso a nada.

**Conexão sem TLS.** Só entre o navegador e 127.0.0.1. Está nas [exclusões](modelo-de-ameacas.md#o-que-ficou-de-fora-da-asvs).

## Redes do Docker

| Rede | Quem participa |
|---|---|
| `core-db` | Processos do core, `audit`, `postgres-core` |
| `audit-db` | `audit`, `postgres-audit` |
| `bus` | `core-worker`, `audit`, `risk`, `nats` |
| `partner` | `core-worker`, `audit`, `provider` |

`risk` não alcança nenhum banco nem o provedor. `provider` não alcança broker nem bancos. `core-api` e `core-admin` não alcançam broker nem provedor. Só `core-api`, `core-admin` e a página do `provider` publicam porta, em 127.0.0.1.

## O que cada um alcança se for invadido

Supõe que o atacante controla o processo inteiro, com suas credenciais.

| Invadido | Consegue | Não consegue | Quem percebe |
|---|---|---|---|
| `core-api` | Agir como qualquer cliente: transferir até o limite diário de cada um, pedir depósitos e estornos, trocar senhas de clientes, ler seus dados | Criar depósito ou estorno, desbloquear, subir limite, mudar saldo, ver ou alterar contas, sessões e contadores de tentativa de administrador, gravar sem gerar evento | `risk`, pelos padrões; o próprio cliente, pelo extrato |
| `core-admin` | Fingir ser dois administradores e aprovar estornos **pedidos por clientes**, bloquear, desbloquear e mudar limites; ler dados de clientes | Transferir, depositar, inventar pedido de estorno, ler a senha cifrada ou o segundo fator de clientes, trocar senha ou segundo fator de cliente sem deixar ato registrado | `audit`, que guarda cada ato; `risk`, pela quantidade |
| `core-worker` | Creditar depósito **já pedido** por um cliente e não pago; atrasar tudo; publicar eventos falsos | Inventar pedido de depósito, mudar o valor dele, transferir, estornar, aprovar ou negar pedido | `audit`, que compara com o provedor e com o banco |
| `provider` | Dizer que foi pago o que não foi | Creditar algo que ninguém pediu, outro valor, ou acima de R$ 10.000,00 por pessoa por dia | Ninguém por dados: ele é a origem do dinheiro. O teto limita o dano |
| `audit` | Ler transações e saldos, sem nomes nem e-mails; parar de auditar; mentir daqui em diante | Alterar o core; reescrever o passado sem contradizer as provas guardadas no core | `core`, que tem as provas; alerta de atraso |
| `risk` | Ler os eventos, sem nomes, e-mails nem textos; criar alertas falsos ou calar | Bloquear, mover dinheiro, publicar evento do core, apagar eventos | Administradores, ao tratar os alertas |
| NATS | Atrasar, apagar ou forjar eventos | Alterar qualquer saldo | `audit`, por lacuna ou por diferença com o banco |

Os limites desta tabela são impostos pelo banco e pelo broker, não pelo código de cada serviço, e foram testados com a credencial de cada processo.

## Segredos

Arquivos em `secrets/`, fora do git, criados por `make secrets` com valores aleatórios novos em cada máquina. O Compose monta cada um em `/run/secrets/` **só no container que precisa**. Nenhum segredo vai em variável de ambiente, imagem ou log.

| Segredo | Quem recebe |
|---|---|
| Senha de cada papel do banco | O processo daquele papel; `core_owner` e `audit_owner`, só os containers de migração |
| `mfa_key`, cifra dos segredos de dois fatores | `core-api`, `core-admin` |
| `browser_key_app` e `browser_key_admin`, assinam o cookie de [navegador conhecido](seguranca.md#navegador-conhecido) | `core-api`, a primeira; `core-admin`, a segunda |
| Chave privada de webhook | `provider`. O `core-worker` tem só a pública |
| Chave privada das provas | `audit`. A pública fica na página de operação |
| Chaves NKey | Cada serviço, a sua. O NATS tem só as públicas |
| Certificados de cliente | `core-worker` e `audit` |
| Chave da autoridade certificadora | Ninguém: fica em `secrets/ca/`, não é montada |

`make check` procura segredos em arquivos versionados. A troca de cada segredo está em [operação](operacao.md#trocar-um-segredo).
