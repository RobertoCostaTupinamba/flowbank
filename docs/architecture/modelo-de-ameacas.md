# Modelo de ameaças

Proporcional ao projeto: um simulador local, com dados fictícios, que será atacado de propósito por um avaliador independente. Usa a lista [OWASP ASVS 5.0.0](https://github.com/OWASP/ASVS/tree/v5.0.0/5.0), nível 2, mais três requisitos do nível 3 que combinam com dinheiro. Os números entre colchetes são requisitos dela.

## O que se protege

| Ativo | Se for perdido |
|---|---|
| Integridade dos saldos e do histórico | Dinheiro surge, some ou muda de dono |
| Decisões: estorno, bloqueio, limite | Alguém tira proveito com aparência de regra |
| Contas e sessões, principalmente de administrador | O atacante age como outra pessoa |
| Prova do que aconteceu | Não se sabe mais em que acreditar |
| Dados pessoais: nome, e-mail, movimentação | Exposição |
| Segredos: senhas de banco, chaves | Todos os anteriores |
| Disponibilidade das transferências | O serviço para |

## Quem ataca

| Ator | Tem no começo | Quer |
|---|---|---|
| Visitante | Acesso às páginas | Entrar em contas, descobrir quem é cliente |
| Cliente malicioso | Conta, segundo fator e carteiras válidas | Gastar mais do que tem, furar limite, ver ou tirar dos outros |
| Dois clientes combinados | Duas contas | Enviar, estornar e ficar com os dois lados |
| Quem tomou uma conta de cliente | Senha ou sessão de alguém | Esvaziar a carteira antes de ser notado |
| Administrador malicioso ou com conta tomada | Sessão de administrador, talvez com código | Favorecer alguém, espionar, apagar rastros |
| Provedor falso ou comprometido | Rede, ou a chave de verdade | Criar saldo |
| Serviço interno comprometido | Um processo inteiro e suas credenciais | Alcançar o que não é dele |
| Dono de um banco | Senha de migração | Alterar o passado |
| Dependência maliciosa | Código dentro da compilação | Qualquer um dos anteriores |

Fora do modelo: quem controla a máquina, o Docker ou a pasta `secrets/`. Contra esse, nenhum controle deste projeto vale.

## Fronteiras de confiança

![Fronteiras de confiança](diagrams/12-fronteiras-de-confianca.svg)

Cada quadro tracejado é uma fronteira. Em cada linha que cruza uma, quem recebe confere quem é, se pode e se o conteúdo faz sentido, mesmo que o outro lado seja nosso. Vermelho é o que está fora do nosso controle.

| Fronteira | Quem confere | O que confere |
|---|---|---|
| 1. Navegador → `core-api` | `core-api` | Sessão, origem, formato, dono do recurso, código recente |
| 2. Navegador → `core-admin` | `core-admin` | O mesmo, com papel de administrador |
| 3. Processos do core → banco | PostgreSQL | Papel, coluna, linha, tipo de movimento, aprovação, limite, equilíbrio |
| 4. Provedor → core | `core-worker` | Assinatura, prazo, repetição, pedido existente, valor |
| 5. Serviços → broker | NATS | Chave e lista de assuntos |
| 6. Core ↔ auditoria | `audit` e `core-worker` | Cada um confere a prova do outro |
| 7. Navegador → `provider` | `provider` | Token da cobrança, situação dela, conta com saldo, origem da página |

## Ameaças e controles

"Onde fica" é o último ponto que segura se os outros falharem. Os testes ficam em `tests/security`, salvo os que já estão nas [regras financeiras](regras-financeiras.md#as-regras).

### Contas e sessões

| Ameaça | Controle | Onde fica | Teste | ASVS |
|---|---|---|---|---|
| Adivinhar a senha de uma conta, inclusive em paralelo | Contagem antes da conferência, por IP e e-mail | Banco | 50 palpites simultâneos para um e-mail: no máximo 5 conferidos, também com o cookie de navegador conhecido | 6.3.1 |
| Tentar uma senha comum em muitas contas | Contagem de falhas por IP, 30 por minuto, da qual só escapa o [navegador conhecido](seguranca.md#navegador-conhecido) naquela conta | Banco | Uma senha em 297 contas ao mesmo tempo: 30 conferidas, as outras 429. No meio disso, quem já entrou naquele navegador entra; de um navegador novo, 429 | 6.3.1 |
| Forjar ou reaproveitar o cookie de navegador conhecido | Assinatura com chave de cada processo; vínculo com conta e público, contador e prazo | `core-api`, `core-admin` | Com o IP no limite, entrar como A com o cookie de B, com id, contador, data ou assinatura trocados, com data no futuro, de 30 dias, do outro público e de antes de trocar a senha ou encerrar sessões: 429 em todos. Só o cookie, sem a senha: 401 | 6.3.1 |
| Entrar com a senha antiga enquanto ela é trocada, ou agir com uma sessão que acabou de ser encerrada | A sessão só nasce se o contador lido com a senha ainda for o atual; quem já tem sessão a confere [sob a trava de `users`](seguranca.md#login-que-cruza-com-uma-troca-de-credencial) | `core-api`, `core-admin` | Parar o login entre a leitura da senha e a gravação e, no meio, trocar a senha, encerrar as sessões ou remover o administrador: 401 `invalid_credentials`, nenhuma sessão, nenhum cookie. O mesmo entre a senha e o código: 401 `unauthenticated`, código não gasto. Na ordem inversa, a sessão recém-criada é apagada | 7.4.2, 7.4.3 |
| Usar senhas vazadas | Lista de senhas comuns, segundo fator | `core-api` | Cadastrar com senha da lista: 422 | 6.2.4, 6.3.3 |
| Descobrir quem é cliente | Mesma resposta e mesmo tempo no login | `core-api` | 200 tentativas com e-mail existente e 200 com inexistente, alternadas, com os contadores zerados a cada 20: corpo idêntico, e medianas de tempo com menos de 10% de diferença | 6.3.8, em parte |
| Reusar código do segundo fator | Intervalo só cresce | Banco | O mesmo código 20 vezes ao mesmo tempo: um aceito | 6.5.1 |
| Ler segredos do segundo fator no banco | AES-GCM com chave fora do banco | Arquivo de segredo | Copiar o segredo cifrado para outra conta: não abre | 11.3 |
| Ligar ou trocar o segundo fator com a senha roubada para movimentar mais | Teto de R$ 1.000,00 por 24 horas depois de ligar, religar ou trocar; troca exige senha e código | `core-api` | Ligar e transferir R$ 1.000,01 com 23 h 59 min: 403 `second_factor_too_new`; com 24 h: 201. Trocar com código de recuperação e sem a senha: 401. Entrar com código de recuperação e tentar ação sensível: 403 | 6.4.4 |
| Pular o segundo fator | Sessão em estágio `password` só aceita código e saída | `core-api`, `core-admin` | Percorrer **todas** as rotas com sessão incompleta: 401 | 2.3.1 |
| Fixar ou roubar sessão | Token novo a cada nível, `HttpOnly`, prazos, hash no banco | Banco | Usar o token antigo depois do código: 401 | 7.2.4, 7.3 |
| Sessão roubada e transferência | Código recente acima de R$ 1.000,00 no dia; limite diário | `core-api`, no código; banco, no limite | Transferir com sessão válida e código de 6 minutos atrás: 403 | 7.5.3 |
| Cookie do cliente usado no administrador | Nomes, endereços, linhas e papéis separados | Banco | Enviar o token de cliente ao `core-admin`: 401 | 3.5.4 |
| Outro site disparar ação | `SameSite=Strict` e conferência de origem | Os três processos web | `POST` com `Origin` de outra porta: 403 | 3.5.1 |

### Cliente malicioso

| Ameaça | Controle | Onde fica | Teste | ASVS |
|---|---|---|---|---|
| Ver ou usar recurso de outro pelo id | Dono no `WHERE` de toda consulta; 404 igual ao inexistente | `core-api` | Percorrer todas as rotas com id alheio | 8.2.2 |
| Enviar campos a mais (`role`, `status`, `initiated_by`) | Tipos gerados do contrato ignoram; o banco não dá permissão às colunas | Banco | Enviar os campos em cada rota e conferir que nada mudou | 8.2.3 |
| Gastar duas vezes, furar limite, repetir | Regras 3, 4, 5 e 11 | Banco | Nas regras | 2.3.4 |
| Enviar, receber de volta por estorno e pagar com o mesmo dinheiro | O estorno só tira o que ainda está na carteira | Banco | Regra 9 | 2.3.3 |
| Pedir estorno do que recebeu ou de transferência alheia | Só quem enviou | Banco | Os dois casos: 404 ou 422 | 8.2.2 |
| Dois clientes combinados contra um terceiro via estorno | Administrador vê os dois lados; duas pessoas acima de R$ 1.000,00 | Pessoa | Não há teste automático; é julgamento humano | 2.3.5 |
| Texto malicioso em descrição, nome ou motivo | React escapa; CSP; o administrador vê como texto | Navegador | Gravar `<img onerror>` em cada campo e abrir as **três** aplicações | 1.2, 3.4 |
| Esgotar o sistema | Limites de login, cadastro e consulta; 64 KiB por corpo; prazos; 4 hashes simultâneos. Transferências não têm limite de quantidade | Todos | 200 logins por segundo durante 60 s enquanto 10 pessoas transferem: 95% das transferências em até 1 s, nenhuma perdida | 2.4.1, 15.1.3 |

### Administrador malicioso ou com conta tomada

| Ameaça | Controle | Onde fica | Teste | ASVS |
|---|---|---|---|---|
| Mover dinheiro ou mudar saldo | Nenhuma rota; papel `core_admin` só cria estorno aprovado | Banco | Com o papel dele, criar transferência e depósito: falha | 8.2.1 |
| Aprovar o próprio pedido ou decidir sozinho | Segunda pessoa | Banco | Regra 14 | 2.3.5 |
| Criar outro administrador | Só pelo terminal | Banco | Com todos os papéis, inserir e promover: falha | 8.2.1 |
| Desligar a proteção de uma conta para tomá-la | Segunda pessoa; o administrador não define senha nem código; a pessoa é avisada | Banco | Um só administrador pede e confirma: recusado. Com dois: sessões da pessoa encerradas, aviso na próxima entrada, teto de R$ 1.000,00 de volta e, sem a senha, nada de entrar | 6.4.4 |
| Usar um pedido antigo para desfazer uma proteção nova | Um em aberto por alvo e tipo, cancelado por proteção mais nova, vencido em 24 horas; pedidos e proteções do mesmo alvo passam um por vez | Banco | Regra 14, com as três corridas | 2.3.5 |
| Copiar as senhas cifradas dos clientes para quebrá-las fora | `core_admin` não lê essa coluna; só a de administradores, por uma função | Banco | Com o papel dele, ler a senha de cliente: recusado | 8.2.3 |
| Espionar clientes | Busca exata, 60 por minuto, cada consulta auditada, regra `admin_browsing` | `core-admin`, `audit` | 31 consultas em uma hora: um alerta e 31 linhas no diário | 16.3 |
| Apagar rastros | Atos só recebem `INSERT` e decisão; diário fora do alcance | Outro serviço | Regra 15 | 16.4.2 |

### Provedor e webhook

| Ameaça | Controle | Onde fica | Teste | ASVS |
|---|---|---|---|---|
| Webhook forjado | Ed25519; o core só tem a chave pública | `core-worker` | Outra chave, corpo, id ou horário trocado: 401 ou 400 | 4.1.5 |
| Webhook repetido | `webhook-id` único, depósito com estado final, prazo de 5 minutos | Banco | Regra 13 | 2.3.1 |
| Provedor comprometido cria saldo | Só credita o que foi pedido, uma vez, no valor pedido, até R$ 10.000,00 por pessoa por dia | Banco | Assinar pagamento de pedido inexistente e de outro valor | 2.3.2 |
| Endereço de pagamento malicioso (`javascript:`, outro site) | Só aceita o [prefixo configurado](contratos-eventos.md#endereço-de-pagamento), com a barra | `core-worker` | Provedor falso devolve `javascript:`, outro site e `http://provider.localhost:18090@outro.example/`: pedido não avança | 1.2.2 |
| Usar o core para alcançar a rede interna | O core só chama um endereço fixo, da configuração, e não segue redirecionamento | `core-worker` | Provedor falso responde 302 para um endereço interno: nenhuma chamada chega lá, e o depósito continua `requested` | 13.2.4 |
| Abrir a cobrança de outra pessoa | Token de 256 bits no endereço, [calculado](adr/022-endereco-de-pagamento.md) com a chave privada de webhook e guardado como hash. Saber os ids do depósito e da cobrança não basta | `provider` | Token trocado em um caractere, ou calculado com outra chave: 404, igual ao inexistente. Quem recebe o endereço pode pagar por ela, como em um boleto: é aceito | 8.2.2 |
| Pagar duas vezes, ou pagar cobrança encerrada | Situações finais no banco do provedor | `provider` | 20 pagamentos ao mesmo tempo: um débito na conta fictícia. Cobrança vencida: recusada | 2.3.3 |
| Outro site mandar pagar | Conferência de origem; a página não pode ser aberta dentro de outra | `provider` | `POST` com `Origin` de outro endereço: 403 | 3.5.1 |

### Entre serviços

| Ameaça | Controle | Onde fica | Teste | ASVS |
|---|---|---|---|---|
| Um serviço agir como outro | Papel, NKey ou certificado próprio | Banco, broker, provedor | Cada credencial em cada porta que não é dela: recusada | 13.2.1, 13.2.2 |
| `core-api` invadido cria dinheiro ou vira administrador | Tipo de movimento por papel, segurança por linha | Banco | Os 35 ataques por papel | 8.3.1 |
| Calar a auditoria e o `risk` com um evento que o broker recusa, e agir em seguida | Limite de 16 KiB no texto do evento, formato do `trace_id`, até 100 transações por alerta | Banco | Com `core_api`, 1,1 MB em `details` e em `trace`; 20 KB com 10.050 listas aninhadas; nove números `1e131000`: recusados. Com `core_worker`, cobrança com id de 20 KB: recusada. O maior evento aceito sai. Um teste liga 16 KiB a `max_payload` | 16.4.3 |
| Tomar a vez do publicador de eventos | Cada papel só usa a [função de trava](modelo-de-dados.md#travas-nomeadas) que lhe cabe; a do publicador é outra família de chaves | Banco | Listar as funções `pg_advisory_*` que cada papel pode executar: só as duas da tabela. Com `core_api` segurando as dele, a fila anda | 13.2.2 |
| Tomar as conexões dos outros papéis com a própria senha, por invasão ou defeito | [Limite de conexões](operacao.md#conexões-com-o-banco-do-core) por papel, que só o superusuário muda | Banco | Com os quatro papéis no máximo, `core_owner` ainda abre 5. Duas cópias de cada processo, com tudo ocupado, respondem 200 em `/readyz` | 2.4.1 |
| Ocupar as conexões do banco parando no pedido de senha | **Risco aceito**, só [percebido](servicos.md#quem-pode-atrasar-a-fila-de-eventos): processos sem conexão nova e evento parado há mais de 60 s | `core-admin`, `make verify` | 100 conexões sem senha bloqueiam todos; [o procedimento](operacao.md#conexões-esgotadas) acha a origem e libera o banco | 2.4.1 |
| Atrasar a fila enchendo-a de eventos | **Risco aceito**, só [percebido](servicos.md#quem-pode-atrasar-a-fila-de-eventos): evento parado há mais de 60 s | `core-admin`, `make verify` | Com 1 milhão de eventos na fila e depois de `ANALYZE`, numerar 500 leva menos de 0,1 s; o alerta dispara; ao fim, tudo está no diário, sem lacuna | 2.4.1 |
| Evento forjado ou apagado | Conferência com o banco, sequência sem lacunas | `audit` | Regra 15 | 16.4.3 |
| Conectar sem credencial | Nada aceita conexão anônima | Banco, broker, provedor | De um container estranho em cada rede: recusado | 13.2.1 |
| Sair de um container invadido para o computador, os bancos do dono ou a internet | [Redes isoladas](servicos.md#saída-de-rede); só o `gate` tem saída, sem segredo e sem interpretar nada | Docker | De dentro de cada container, tentar a internet, um nome externo, o gateway, `host.docker.internal` e portas publicadas por **alvos criados para o teste**: só o `gate` alcança | 13.2.4 |
| Usar o `gate` para passar de uma rede a outra | Só escuta na rede `publish` | `gate` | De `core-db` e `partner`, tentar as três portas dele em cada endereço: nada responde | 13.2.4 |
| Travar uma página ocupando as 64 conexões da porta | **Risco aceito** em uso local, [explicado aqui](servicos.md#quem-pode-travar-uma-página). O `gate` limita a memória e solta quem para | `gate` | 70 conexões por porta que não leem, fechadas pelo próprio programa: o `gate` não cai e volta a atender. Mais que isso, só na [máquina separada](etapas.md#carga-e-ataque-em-máquina-separada). Com uma porta cheia, as outras respondem | 2.4.1 |
| Escutar a rede interna | TLS em todas as conexões | Todos | Conectar sem TLS e com autoridade certificadora errada: recusado | 12.3 |
| Dependência ou imagem adulterada | Versões e resumos fixos, `govulncheck`, `npm audit`, lista de componentes (SBOM) | `make check` | Introduzir uma versão vulnerável conhecida: `make check` falha | 15.1.2, 15.2 |
| Vazar segredo ou dado em log | Lista do que pode ser registrado; erro sem detalhe interno | Todos | Rodar os testes e procurar e-mails, senhas, códigos e tokens nos logs | 16.2.5, 16.5.1 |

## O que ficou de fora da ASVS

| Requisito | Situação | Motivo |
|---|---|---|
| 12.1 e 12.2, TLS com o navegador | Fora | Só 127.0.0.1. Exigiria instalar uma autoridade certificadora na máquina do dono |
| 6.4.3, recuperação de senha | Fora | Não há canal para provar identidade |
| 6.3.8 no cadastro | Fora | Revela e-mail já usado; esconder exige e-mail |
| 6.3.3 para clientes | Em parte | Segundo fator opcional, compensado pelo teto de R$ 1.000,00 por dia. Veja [o que a senha sozinha permite](seguranca.md#o-que-consegue-quem-descobriu-só-a-senha) |
| 7.5.2, ver cada sessão aberta | Em parte | A pessoa encerra todas as outras, sem lista |
| 13.3.1, cofre de segredos | Em parte | Arquivos por container. Um cofre seria mais um serviço para uma máquina só |
| V5 arquivos, V9 tokens autocontidos, V10 OAuth, V17 WebRTC | Não se aplicam | Não existem no sistema |
| Nível 3 | Fora | Exige chave física e módulo de hardware. As exceções adotadas são 2.3.5, segunda pessoa; 7.5.3, nova confirmação; e 4.1.5, mensagem assinada |

A lista completa, requisito a requisito, é um entregável da [etapa 4](etapas.md#etapa-4-provas), quando houver código para apontar.
