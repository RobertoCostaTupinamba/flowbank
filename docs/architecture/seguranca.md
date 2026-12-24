# Identidade, administradores e proteções

As ameaças e o que cada controle cobre estão no [modelo de ameaças](modelo-de-ameacas.md). Quem vê o quê está em [contratos da API](contratos-api.md#quem-vê-o-quê).

## Dois tipos de conta, que nunca se misturam

| | Cliente | Administrador |
|---|---|---|
| Como nasce | Cadastro na aplicação | Só pelo terminal |
| Tem carteira | Sim | Não; o banco recusa |
| Endereço | `flowbank.localhost:18080` | `admin.localhost:18081` |
| Processo e papel do banco | `core-api`, `core_api` | `core-admin`, `core_admin` |
| Segundo fator | Opcional; sem ele, movimenta até R$ 1.000,00 por dia | Obrigatório |
| Sessão | 30 minutos parada, 12 horas no total | 15 minutos parada, 8 horas no total |

A mesma pessoa pode ter uma conta de cada tipo, com e-mails diferentes, e o sistema não tem como saber. É um limite aceito.

## Administradores

**Como nasce o primeiro.** `docker compose run --rm core-migrate admin create` pede e-mail, nome e senha no terminal, mostra o QR code do segundo fator e os códigos de recuperação e só grava depois de um código correto. Vale para o primeiro e para todos os outros. **Não existe caminho pela web** para criar ou promover administrador: nenhum papel da aplicação tem essa permissão no banco. Não há conta nem senha padrão. São necessários **pelo menos dois** para o sistema funcionar por completo.

| Ação | Quem basta | Código dos últimos 5 minutos |
|---|---|---|
| Consultar cliente, transações, pedidos, alertas | Um; cada consulta a cliente é auditada | Não, só o do login |
| Bloquear carteira, baixar limite, encerrar sessões de um cliente | Um | Sim |
| Encerrar depósito divergente, concluir alerta, negar estorno | Um | Sim |
| Aprovar estorno até R$ 1.000,00 | Um | Sim |
| Aprovar estorno acima de R$ 1.000,00 | **Dois** | Sim, cada um |
| Desbloquear carteira, subir limite, apagar segundo fator de cliente | **Dois:** um pede, outro confirma em 24 horas | Sim, cada um |

**O que um administrador não pode, de nenhum modo:** transferir, depositar, mudar saldo, creditar depósito divergente, estornar sem pedido do cliente, criar administrador, ver senha, segredo ou código de alguém, trocar senha de cliente, apagar ou alterar histórico, atos ou auditoria, confirmar o próprio pedido. O banco recusa cada um.

Todo ato é uma linha em `admin_actions` ou `reversal_approvals`, com motivo, e é a linha que produz o efeito: não há como agir sem registrar.

**Saída de um administrador.** `admin remove`, no terminal, apaga senha, segundo fator e sessões. O histórico dele permanece.

## Segundo fator

| Ponto | Definição |
|---|---|
| Método | TOTP (RFC 6238): 6 dígitos, 30 segundos, SHA-1, que é o que os aplicativos comuns aceitam. Aceita o código anterior e o próximo |
| Para quem | Obrigatório para administrador; opcional para cliente |
| Quando é pedido | Ao entrar e, de novo, nas ações marcadas acima, na transferência que passa de R$ 1.000,00 no dia, ao trocar a senha e ao desligar o próprio segundo fator |
| Guarda do segredo | 160 bits aleatórios, cifrados com AES-256-GCM. O id da pessoa entra na cifra: copiar o segredo cifrado para outra conta não funciona. A chave está em um arquivo de segredo, fora do banco |
| Reuso de código | Impossível. O banco guarda o último intervalo usado e só aceita um maior. O mesmo código enviado 20 vezes ao mesmo tempo vale uma |
| Código errado | 5 por conta a cada 5 minutos; depois, 429 |
| Recuperação | 10 códigos de uso único, de 80 bits, mostrados uma vez e guardados só como hash. Servem para entrar, não para confirmar ações |
| Cliente perdeu o aparelho e os códigos | Dois administradores apagam o segundo fator. As sessões caem, a pessoa é avisada na aplicação e volta ao teto de R$ 1.000,00 por dia até ligar outro |
| Administrador perdeu | `admin reset`, no terminal. Nenhum colega consegue fazer isso pela web |
| Ligar | Exige a senha. Só vale depois de um código correto |

Como não há e-mail nem telefone, a prova de identidade de quem pede a remoção é feita fora do sistema. É um limite aceito, contido pelo teto e pela segunda pessoa.

## Senha

- Argon2id com 19 MiB, 2 passagens e paralelismo 1, o mínimo recomendado pela OWASP. No máximo 4 cálculos ao mesmo tempo por processo, para que uma rajada de logins não esgote a memória.
- De 12 a 128 caracteres, qualquer composição, sem alterar o que foi digitado. Recusa as que estão em uma lista de senhas comuns embutida e as que contêm "flowbank" ou o e-mail.
- Trocar exige a atual e, se houver segundo fator, um código recente. Encerra as outras sessões e avisa a pessoa.
- **Não há recuperação de senha esquecida**, porque não há canal para provar a identidade.

## Sessão

- Token de 32 bytes aleatórios em cookie `HttpOnly`, `SameSite=Strict`, `Path=/`. O banco guarda só o SHA-256. `Secure` vem ligado; o ambiente local o desliga, porque há navegadores que o recusam em HTTP.
- Depois da senha, a sessão só aceita o código e a saída. O token **muda** ao completar o login e a cada nova confirmação de identidade.
- Cookies de cliente e de administrador têm nomes, endereços e linhas separadas no banco. O `core-api` não consegue nem enxergar uma sessão de administrador.
- Sair vale na hora. A pessoa pode encerrar as outras sessões.
- Entrar e sair, falhas e trocas de credencial geram evento para a auditoria.

## Limite de tentativas

| Contador | Conta | Limite |
|---|---|---|
| Login, por IP + e-mail | Só falhas | 5 por minuto |
| Login, por IP | Só falhas | 30 por minuto |
| Segundo fator, por conta | Só falhas | 5 a cada 5 minutos |
| Cadastro, por IP | Toda tentativa | 30 por minuto |
| Consulta de destinatário, por pessoa | Toda consulta | 60 por minuto |
| Consulta de cliente, por administrador | Toda consulta | 60 por minuto |

- Os contadores ficam no **banco**, comuns a todas as réplicas, e sobrevivem a uma reinicialização.
- A tentativa é contada **antes** de conferir a senha e descontada se der certo. Contada depois, 50 palpites simultâneos passariam todos. Conferido: com limite 5, só 5 chegam a ser verificados.
- Atingido o limite, até a senha certa recebe 429, com `Retry-After`. Se passasse, quem adivinha saberia que acertou.
- Atrás da rede do Docker todos podem aparecer com o mesmo IP; na prática pesa o limite por e-mail. Não há bloqueio permanente de conta, para que um atacante não tranque a vítima.

## Navegador

| Proteção | Como |
|---|---|
| Script injetado | React escapa textos; `Content-Security-Policy: default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'` |
| Outro site disparar uma ação | `SameSite=Strict` e `http.CrossOriginProtection`, da biblioteca padrão do Go. Portas diferentes são origens diferentes |
| Aplicações separadas | Cliente, administrador e provedor em nomes diferentes (`*.localhost`), para que cookie e código de uma não alcancem a outra |
| Endereço de pagamento | O core só guarda e mostra endereço que comece com o do provedor configurado. Abre em outra aba, sem acesso à página de origem |
| Respostas com dados | `Cache-Control: no-store` |

**O que fica no navegador do cliente.** `localStorage` guarda o id da pessoa e os pedidos sem resposta: chave, carteiras, valor e texto. Não guarda sessão, senha nem código. As pendências sobrevivem à saída, porque é isso que evita pagar duas vezes; quem usar o mesmo perfil do navegador consegue lê-las. A aplicação do administrador não guarda nada.

## Limites aceitos

- O cadastro revela se um e-mail já existe (409). Esconder isso exigiria enviar e-mail.
- Sem recuperação de senha e com prova de identidade fora do sistema, como descrito acima.
- HTTP entre navegador e 127.0.0.1.
- Não há aviso fora da aplicação: a pessoa só vê "seu segundo fator foi trocado" ao entrar.
