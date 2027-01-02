# Identidade, administradores e proteções

As ameaças e o que cada controle cobre estão no [modelo de ameaças](modelo-de-ameacas.md). Quem vê o quê está em [contratos da API](contratos-api.md#quem-vê-o-quê).

## Dois tipos de conta, que nunca se misturam

| | Cliente | Administrador |
|---|---|---|
| Como nasce | Cadastro na aplicação | Só pelo terminal |
| Tem carteira | Sim | Não; o banco recusa |
| Endereço | `flowbank.localhost:18080` | `admin.localhost:18081` |
| Processo e papel do banco | `core-api`, `core_api` | `core-admin`, `core_admin` |
| Segundo fator | Opcional; sem ele, e nas 24 horas depois de ligar ou trocar, movimenta até R$ 1.000,00 por dia | Obrigatório |
| Sessão | 30 minutos parada, 12 horas no total | 15 minutos parada, 8 horas no total |

A mesma pessoa pode ter uma conta de cada tipo, com e-mails diferentes, e o sistema não tem como saber. É um limite aceito.

### Sessão parada

O servidor conta os 30 minutos do cliente a partir do último pedido, e a consulta automática da tela também é um pedido. Por isso ela [para](contratos-api.md) depois de 5 minutos sem interação:

- **A tela não fica com o saldo à vista.** Passados 31 minutos do último pedido de qualquer aba, ela confere a sessão, já vencida, e vai para "Entrar". Conferir antes renovaria o prazo. Com uma aba só, isso dá cerca de 36 minutos depois da última interação. As abas sabem umas das outras pela hora desse pedido, que fica em `localStorage`.
- **Voltar o foco conta como interação**, porque é a pessoa que volta, e a tela só reaparece depois de conferir a sessão. **Voltar a rede não conta**, porque acontece sem ninguém.
- **Ao voltar de uma suspensão com a sessão vencida**, a tela esconde o conteúdo em até 1 segundo, ou no primeiro toque, antes de perguntar ao servidor.
- **Um pedido de dinheiro em curso** segue a [regra para o frontend](regras-financeiras.md#regra-para-o-frontend) até o fim, e a pendência continua guardada para a próxima entrada.

Isso protege quem esqueceu a tela aberta. Contra quem controla o navegador, o que vale é o prazo total de 12 horas.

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

**O que um administrador não pode, de nenhum modo:** transferir, depositar, mudar saldo, creditar depósito divergente, estornar sem pedido do cliente, criar administrador, ver senha, segredo ou código de alguém, trocar senha de cliente, apagar ou alterar histórico, atos ou auditoria, confirmar o próprio pedido, concluir alerta sobre si mesmo. O banco recusa cada um.

Todo ato é uma linha em `admin_actions` ou `reversal_approvals`, com motivo, e é a linha que produz o efeito: não há como agir sem registrar.

### Pedidos que esperam outra pessoa

Valem para desbloquear carteira, subir limite e apagar segundo fator. O banco garante:

- **Um em aberto por alvo e tipo.** O segundo recebe 409 `action_exists`.
- **Proteção mais nova vence.** Bloquear a carteira de novo cancela o desbloqueio em aberto; baixar o limite, pela própria pessoa ou por um administrador, cancela o aumento. Confirmar depois dá 409. Isso vale mesmo para um pedido que ainda está sendo gravado: pedidos e proteções do mesmo alvo passam um por vez, e a proteção espera o pedido para então cancelá-lo.
- **24 horas.** Depois disso o pedido vence e não aceita confirmação. Aparece como "Vencido" na lista assim que o `core-worker` o marca, ou quando alguém faz outro igual.
- **Subir é subir.** Um aumento para valor igual ou menor que o atual é recusado já no pedido.

**Saída de um administrador.** `admin remove`, no terminal, desativa a conta: apaga segundo fator, códigos e sessões e troca a senha por um valor que nenhuma digitação confere. Os pedidos dele em aberto são cancelados, inclusive um que esteja sendo gravado naquele instante, e as aprovações que ainda não completaram um estorno deixam de contar. O que já foi feito continua valendo, e o histórico permanece.

## Segundo fator

| Ponto | Definição |
|---|---|
| Método | TOTP (RFC 6238): 6 dígitos, 30 segundos, SHA-1, que é o que os aplicativos comuns aceitam. Aceita o código anterior e o próximo |
| Para quem | Obrigatório para administrador; opcional para cliente |
| Quando é pedido | Ao entrar e, se o último código do aplicativo nesta sessão tiver mais de 5 minutos, de novo, nas ações marcadas acima, na transferência que passa de R$ 1.000,00 no dia, ao trocar a senha e ao desligar o próprio segundo fator. O código digitado ao entrar conta como recente; o de recuperação, não |
| Guarda do segredo | 160 bits aleatórios, cifrados com AES-256-GCM. O id da pessoa entra na cifra: copiar o segredo cifrado para outra conta não funciona. A chave está em um arquivo de segredo, fora do banco |
| Reuso de código | Impossível. O banco guarda o último intervalo usado e só aceita um maior. O mesmo código enviado 20 vezes ao mesmo tempo vale uma. Ao confirmar um aparelho novo, conta só o segredo novo: o código dele vale mesmo que o do antigo tenha sido usado no mesmo intervalo, e passa a ser o último usado. Digitar de novo o que ainda está na tela do aplicativo dá `invalid_code` e conta como erro; a mensagem manda esperar o próximo |
| Código errado | 5 por conta a cada 5 minutos; depois, 429 |
| Recuperação | 10 códigos de uso único, de 80 bits, mostrados uma vez e guardados só como hash. Servem para duas coisas: entrar, e trocar o segundo fator junto com a senha. **Não** confirmam ações nem contam como código recente. A tela mostra quantos restam |
| Ligar | Exige a senha. Só vale depois de um código correto, que mostra os 10 códigos de recuperação. O segredo vale 10 minutos: depois disso, confirmar dá `invalid_code`, e é preciso começar de novo. Pedir outro substitui o anterior; abandonar no meio não muda o que já valia |
| Trocar de aparelho, ou gerar novos códigos | Exige a senha **e** um código, do aplicativo atual ou de recuperação. **O código é gasto ao começar, mesmo que a troca não termine**, e a tela avisa antes. O antigo vale até o novo receber um código correto. Os 10 códigos são refeitos |
| O que ligar, trocar e desligar causam | Encerram as outras sessões, fazem os outros navegadores deixarem de ser [conhecidos](#navegador-conhecido) e avisam a pessoa. Depois de ligar ou trocar, o teto de R$ 1.000,00 por dia vale por mais 24 horas |
| Cliente perdeu o aparelho e tem os códigos | Entra com um e troca com outro. Com um só restante, não o gasta para entrar: pede a dois administradores |
| Cliente perdeu o aparelho e os códigos | Dois administradores apagam o segundo fator. As sessões caem, a pessoa é avisada na aplicação e volta ao teto de R$ 1.000,00 por dia, até 24 horas depois de ligar outro |
| Administrador perdeu o aparelho | `admin reset`, no terminal. Um código de recuperação deixa entrar e consultar, mas não agir. Nenhum colega consegue fazer isso pela web |

Como não há e-mail nem telefone, a prova de identidade de quem pede a remoção é feita fora do sistema. É um limite aceito, contido pelo teto e pela segunda pessoa.

### O que consegue quem descobriu só a senha

| Conta | Consegue | Não consegue |
|---|---|---|
| Cliente **sem** segundo fator | Entrar, ver saldo e histórico e transferir até R$ 1.000,00 por dia. Trocar a senha ou ligar o próprio segundo fator e, com isso, **deixar o dono da conta para fora**. Vinte e quatro horas depois de ligar, transferir até o limite diário | Passar de R$ 1.000,00 por dia no primeiro dia, subir o limite, mexer em outra conta |
| Cliente **com** segundo fator | Saber que a senha está certa e errar códigos de propósito, o que faz o dono esperar até 5 minutos para entrar | Ver ou mover qualquer coisa |
| Administrador | O mesmo que na linha acima | Ver ou decidir qualquer coisa |

O dono que ficou para fora depende dos administradores: um bloqueia as carteiras na hora, dois apagam o segundo fator. Se a senha também foi trocada, não há como devolver a conta, porque [não há recuperação de senha](#senha). Isto é um limite aceito do segundo fator opcional, que o dono aprovou na [pergunta 3](suposicoes-riscos-perguntas.md#perguntas-respondidas-pelo-dono).

## Senha

- Argon2id com 19 MiB, 2 passagens e paralelismo 1, o mínimo recomendado pela OWASP. No máximo 4 cálculos ao mesmo tempo por processo, para que uma rajada de logins não esgote a memória.
- De 12 a 128 caracteres, qualquer composição, sem alterar o que foi digitado. Recusa as que estão em uma lista de senhas comuns embutida e as que contêm "flowbank" ou o e-mail.
- Trocar exige a atual e, se houver segundo fator, um código recente. Encerra as outras sessões e avisa a pessoa. Senha errada aqui, ou ao ligar o segundo fator, conta no limite de login por IP e e-mail.
- **Não há recuperação de senha esquecida**, porque não há canal para provar a identidade.

## Sessão

- Token de 32 bytes aleatórios em cookie `HttpOnly`, `SameSite=Strict`, `Path=/`. O banco guarda só o SHA-256. `Secure` vem ligado; o ambiente local o desliga, porque há navegadores que o recusam em HTTP.
- Depois da senha, a sessão só aceita o código e a saída. O token **muda** ao completar o login e a cada nova confirmação de identidade.
- Cookies de cliente e de administrador têm nomes, endereços e linhas separadas no banco. O `core-api` não consegue nem enxergar uma sessão ou um contador de tentativas de administrador, e o `core-admin` não consegue ler a senha cifrada de um cliente.
- Sair vale na hora. A pessoa pode encerrar as outras sessões.
- Entrar e sair, falhas e trocas de credencial geram evento para a auditoria.

### Login que cruza com uma troca de credencial

Conferir a senha demora e acontece fora de transação. Nesse intervalo, a senha pode ser trocada, as sessões encerradas ou o administrador removido. Sem as regras abaixo, um login começado com a senha antiga terminaria com uma sessão válida, que a troca já não alcançaria.

1. **Ler junto.** O hash da senha e o `browser_epoch` vêm da mesma consulta. No `core-admin`: `SELECT c.id, c.password_hash, u.browser_epoch FROM admin_credentials($1) c JOIN users u ON u.id = c.id`.
2. **Gravar só se nada mudou.** A sessão nasce de um `INSERT INTO sessions ... SELECT ... FROM users WHERE id = $1 AND browser_epoch = $2 AND disabled_at IS NULL FOR SHARE`. Zero linhas: o login é recusado. `disabled_at` é necessário porque remover um administrador não soma ao contador.
3. **Usar o mesmo valor** no cookie de [navegador conhecido](#navegador-conhecido). Reler o contador depois daria um cookie válido a quem entrou com a senha antiga.
4. **Quem já tem sessão** passa pela mesma dúvida: ela pode ter sido encerrada depois de o pedido chegar. Ao enviar o código do login, confirmar a identidade, trocar a senha, encerrar as outras sessões e ligar, trocar ou desligar o segundo fator, a transação trava `users` e depois procura a linha da própria sessão. Se ela sumiu, desfaz tudo: nenhum código é gasto e nada muda. O contador que vai no cookie é o lido sob essa trava.

| Onde a pessoa estava | Resposta | Por quê |
|---|---|---|
| Entrando com e-mail e senha | 401 `invalid_credentials`, igual a senha errada; a tentativa continua contada e gera `login_failed` | Uma resposta própria diria a quem tem a senha antiga que ela estava certa. Quem só teve as sessões encerradas tenta de novo e entra |
| Enviando o código, ou já dentro | 401 `unauthenticated`; a tentativa de código é descontada | A sessão não existe mais. A tela volta para o login |

**Ordem das travas.** Toda transação que mexe em credencial trava nesta ordem: `users`, `sessions`, `recovery_codes`, `second_factors`. Todas começam por `users`:

- Quem vai mudar `users` começa pelo `UPDATE`. Quem só precisa que ela não mude usa `FOR SHARE`. Nunca `FOR SHARE` e depois `UPDATE`: duas assim travam uma à outra.
- Sair e renovar o prazo da sessão tocam uma linha de `sessions` e não pegam outra trava depois. A [limpeza](#limpeza-do-que-venceu) também, porque apaga uma por transação.
- Os contadores de tentativas ficam em transação própria, fora desta.
- `remove_admin` apaga `second_factors` antes de `recovery_codes`. Não há risco, porque já segura `users` com exclusividade.

## Limite de tentativas

| Contador | Conta | Limite |
|---|---|---|
| Login, por IP + e-mail | Só falhas, de todos | 5 por minuto |
| Login, por IP | Só falhas, menos as de um [navegador conhecido](#navegador-conhecido) naquela conta | 30 por minuto |
| Segundo fator, por conta | Só falhas | 5 a cada 5 minutos |
| Cadastro, por IP | Toda tentativa | 30 por minuto |
| Consulta de destinatário, por pessoa | Toda consulta | 60 por minuto |
| Consulta de cliente, por administrador | Toda consulta | 60 por minuto |

- Os contadores ficam no **banco**, comuns a todas as réplicas, e sobrevivem a uma reinicialização.
- A tentativa é contada **antes** de conferir a senha e [descontada](#como-uma-tentativa-é-contada) se der certo. Contada depois, 50 palpites simultâneos passariam todos. Conferido: com limite 5, só 5 chegam a ser verificados.
- **Conta só quem já tem uma das 4 vagas de cálculo da senha.** Contando quem ainda está na fila, 100 pessoas com a senha certa, entrando juntas de navegadores novos, geravam 59 recusas falsas; assim, nenhuma.
- **Os dois contadores de login somam na mesma transação**, sempre o de IP + e-mail primeiro. Se um deles passar do limite, nada é somado e a senha não é conferida: uma tentativa recusada não prejudica outra pessoa.
- Atingido o limite, até a senha certa recebe 429, com `Retry-After`. Se passasse, quem adivinha saberia que acertou.
- **O IP é o da conexão**, dado por `web.ClientIP(ctx)`, sem a porta. `X-Forwarded-For` e parecidos são ignorados, porque qualquer um os escreve.
- **Pelo `gate`, todos aparecem com o mesmo IP**, o dele. Daí três efeitos aceitos. Enquanto alguém tenta senhas em muitas contas, quem entra por um navegador **novo** espera; quem já usa o sistema não percebe. Quem errar de propósito a senha de alguém faz essa pessoa esperar até um minuto, mesmo em navegador conhecido. E quem fizer 30 cadastros por minuto atrasa os cadastros dos outros.
- **O que ainda passa:** uma senha comum pode ser tentada em 30 contas por minuto a partir de cada endereço. Sem o contador por IP, seriam cerca de 200 por segundo.
- **Em IPv6 conta o endereço inteiro**, e quem tem uma faixa deles escaparia do limite por IP. Aceito em uso local: as redes do projeto não têm IPv6, e o core só vê o endereço do `gate`. O limite por IP + e-mail também usa o IP. **Fora do uso local** são precisas duas mudanças juntas: receber o IP verdadeiro de um intermediário confiável e, em IPv6, contar pelo prefixo /64. Uma sem a outra não resolve.
- Não há bloqueio permanente de conta, para que um atacante não tranque a vítima de vez.

### Como uma tentativa é contada

1. **Antes da fila:** uma leitura, sem somar, dos mesmos contadores. Quem já está no limite, em uma janela que ainda não venceu, recebe 429 na hora e não ocupa a fila. É só um atalho: passar por ele não garante nada.
2. **Com a vaga:** a tentativa é somada. É esta contagem que decide, porque muitos podem ter passado juntos pela leitura. Ela devolve o `window_started_at` de cada contador.
3. **Se der certo:** desconta 1 de cada contador somado, só `WHERE window_started_at` for o mesmo que a contagem devolveu. Se a janela virou enquanto a senha era conferida, não há o que descontar: tirar da janela nova daria palpites a mais.

O desconto do segundo fator segue a mesma regra. Nenhuma conexão com o banco fica presa durante a fila ou o cálculo da senha.

### Limpeza do que venceu

Um laço do `core-worker` apaga contadores com janela iniciada há mais de 1 hora e sessões vencidas. **Lê as chaves e apaga uma linha por transação**, repetindo no `DELETE` a condição de vencida, porque ela pode ter sido renovada depois da leitura.

Apagar muitas linhas em um só comando as trava em qualquer ordem e cruza com um login ou uma troca de senha. `FOR UPDATE SKIP LOCKED` evitaria isso, mas o banco o recusa ao `core_worker`: exige `UPDATE`, e ele só tem `SELECT` e `DELETE`. Com uma trava por vez, não há como formar um círculo, e nenhuma permissão nova é necessária.

### Navegador conhecido

Um cookie que diz "esta conta já entrou neste navegador". Serve **só** para não contar no limite de login por IP. Não abre sessão, não dispensa a senha nem o segundo fator, e o limite por IP + e-mail continua valendo.

| Ponto | Definição |
|---|---|
| Nome | `flowbank_app_browser` no cliente, `flowbank_admin_browser` no administrador |
| Atributos | `HttpOnly`, `SameSite=Strict`, `Path=/v1/sessions`, `Max-Age` de 30 dias; `Secure` como no cookie de sessão |
| Conteúdo | `v1.<id da pessoa>.<contador>.<emissão, em segundos Unix>.<assinatura>`. O contador é `users.browser_epoch`. Nada disso é segredo |
| Assinatura | HMAC-SHA256, em base64url sem `=`, dos bytes `flowbank-browser-v1\n<app ou admin>\n<id>\n<contador>\n<emissão>`, com `\n` como quebra de linha |
| Chave | 32 bytes aleatórios. `browser_key_app` fica só no `core-api`; `browser_key_admin`, só no `core-admin` |
| Quando é emitido | Sempre que uma sessão fica completa: depois da senha e, para quem tem segundo fator, também do código. No cadastro, idem. Cada login renova os 30 dias |
| Como se confere | Separa em exatamente cinco partes, refaz os bytes assinados com o texto recebido, sem converter nada, e compara com `hmac.Equal`. Só depois disso interpreta id, contador e emissão |
| Quando é aceito | A assinatura confere, o id é o da conta do e-mail digitado, o contador é o atual e a emissão não está no futuro e tem menos de 30 dias. Fora disso, o login segue como se não houvesse cookie, sem erro diferente |
| Quando deixa de valer | Tudo que encerra as outras sessões soma 1 ao contador, na mesma transação: trocar a senha; encerrar as outras sessões; ligar, trocar ou desligar o segundo fator; um administrador encerrar as sessões; dois apagarem o segundo fator; `admin reset`. O navegador que fez a mudança recebe um cookie novo. Também: 30 dias, ou a troca da chave |
| Sair | **Não** invalida. É ao entrar de novo que ele serve |
| Duas contas no mesmo navegador | Só a última a entrar é conhecida |
| Se for copiado | Rende 5 palpites por minuto naquela conta, o mesmo que já se tem sem ele |

O vínculo com a conta é indispensável: sem ele, um atacante entraria na própria conta e ficaria isento para atacar as outras.

## Navegador

| Proteção | Como |
|---|---|
| Script injetado | React escapa textos; `Content-Security-Policy: default-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'` |
| Arquivo ou resposta lido como outro tipo | `X-Content-Type-Options: nosniff` em toda resposta |
| Outro site disparar uma ação | `SameSite=Strict` e `http.CrossOriginProtection`, da biblioteca padrão do Go. Portas diferentes são origens diferentes |
| Aplicações separadas | Cliente, administrador e provedor em nomes diferentes (`*.localhost`), para que cookie e código de uma não alcancem a outra |
| Endereço de pagamento | O core só guarda e mostra endereço que [comece com o do provedor configurado](contratos-eventos.md#endereço-de-pagamento), barra incluída. Abre em outra aba, sem acesso à página de origem |
| Respostas com dados e o documento HTML do administrador | `Cache-Control: no-store` |

**O que fica no navegador do cliente.** `localStorage` guarda o id da pessoa e os pedidos sem resposta: chave, carteiras, valor e texto. Não guarda sessão, senha nem código. As pendências sobrevivem à saída, porque é isso que evita pagar duas vezes; quem usar o mesmo perfil do navegador consegue lê-las. A aplicação do administrador não usa `localStorage`; só o histórico da aba guarda o id do administrador que abriu cada ficha, sem dado do cliente, para que o Voltar de outro administrador não a consulte.

## Limites aceitos

- O cadastro revela se um e-mail já existe (409). Esconder isso exigiria enviar e-mail.
- Sem recuperação de senha e com prova de identidade fora do sistema, como descrito acima. Quem tem só a senha de um cliente sem segundo fator pode [tomar a conta](#o-que-consegue-quem-descobriu-só-a-senha).
- HTTP entre navegador e 127.0.0.1.
- Não há aviso fora da aplicação: a pessoa só vê "seu segundo fator foi trocado" ao entrar.
