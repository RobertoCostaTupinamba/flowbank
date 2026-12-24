# Projeto: FlowBank — Plataforma de transações financeiras

Quero desenvolver uma plataforma de transações financeiras entre usuários, utilizando nossa equipe multiagente e o Superpowers como metodologia de desenvolvimento.

O projeto deverá ser criado do zero, em um ambiente pessoal e isolado.

## Funcionalidades

- Cadastro e autenticação de usuários.
- Criação de carteiras digitais.
- Consulta de saldo disponível.
- Depósitos simulados.
- Transferências entre usuários.
- Histórico e extrato de transações.
- Consulta de status das transações.
- Estorno de transações elegíveis.
- Notificações de transferências.
- Dashboard financeiro.

Todas as operações serão simuladas, sem integração com dinheiro real.

## Stack tecnológica

- Backend: Go (Golang).
- Frontend: React, TypeScript e Tailwind CSS.
- Banco de dados principal: PostgreSQL.
- Docker Compose para ambiente local.

As demais tecnologias, frameworks, mecanismos de mensageria e armazenamento deverão ser avaliados pelo Software Architect, com justificativas técnicas.

## Arquitetura

Delegue ao Software Architect a responsabilidade de projetar uma arquitetura moderna, resiliente, escalável, segura e observável.

Avalie:

- Microsserviços versus monólito modular.
- Clean Architecture e arquitetura hexagonal.
- Domain-Driven Design.
- Comunicação síncrona e assíncrona.
- REST e gRPC.
- Arquitetura orientada a eventos.
- Double-entry ledger (contabilidade de partidas dobradas).
- Transactional Outbox.
- Idempotência.
- Controle de concorrência.
- Consistência transacional e eventual.
- Saga Pattern, quando aplicável.
- Retries, backoff e Dead Letter Queue.
- Reconciliação financeira.
- Auditoria e rastreabilidade.
- Autenticação e autorização.
- Observabilidade com OpenTelemetry, Grafana e Prometheus.

Não adote padrões ou tecnologias apenas por serem populares. Justifique cada decisão e evite complexidade desnecessária.

## Documentação visual obrigatória

Antes de implementar qualquer código, o Software Architect deverá produzir:

1. Diagrama C4 de contexto.
2. Diagrama C4 de containers.
3. Diagrama dos componentes internos.
4. Diagrama de comunicação entre serviços.
5. Diagrama de sequência de uma transferência financeira.
6. Diagrama de sequência de falhas, retries e estornos.
7. Diagrama de estados de uma transação.
8. Diagrama entidade-relacionamento do banco de dados.
9. Diagrama da infraestrutura.
10. Diagrama do fluxo de eventos.

Utilize Mermaid e gere também versões visuais em SVG ou HTML, permitindo que eu visualize a arquitetura sem precisar interpretar o código dos diagramas.

Organize a documentação em docs/architecture e disponibilize um índice navegável.

Registre as principais decisões arquiteturais em ADRs.

## Regras financeiras obrigatórias

- Nunca utilize float para representar valores monetários.
- Garanta que transferências não criem ou destruam saldo indevidamente.
- Impeça saldo negativo não autorizado.
- Garanta que requisições duplicadas não gerem débitos duplicados.
- Trate transferências simultâneas da mesma carteira.
- Preserve a integridade do ledger.
- Garanta rastreabilidade de todas as operações.
- Não altere registros financeiros históricos para realizar estornos.
- Utilize transações compensatórias quando necessário.
- Considere falhas parciais e indisponibilidade de serviços.

## Orquestração dos agentes

### Tech Lead

- Coordenar toda a equipe.
- Utilizar brainstorming e writing-plans.
- Identificar dependências e dividir o projeto em etapas.
- Delegar tarefas aos agentes especializados.
- Criar workers temporários.
- Coordenar implementações paralelas.
- Consolidar os resultados.

### Software Architect

- Projetar a arquitetura.
- Definir domínios e responsabilidades.
- Elaborar diagramas.
- Definir contratos, eventos e modelos de dados.
- Registrar decisões arquiteturais.

### QA Engineer

- Elaborar critérios de aceite.
- Criar testes unitários, integração e E2E.
- Testar transferências simultâneas.
- Testar idempotência e mensagens duplicadas.
- Simular falhas parciais.
- Validar a integridade financeira.
- Executar testes de concorrência e carga.

### Code Reviewer

- Realizar revisão independente.
- Investigar vulnerabilidades.
- Identificar problemas de concorrência.
- Avaliar consistência financeira.
- Verificar contratos e padrões arquiteturais.

### Workers temporários

Crie workers conforme a arquitetura aprovada, atribuindo responsabilidades específicas e utilizando Git Worktrees para isolar implementações independentes.

## Superpowers

Todos os agentes técnicos deverão utilizar as skills aplicáveis:

- using-superpowers
- brainstorming
- writing-plans
- subagent-driven-development
- dispatching-parallel-agents
- using-git-worktrees
- test-driven-development
- systematic-debugging
- requesting-code-review
- verification-before-completion

## Restrições

- Não acesse projetos corporativos.
- Não utilize dados financeiros reais.
- Não utilize serviços pagos.
- Não crie cards reais no Jira.
- Não faça push ou deploy externo.
- Não simule a participação de outros agentes.
- Utilize reasoning proporcional à complexidade.
- Informe limitações de ferramentas e delegação.

## Entregáveis

- Documentação arquitetural completa.
- Diagramas visuais.
- ADRs.
- Plano de implementação.
- Código-fonte.
- Testes automatizados.
- Docker Compose.
- Documentação das APIs.
- README com instruções de execução.
- Relatório de segurança e consistência financeira.
- Relatório de colaboração entre agentes.

## Primeira etapa

Acione o Software Architect para realizar o brainstorming e projetar a arquitetura.

Apresente alternativas arquiteturais, diagramas, tecnologias recomendadas, vantagens, desvantagens e justificativas.

Aguarde minha aprovação da arquitetura antes de iniciar a implementação.

Responda sempre em português brasileiro.
