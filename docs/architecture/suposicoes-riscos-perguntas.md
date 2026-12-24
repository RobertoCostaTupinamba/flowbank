# Suposições, riscos e perguntas

## Perguntas que mudam a arquitetura

Só o dono pode responder. Sem resposta, vale o padrão.

| # | Pergunta | Padrão adotado | Se a resposta for outra |
|---|---|---|---|
| 1 | Praticar microsserviços é um objetivo em si? | Não. O objetivo é uma plataforma correta e simples de operar | Opção D: `notifications` vira um serviço com banco próprio e NATS. O ledger não se divide |
| 2 | Quem pode pedir o estorno: quem recebeu, quem enviou ou um operador? | Quem recebeu, na hora e sem aprovação | Quem enviou: surge um pedido que o outro lado aceita, com estado pendente e novas telas. Operador: surgem papéis de acesso e uma área administrativa |
| 3 | O FlowBank vai rodar fora da sua máquina algum dia? | Não | Entram TLS, gestão de segredos, backup, limite de tentativas compartilhado e observabilidade de produção |

## Suposições

Mudar qualquer uma destas é barato e não altera a estrutura.

- Só real, sem conversão. Operações de R$ 0,01 a R$ 1.000.000,00.
- Estorno em até 90 dias e sempre integral.
- O usuário cria as próprias carteiras, quantas quiser. O cadastro não cria nenhuma.
- O destino de uma transferência é informado pelo id da carteira, e a tela mostra o nome do dono antes de confirmar.
- Transferir entre carteiras próprias é permitido e não gera aviso.
- Depósito simulado não tem limite diário e não pode ser estornado.
- Avisos aparecem só dentro da aplicação.
- Dias são contados em America/Sao_Paulo.
- Interface só em português.
- Não há área administrativa. O operador usa Grafana e terminal.
- **O histórico não filtra por período, e o extrato não mostra saldo inicial e final.** O pedido não os menciona. O extrato aceita datas e mostra o saldo após cada linha. Se fizer falta, é um acréscimo pequeno.
- Se a resposta da criação de uma carteira se perder, repetir pode criar duas. Carteiras não podem ser renomeadas nem excluídas nesta versão.
- **Meta de carga:** a [proposta](etapas.md#meta-de-carga) depende da sua confirmação.

### O que é rastreável

| O quê | Onde fica | Quando está disponível |
|---|---|---|
| Depósito, transferência e estorno, concluídos ou rejeitados por saldo: quem, quando, valor, chave e `trace_id` | Banco | Sempre, e não pode ser alterado pela aplicação |
| Data de criação de cada conta e carteira | Banco | Sempre |
| Entradas, saídas, falhas de login e pedidos recusados antes de gravar | Log do container | Até o container ser removido, por exemplo com `docker compose down` |
| Caminho da requisição passo a passo e métricas | Observabilidade | Só do período em que ela esteve ligada |

Não há tabela de auditoria para acessos. Se você precisar provar quem entrou e quando, isso muda.

## Riscos

| Risco | Efeito | Como tratamos |
|---|---|---|
| Parte da regra vive em gatilhos do banco | Quem lê só o Go não vê a atualização do saldo | Comentário em `ledger.Post`, [ADR 003](adr/003-ledger.md) e testes que atacam o banco direto |
| Todos os depósitos travam a mesma conta do sistema | Depósitos passam um por vez | Medidos cerca de 1000 por segundo em teste local, muito acima do uso. Se faltar, dividir a conta em várias |
| Uma carteira muito movimentada | Suas operações formam fila e podem receber 503. Outros usuários podem esperar até 2 s por uma conexão | Repetir com a mesma chave é seguro. [Limites de tempo](regras-financeiras.md#limites-de-tempo) impedem que a espera se acumule |
| O dono das tabelas pode alterar o histórico | Uma alteração coerente não é detectada | O sistema não usa esse papel para atender; [limites conhecidos](regras-financeiras.md#as-dez-regras-obrigatórias) |
| Reconciliação lê o histórico inteiro | Fica mais lenta com o tempo | 0,6 s com 200 mil transações. Acima de alguns milhões, conferir por período |
| Módulos compartilham o banco | Acoplamento silencioso por `JOIN` | Escrita só nas próprias tabelas; `JOIN` externo concentrado em `reporting` e `notifications` |
| Bibliotecas presas ao TypeScript 5 | Versão antiga no frontend | Subir quando `openapi-typescript` aceitar. O contrato não muda |
| Etapa 0 grande e feita por um só | Atrasa todas as frentes | É o preço de não haver arquivo disputado. Revisar antes de abrir a etapa 1 |
| Sem backup | `docker compose down -v` apaga tudo | Aceito, por ser simulação. Avisado no README |
