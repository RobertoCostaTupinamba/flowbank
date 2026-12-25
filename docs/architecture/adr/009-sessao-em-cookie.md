# ADR 009: Sessão no banco, em cookie HttpOnly

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** agora há duas aplicações, dois tipos de pessoa e sessão em dois estágios. O segundo fator está no [ADR 018](018-segundo-fator-e-administradores.md).

**Contexto.** Os usuários são navegadores, cada aplicação na mesma origem da sua API.

**Decisão.** Token aleatório em cookie `HttpOnly` e `SameSite=Strict`, com o SHA-256 gravado em `sessions`. Cliente: 30 minutos parada, 12 horas no total. Administrador: 15 minutos e 8 horas. Cookies, endereços e linhas do banco são separados. O token muda ao completar o login e a cada nova confirmação. Consulta automática não conta como uso: a tela [para de consultar](../seguranca.md#sessão-parada) depois de 5 minutos sem interação. Um segundo cookie, assinado e preso à conta, diz só que ela [já entrou neste navegador](../seguranca.md#navegador-conhecido) e a isenta do limite de falhas de login por IP; não dispensa senha nem código.

**Alternativas.** Limite de login por IP sem exceção: uma pessoa impediria o login de todas, que aqui podem ter o mesmo endereço. Nenhum limite por IP: uma senha comum seria testada em mil contas em segundos. Guardar os navegadores em uma tabela: uma linha por aparelho para algo que uma assinatura resolve. JWT: evitaria uma consulta por requisição, mas não se cancela antes de vencer sem criar uma lista no banco, o que anula a vantagem. Provedor de identidade como Keycloak: mais um serviço para dois tipos de conta. Serviço próprio de identidade: discutido em [alternativas](../alternativas.md#o-que-ficou-de-fora-e-por-quê).

**Consequências.** Sair vale na hora. Durante um ataque a muitas contas, só quem entra por um navegador novo espera. Cada requisição faz uma consulta por chave primária. Um aplicativo móvel no futuro precisaria de outro meio de envio do token.
