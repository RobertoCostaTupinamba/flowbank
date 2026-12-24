# Adendo aos requisitos: laboratório de segurança

Pedido do dono em 24/12/2026, na íntegra. Prevalece sobre `requirements.md` onde houver diferença.

---

Revise a proposta arquitetural do FlowBank considerando um objetivo adicional: utilizar o projeto como laboratório de segurança de aplicações financeiras e sistemas distribuídos.

Quero avaliar a capacidade da equipe de desenvolver um sistema seguro e, posteriormente, submeter a implementação a uma avaliação independente de segurança.

Amplie os requisitos para considerar:

- Usuários comuns e administradores.
- Limites diários de movimentação.
- Bloqueio e desbloqueio de carteiras.
- Depósitos simulados com origem controlada.
- Provedor de pagamentos fictício com webhooks.
- Solicitações e aprovações de estorno.
- Autenticação de dois fatores.
- Auditoria independente.
- Detecção de operações financeiras suspeitas.

Reavalie a escolha entre monólito modular e microsserviços, considerando que praticar sistemas distribuídos também é um objetivo do projeto.

Preserve a integridade transacional do ledger e justifique a necessidade de cada serviço adicional.

Atualize os diagramas, ADRs, contratos, modelo de dados e plano de implementação.

Desenvolva o sistema seguindo boas práticas. Não introduza vulnerabilidades intencionais.

Após a implementação, preserve uma versão de referência para uma futura avaliação independente de segurança, exclusivamente em ambiente local, com dados fictícios.

A avaliação será realizada por outro agente, sem participação prévia no desenvolvimento.

Utilize Superpowers e delegue a revisão arquitetural ao Software Architect.

Apresente a nova proposta visual e aguarde minha aprovação.
