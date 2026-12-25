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

Todas as transações, concluídas ou rejeitadas; mudanças de depósito e de pedido de estorno; aprovações; atos de administrador com motivo; alertas concluídos; e acessos: entradas, falhas, trocas de credencial, carteiras criadas, consultas de administrador a clientes. O [esquema dos eventos](contracts/events.schema.json) lista tudo.

Não recebe e-mail, nome, senha, código nem texto livre de cliente. Os ids permitem achar a pessoa no core.

### Como funciona

1. O core numera os eventos sem lacunas (`seq`) e os publica em ordem.
2. O `audit` grava cada um em `journal`, no texto exato recebido. Cada linha leva o hash da anterior: mudar uma quebra todas as seguintes.
3. A cada minuto, ou a cada 1000 linhas, assina com Ed25519 a posição e o hash da última e a hora. Essa **prova** vai para o core, que a guarda. Sem eventos novos a posição se repete e a hora não: um sistema ocioso continua provando que a auditoria está viva.
4. A cada 5 minutos compara o core e o provedor com o diário, pelas [conferências](regras-financeiras.md#reconciliação).

Cada lado guarda a prova do outro: o `audit` tem os fatos do core; o core tem as assinaturas do `audit`.

### Os bytes exatos

Definidos só aqui. `\n` é uma quebra de linha.

| O quê | Conta |
|---|---|
| Hash de uma linha | SHA-256 de: os 32 bytes do hash anterior (zeros na primeira); o texto `<position>\n<event_id>\n`; o corpo, como foi recebido |
| Prova | Ed25519 sobre o texto `flowbank-audit-v1\n<position>\n<hash em hexadecimal minúsculo>\n<signed_at>`, com `signed_at` em UTC e seis casas, como `2026-12-24T18:00:00.000000Z` |

O `event_id` de uma mensagem ilegível é `stream:` seguido da posição dela no broker.

Exemplo para testar uma implementação. Primeira linha do diário, `event_id` `019b5170-0a00-7000-8000-00000000000a`, corpo `{"exemplo":true}`, assinada às 18:00:00 do instante acima com a chave cuja semente são os bytes de `01` a `20` em hexadecimal:

```
hash        491df94a0675fd84ca4f40f991149e126f1dd0ccf325a51437763a99c1263272
chave       79b5562e8fe654f94078b112e8a98ba7901f853ae695bed7e0e3910bad049664  (pública)
assinatura  7iZS6hov9/TomfOszNWm/zY2xaeIuCOABb4VvxAWMP481wmyEYYzACCkMcsmtwIRV/eF5nvy9pjVU2ehPeNdBQ==
```

### Como adulteração e omissão aparecem

Vale para o que **já foi publicado**. Antes disso, veja [a janela sem auditoria](#a-janela-sem-auditoria).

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

**O que não aparece:**

- **Uma mentira contada desde o início.** Se o `core-api` invadido transferir em nome de Ana, a auditoria registra fielmente "Ana transferiu".
- **Mudança direta do dono do banco no que a comparação não cobre:** o limite de uma pessoa, atos de administrador, aprovações e a situação de depósitos e pedidos. A comparação cobre transações, saldos e provas. O diário guarda o que foi decidido, então `audit show <id>` mostra a diferença a quem procurar, mas ninguém é avisado.

### A janela sem auditoria

Um fato só fica protegido depois que o evento dele chega ao diário. Com tudo de pé leva cerca de um segundo. **Com o `core-worker`, o NATS ou o `audit` parado, dura enquanto a parada durar, o que pode ser horas.** Nesse tempo, o dono do banco do core pode apagar uma transação inteira, com lançamentos e evento, e ninguém percebe depois: nem a reconciliação nem a auditoria. E há efeito, porque a pessoa já recebeu a confirmação e o dinheiro já podia ter sido usado. Por isso atraso de publicação é tratado como falha a corrigir logo, com alerta em 60 segundos, e aparece em `make verify`.

### Atraso ou divergência

| Achado | O que é | Resultado do comando |
|---|---|---|
| Transação no banco, com evento de até 60 segundos ainda não publicado ou não lido | A caminho | 0 |
| O mesmo, há mais de 60 segundos | O `core-worker`, o NATS ou o `audit` parou | 3, atraso |
| Cobrança paga há até 30 minutos, depósito em aberto | A caminho: 30 minutos é mais que o maior intervalo entre consultas ao provedor, 10 | 0 |
| Cobrança paga há mais de 30 minutos, depósito em aberto | O `core-worker` está parado ou com erro | 3, atraso |
| Depósito em análise ou encerrado por um administrador | Esperado; tem métrica própria | 0 |
| Falta, sobra, campo diferente, saldo diferente, lacuna abaixo do último número lido, prova que não confere | **Divergência** | 1 |
| Crédito sem cobrança paga, ou cobrança paga sem pedido | **Divergência** | 1 |

Só divergência é gravada em `findings` e tratada como possível invasão. Nenhum achado para processo nenhum: [o que fazer](operacao.md#quando-algo-dá-errado) é decisão de pessoa.

### Se a auditoria estiver fora do ar

As operações continuam. Bloqueá-las daria a quem derrubasse a auditoria o poder de parar o FlowBank. Os eventos esperam no banco e no broker, sem prazo, e entram na ordem quando ela volta. Atraso acima de 5 minutos dispara alerta e aparece na tela do administrador. Enquanto durar, vale a [janela sem auditoria](#a-janela-sem-auditoria) para o que ainda não foi publicado, e o que já está no broker só é conferido na volta.

### Quem lê

O operador, no terminal: `flowbank audit verify`, `audit compare` e `audit show <id>`. Os números vão para o Grafana, que é opcional. **Sem ele, ninguém é avisado sozinho:** o aviso mínimo é rodar [`make verify`](operacao.md#conferir-sem-o-grafana), um comando com código de saída. A tela do administrador mostra só o atraso e a hora da última prova, porque quem é auditado não deve ser o intermediário da auditoria.

## Operações suspeitas

**As regras alertam depois; nunca bloqueiam.** O que precisa ser impedido antes (limite, bloqueio, código, saldo) está no core e não depende do `risk`. Assim, um erro na detecção gera um alerta a mais, nunca dinheiro parado.

| Regra | Dispara quando | Suspeita |
|---|---|---|
| `many_transfers` | 11 ou mais transferências da mesma pessoa em 5 minutos | Automação ou conta tomada |
| `pass_through` | Nos 10 minutos depois de uma entrada de R$ 500,00 ou mais, sai 80% dela ou mais | Conta de passagem |
| `below_threshold` | 3 ou mais transferências de R$ 800,00 a R$ 1.000,00 em 24 horas | Fracionar para fugir do código |
| `new_recipient_high_value` | R$ 2.000,00 ou mais para alguém a quem nunca enviou, até 24 horas depois de trocar a senha | Conta tomada |
| `many_rejections` | 5 ou mais recusas em 10 minutos, somando limite, bloqueio, saldo e código errado | Tentativa e erro |
| `admin_browsing` | Um administrador faz 31 consultas a clientes, ou aprova 11 estornos, em 1 hora | Abuso interno |

**Janelas e fronteiras.** A janela termina em cada fato e olha para trás: inclui quem aconteceu exatamente no fim, exclui quem aconteceu exatamente no começo. Os valores da tabela disparam; um a menos, ou um centavo a menos, não. Ao chegar um fato atrasado, o `risk` refaz as janelas que ele alcança, a dele e as dos fatos seguintes. Só `new_recipient_high_value` pode, com eventos fora de ordem, disparar por um envio anterior que ainda não chegou: um alerta a mais, nunca a menos.

Os valores são configuração do serviço. São um ponto de partida, sem dados reais que os justifiquem.

**Quem trata.** O alerta aparece para os administradores, que concluem como procedente ou não, com texto obrigatório. Bloquear a carteira é um ato à parte, decidido por uma pessoa. Um administrador não conclui alerta sobre si mesmo. O cliente não é avisado de que há um alerta.

**Por que a detecção não derruba as transferências.** O `risk` lê do broker, depois do COMMIT. Não há chamada do core para ele, nem espera, nem trava em comum. Se parar por horas, lê o que faltou ao voltar. Se perder o arquivo, recusa-se a recomeçar pela metade, e o operador [manda reler tudo](operacao.md#refazer-o-risk).

**Repetição, atraso e reprocessamento.** Cada evento conta uma vez, pelo id. As janelas usam a hora do fato, não a da chegada. **Há no máximo um alerta por regra, pessoa e dia**, o dia em America/Sao_Paulo do fato que completou a condição, e o id dele é um UUID v5 desses três valores. Reler tudo, em qualquer ordem, produz os mesmos ids, e o core ignora os que já tem. Uma segunda rajada no mesmo dia não cria outro alerta. O alerta leva até 100 transações, as mais recentes da janela que o disparou; as demais estão no histórico da pessoa. Uma regra nova pode ser testada sobre todo o passado em um arquivo separado, sem publicar.

**Mensagem que o `risk` não consegue processar** fica em `dead_messages`, no arquivo dele, com métrica própria. O core não a enxerga.
