# Suposições, riscos e perguntas

## O que o dono já respondeu

O adendo respondeu às três perguntas da primeira proposta: praticar sistemas distribuídos **é** um objetivo; há administradores, e o estorno passa por aprovação; tudo roda **só** nesta máquina.

## Perguntas respondidas pelo dono

Em 24/12/2026 o dono aprovou a arquitetura com o padrão das três e com os [valores do índice](index.md#valores-aprovados).

| # | Pergunta | Resposta aprovada | Se um dia mudar |
|---|---|---|---|
| 1 | O serviço `risk` entra? É o único que existe por prática, e não por exigência | Entra | Suas regras viram um módulo do `core-worker`. Um container e uma frente a menos; nenhum evento muda |
| 2 | Um administrador pode tirar dinheiro de quem recebeu sem ouvir essa pessoa? | Pode, com o recebedor avisado e duas pessoas acima de R$ 1.000,00 | Entra uma resposta do recebedor no pedido: uma coluna, uma rota, uma tela e um prazo. Muda antes de congelar o contrato |
| 3 | O segundo fator deve ser obrigatório também para clientes? | Opcional. Quem não liga movimenta até R$ 1.000,00 por dia, e quem liga ou troca continua nesse teto por 24 horas. **O risco aceito:** quem descobrir a senha de um cliente sem segundo fator entra, movimenta até esse valor por dia, pode ligar o próprio segundo fator e deixar o dono da conta para fora; depois de 24 horas, chega ao limite diário. [Detalhes](seguranca.md#o-que-consegue-quem-descobriu-só-a-senha) | Obrigatório: a senha sozinha deixa de abrir qualquer conta. O cadastro ganha um passo e pede um aplicativo no celular, e quem perder aparelho e códigos depende de dois administradores. O teto deixa de existir, menos nas 24 horas depois de uma troca |

## Suposições

Mudar qualquer uma destas é barato e não altera a estrutura.

- **Valores:** limite de R$ 5.000,00 por pessoa por dia; código acima de R$ 1.000,00 no dia; duas aprovações de estorno acima de R$ 1.000,00; depósito de até R$ 10.000,00 por pessoa por dia.
- **Prazos:** 90 dias para pedir estorno, 7 para decidir, 24 horas para a segunda pessoa confirmar, 24 horas de teto depois de ligar ou trocar o segundo fator, 24 horas para pagar uma cobrança.
- **Depósito pedido e não pago gasta o teto do dia.** Devolvê-lo permitiria passar do teto, porque um pagamento pode ser avisado depois da recusa.
- "Limite de movimentação" é o que **sai** para outras pessoas. É uma interpretação do pedido. Depósito tem teto próprio e estorno não conta.
- O bloqueio é por carteira, não por pessoa. O cliente não bloqueia a própria carteira.
- Só real, sem conversão. O cliente cria quantas carteiras quiser; o cadastro não cria nenhuma. Carteiras não podem ser renomeadas nem excluídas, e repetir uma criação sem resposta pode gerar duas.
- O destino de uma transferência é informado pelo id da carteira, e a tela mostra o nome do dono antes de confirmar.
- **O histórico não filtra por período, e o extrato não mostra saldo inicial e final.** O pedido não os menciona. Se fizer falta, é um acréscimo pequeno.
- As regras de suspeita alertam e nunca bloqueiam, no máximo uma vez por regra, pessoa e dia. Seus valores não têm dado real que os justifique.
- **Alertas automáticos dependem da observabilidade, que é opcional.** Sem ela, o aviso é rodar `make verify`.
- Administradores nascem só no terminal, e são necessários dois.
- Dias são contados em America/Sao_Paulo. Interface só em português. Avisos só dentro da aplicação.
- **Meta de carga:** a [aprovada](etapas.md#meta-de-carga) mede esta máquina, não produção.

### O que é rastreável

| O quê | Onde fica | Quando está disponível |
|---|---|---|
| Toda transação, concluída ou rejeitada; depósitos, estornos, atos de administrador com motivo | Banco do core **e** diário da auditoria | Sempre |
| Entradas, falhas de login, trocas de senha e segundo fator, criação de carteira, consultas de administrador a clientes | Evento no core **e** diário da auditoria | Sempre |
| Pedidos recusados antes de gravar, como formato inválido | Log do container | Até 30 MB por container, ou até ele ser removido |
| Caminho da requisição passo a passo e métricas | Observabilidade | Só do período em que ela esteve ligada |

`docker compose down -v` apaga tudo, inclusive a auditoria.

## Riscos

| Risco | Efeito | Como tratamos |
|---|---|---|
| Publicação de eventos parada por horas | Nesse período, uma adulteração pelo dono do banco não deixa rastro | [Declarado](auditoria-e-risco.md#a-janela-sem-auditoria); alerta em 60 s, ou `make verify` |
| Mais peças que o uso exige | Mais o que manter, configurar e quebrar | É o objetivo de prática. O dinheiro não depende de nenhuma delas: com tudo fora, menos o core, transferências funcionam |
| Muita regra em gatilhos do banco | Quem lê só o Go não vê parte do comportamento | [ADR 003](adr/003-ledger.md), comentários no esquema e testes que atacam o banco direto |
| Um só publicador de eventos | Uma mensagem que não se consegue publicar para a fila de todas | Preferível a uma lacuna. O banco [recusa a que não sairia](contratos-eventos.md#publicação). Alerta em 60 s, e [o que fazer](operacao.md#fila-de-eventos-parada) |
| Um processo invadido enche a fila de eventos | Auditoria e `risk` atrasados | Aceito e [percebido](servicos.md#quem-pode-atrasar-a-fila-de-eventos). Nada se perde |
| Um processo invadido ocupa o banco com conexões sem senha | O core sem novas conexões enquanto durar | Aceito e [percebido](servicos.md#quem-pode-atrasar-a-fila-de-eventos). O limite por papel não alcança quem não entrou; o remédio é [parar o processo suspeito](operacao.md#conexões-esgotadas) |
| Todos os depósitos travam a mesma conta | Depósitos passam um por vez | Medidos cerca de 1000 por segundo |
| Uma carteira muito movimentada | Suas operações formam fila e podem receber 503 | Repetir é seguro; os [limites de tempo](regras-financeiras.md#limites-de-tempo) contêm a espera |
| Um só administrador disponível | Estornos altos, desbloqueios e aumentos de limite param | Criar três. É o preço da segunda pessoa |
| O `gate` ou a observabilidade é invadido | Alcança a internet e as portas do computador, inclusive as dos bancos do dono | Aceito. São os únicos com [saída de rede](servicos.md#saída-de-rede), e a observabilidade é opcional |
| Um programa neste computador ocupa as 64 conexões de uma porta | Aquela página trava para os outros enquanto durar | Aceito em [uso local](servicos.md#quem-pode-travar-uma-página). As outras portas continuam, e o dinheiro não é afetado |
| Memória dividida com outros containers do dono | Disputa | Limites por container e medição na etapa 0 |
| Diário e eventos crescem sem fim | Conferências mais lentas, disco | Aceitável por milhões de linhas. Depois, conferir por período |
| Etapa 0 grande e feita por um só | Atrasa todas as frentes | É o preço de não haver arquivo disputado |
| Bibliotecas presas ao TypeScript 5 | Versão antiga no frontend | Subir quando `openapi-typescript` aceitar |
| Sem backup | `down -v` apaga tudo | Aceito, por ser simulação |
