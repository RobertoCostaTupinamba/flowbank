# ADR 009: Sessão no banco, em cookie HttpOnly

**Situação:** proposta, aguarda o dono. **Revista com o adendo:** agora há duas aplicações, dois tipos de pessoa e sessão em dois estágios. O segundo fator está no [ADR 018](018-segundo-fator-e-administradores.md).

**Contexto.** Os usuários são navegadores, cada aplicação na mesma origem da sua API.

**Decisão.** Token aleatório em cookie `HttpOnly` e `SameSite=Strict`, com o SHA-256 gravado em `sessions`. Cliente: 30 minutos parada, 12 horas no total. Administrador: 15 minutos e 8 horas. Cookies, endereços e linhas do banco são separados. O token muda ao completar o login e a cada nova confirmação.

**Alternativas.** JWT: evitaria uma consulta por requisição, mas não se cancela antes de vencer sem criar uma lista no banco, o que anula a vantagem. Provedor de identidade como Keycloak: mais um serviço para dois tipos de conta. Serviço próprio de identidade: discutido em [alternativas](../alternativas.md#o-que-ficou-de-fora-e-por-quê).

**Consequências.** Sair vale na hora. Cada requisição faz uma consulta por chave primária. Um aplicativo móvel no futuro precisaria de outro meio de envio do token.
