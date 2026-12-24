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

## Riscos

| Risco | Efeito | Como tratamos |
|---|---|---|
| Parte da regra vive em gatilhos do banco | Quem lê só o Go não vê a atualização do saldo | Comentário em `ledger.Post`, [ADR 003](adr/003-ledger.md) e testes que atacam o banco direto |
| Todos os depósitos travam a mesma conta do sistema | Depósitos passam um por vez | Medidos cerca de 1000 por segundo em teste local, muito acima do uso. Se faltar, dividir a conta em várias |
| Uma carteira muito movimentada | Suas operações formam fila; após 3 s, 503 | Repetir com a mesma chave é seguro |
| Reconciliação lê o histórico inteiro | Fica mais lenta com o tempo | 0,6 s com 200 mil transações. Acima de alguns milhões, conferir por período |
| Módulos compartilham o banco | Acoplamento silencioso por `JOIN` | Escrita só nas próprias tabelas; `JOIN` externo concentrado em `reporting` e `notifications` |
| Bibliotecas presas ao TypeScript 5 | Versão antiga no frontend | Subir quando `openapi-typescript` aceitar. O contrato não muda |
| Etapa 0 grande e feita por um só | Atrasa todas as frentes | É o preço de não haver arquivo disputado. Revisar antes de abrir a etapa 1 |
| Sem backup | `docker compose down -v` apaga tudo | Aceito, por ser simulação. Avisado no README |
