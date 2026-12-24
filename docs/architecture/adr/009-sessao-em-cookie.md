# ADR 009: Sessão no banco, em cookie HttpOnly

**Situação:** proposta, aguarda o dono

**Contexto.** Há um só cliente, um navegador, na mesma origem da API.

**Decisão.** Token aleatório em cookie `HttpOnly` e `SameSite=Strict`, com o SHA-256 gravado em `sessions`. Validade de 12 horas.

**Alternativas.** JWT: evitaria uma consulta por requisição, mas não se cancela antes de vencer sem criar uma lista no banco, o que anula a vantagem. Provedor de identidade como Keycloak: mais um serviço para e-mail e senha.

**Consequências.** Sair vale na hora. Cada requisição faz uma consulta por chave primária. Um aplicativo móvel no futuro precisaria de outro meio de envio do token.
