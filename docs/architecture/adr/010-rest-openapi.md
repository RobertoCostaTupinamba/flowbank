# ADR 010: REST com o contrato escrito antes do código

**Situação:** proposta, aguarda o dono

**Contexto.** Frontend, backend e testes serão feitos ao mesmo tempo, por workers que não conversam entre si.

**Decisão.** `openapi.yaml` é a fonte. Dele saem os tipos e a interface em Go e os tipos em TypeScript. OpenAPI 3.0.3, que os dois geradores suportam há mais tempo que a 3.1.

**Alternativas.** gRPC: precisaria de um tradutor para o navegador e não há chamada entre serviços. GraphQL: útil para muitos clientes com necessidades diferentes; aqui há um. Contrato gerado do código: chegaria depois de quem precisa dele.

**Consequências.** Divergência vira erro de compilação. Mudar o contrato passa pelo Tech Lead e afeta todas as frentes.
