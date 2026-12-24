# Auditoria independente e operações suspeitas

## Auditoria

### Independente de quem

| Independente de | Porque |
|---|---|
| Aplicação do core e seus defeitos | Outro processo e outro código. O evento nasce no banco do core, por gatilho, não no código que pode esquecê-lo |
| Dono do banco do core | O diário está em outro PostgreSQL, com outra senha e outro dono |
| Administradores do FlowBank | Nenhuma tela ou rota deles alcança o diário |
| Provedor | A auditoria lê as cobranças e compara |

**Não é independente** de quem controla a máquina, que alcança todos os containers e segredos. Em um ambiente real, a auditoria ficaria com outra equipe, em outra conta.

### O que registra

Todas as transações, concluídas ou rejeitadas; mudanças de depósito e de pedido de estorno; aprovações; atos de administrador com motivo; alertas concluídos; e acessos: entradas, falhas, trocas de credencial, consultas de administrador a clientes. O [esquema dos eventos](contracts/events.schema.json) lista tudo.

Não recebe e-mail, nome, senha, código nem texto livre de cliente. Os ids permitem achar a pessoa no core.

### Como funciona

1. O core numera os eventos sem lacunas (`seq`) e os publica em ordem.
2. O `audit` grava cada um em `journal`, no texto exato recebido. Cada linha leva o hash da anterior: mudar uma quebra todas as seguintes.
3. A cada minuto, ou a cada 1000 linhas, assina com Ed25519 a posição e o hash da última. Essa **prova** vai para o core, que a guarda.
4. A cada 5 minutos compara o core e o provedor com o diário, pelas [conferências](regras-financeiras.md#reconciliação).

Cada lado guarda a prova do outro: o `audit` tem os fatos do core; o core tem as assinaturas do `audit`.

### Como adulteração e omissão aparecem

| O que alguém faz | Quem percebe | Como |
|---|---|---|
| Apaga uma transferência inteira e ajusta os saldos no core | `audit` | Está no diário e não está no banco |
| Muda valor, autor ou destino de uma transação | `audit` | Campos diferentes |
| Muda um saldo | Reconciliação do core e `audit` | Soma diferente |
| Grava uma transação sem evento | Reconciliação do core e `audit` | Está no banco e não está no diário |
| Impede a publicação ou apaga eventos no broker | `audit` | Lacuna em `seq` ou falta em relação ao banco |
| Publica um evento falso | `audit` | Está no diário e não está no banco |
| Altera o diário | `flowbank audit verify` | Hash quebrado |
| Altera o diário e refaz todos os hashes | `flowbank audit verify` | Contradiz as provas que o core guardou |
| Apaga as provas no core | `flowbank audit verify` | O `audit` tem as assinaturas que emitiu |

**O que não aparece:** uma mentira contada desde o início. Se o `core-api` invadido transferir em nome de Ana, a auditoria registra fielmente "Ana transferiu". E quem apagar uma transação antes de o evento sair, em cerca de um segundo, não deixa rastro, mas também não deixa efeito.

### Se a auditoria estiver fora do ar

As operações continuam. Bloqueá-las daria a quem derrubasse a auditoria o poder de parar o FlowBank. Os eventos esperam no banco e no broker, sem prazo, e entram na ordem quando ela volta. Atraso acima de 5 minutos dispara alerta e aparece na tela do administrador. Enquanto durar, uma adulteração só será percebida depois; por isso o atraso é tratado como incidente, não como manutenção.

### Quem lê

O operador, no terminal: `flowbank audit verify`, `audit compare` e `audit show <id>`. Os números vão para o Grafana. A tela do administrador mostra só o atraso e a hora da última prova, porque quem é auditado não deve ser o intermediário da auditoria.

## Operações suspeitas

**As regras alertam depois; nunca bloqueiam.** O que precisa ser impedido antes (limite, bloqueio, código, saldo) está no core e não depende do `risk`. Assim, um erro na detecção gera um alerta a mais, nunca dinheiro parado.

| Regra | Dispara quando | Suspeita |
|---|---|---|
| `many_transfers` | Mais de 10 transferências da mesma pessoa em 5 minutos | Automação ou conta tomada |
| `pass_through` | 80% ou mais do que entrou sai em até 10 minutos, a partir de R$ 500,00 | Conta de passagem |
| `below_threshold` | 3 ou mais transferências em 24 horas entre R$ 800,00 e R$ 1.000,00, ou total do dia nessa faixa por 3 dias seguidos | Fracionar para fugir do código |
| `new_recipient_high_value` | R$ 2.000,00 ou mais para alguém a quem nunca enviou, até 24 horas depois de trocar senha ou segundo fator | Conta tomada |
| `many_rejections` | 5 ou mais recusas de limite, bloqueio, saldo ou código em 10 minutos | Tentativa e erro |
| `admin_browsing` | Um administrador consulta mais de 30 clientes ou aprova mais de 10 estornos em 1 hora | Abuso interno |

Os valores são configuração do serviço. São um ponto de partida, sem dados reais que os justifiquem.

**Quem trata.** O alerta aparece para os administradores, que concluem como procedente ou não, com texto obrigatório. Bloquear a carteira é um ato à parte, decidido por uma pessoa. Um administrador não conclui alerta sobre si mesmo. O cliente não é avisado de que há um alerta.

**Por que a detecção não derruba as transferências.** O `risk` lê do broker, depois do COMMIT. Não há chamada do core para ele, nem espera, nem trava em comum. Se parar por horas, relê tudo ao voltar. Se perder o arquivo, refaz desde o primeiro evento.

**Repetição, atraso e reprocessamento.** Cada evento conta uma vez, pelo id. As janelas usam a hora do fato, não a da chegada. O id do alerta é calculado a partir da regra, da pessoa e do início da janela: reler produz os mesmos ids, e o core ignora os que já tem. Uma regra nova pode ser testada sobre todo o passado em um arquivo separado, sem publicar.
