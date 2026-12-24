# Segurança

A regra de quem vê o quê está em [contratos da API](contratos-api.md#quem-vê-o-quê).

## Sessão e senha

- **Senha:** Argon2id com 19 MiB, 2 passagens e paralelismo 1, o mínimo recomendado pela OWASP. O hash guarda os parâmetros, para que possam mudar.
- **Token:** 32 bytes aleatórios de `crypto/rand`, em base64url. O banco guarda só o SHA-256.
- **Cookie:** `flowbank_session`, `HttpOnly`, `SameSite=Strict`, `Path=/`, 12 horas sem renovação. `Secure` vem ligado por padrão; o Compose local o desliga, porque há navegadores que recusam `Secure` em `http://localhost`.
- **Sair** apaga a linha da sessão, e o token deixa de valer na hora. Entrar apaga as sessões vencidas do usuário.
- **Login que falha** responde o mesmo texto para e-mail inexistente e senha errada, e calcula um hash nos dois casos para igualar o tempo.

## Proteções

| Ameaça | Defesa |
|---|---|
| Acessar carteira alheia pelo id | Dono no `WHERE` de toda consulta; 404 igual ao de inexistente |
| Outro site disparar uma transferência (CSRF) | `SameSite=Strict` e `http.CrossOriginProtection`, da biblioteca padrão do Go |
| Adivinhar senhas ou criar contas em massa | [Limite de tentativas](#limite-de-tentativas) |
| Script injetado roubar a sessão | Cookie `HttpOnly`; React escapa textos; `Content-Security-Policy: default-src 'self'` |
| Injeção de SQL | Só consultas com parâmetros; concatenar valor em SQL reprova a revisão |
| Corpo enorme | Limite de 64 KiB por requisição e tempo máximo de 10 s |
| Invasor com a conexão da aplicação | O papel `flowbank_app` não altera saldo nem histórico, não desliga gatilhos e não escolhe a data de uma transação. `api` e `worker` se recusam a iniciar com outro papel |
| Segredo no repositório | `.env` fora do git; só `.env.example` é versionado |
| Dado pessoal em log | E-mail, senha, token, cookie e corpo nunca são registrados; só ids |

## Limite de tentativas

| Contador | Conta | Limite por minuto |
|---|---|---|
| Login, por IP + e-mail | Só falhas | 5 |
| Login, por IP | Só falhas | 30 |
| Cadastro, por IP | Toda tentativa | 30, separado do login |

- Login correto não conta e não zera o contador.
- Atingido o limite, **até a senha certa recebe 429**, com `Retry-After`. Se passasse, quem adivinha saberia que acertou.
- Os contadores ficam na memória da `api` e são apagados a cada minuto.

## O que fica no navegador

`localStorage` guarda o id do usuário e os pedidos de pagamento sem resposta: chave, carteiras, valor e descrição. Não guarda sessão nem senha. As pendências sobrevivem à saída, porque é isso que evita pagar duas vezes; a tela nunca as mostra a outro usuário, mas quem usar o mesmo perfil do navegador consegue lê-las com as ferramentas de desenvolvedor.

## Limites aceitos

- O cadastro revela se um e-mail já existe (409). Esconder isso exigiria enviar e-mail, e não há serviço de e-mail.
- O dono das tabelas e o superusuário do PostgreSQL podem alterar o histórico, e uma alteração coerente não é detectada. Veja os [limites conhecidos](regras-financeiras.md#as-dez-regras-obrigatórias).
- O limite de tentativas reinicia com a `api` e não é compartilhado entre réplicas. Atrás da rede do Docker todos podem aparecer com o mesmo IP, então na prática pesa mais o limite por e-mail. Os valores são configuráveis para os testes de carga.
- Não há recuperação de senha, confirmação de e-mail nem segundo fator. Não foram pedidos.
- Não há TLS, porque tudo escuta em 127.0.0.1. Publicar na internet exige rever esta página.
