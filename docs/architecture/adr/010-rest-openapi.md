# ADR 010: REST com o contrato escrito antes do código

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** são três contratos, um por público.

**Contexto.** Frontend, backend e testes serão feitos ao mesmo tempo, por workers que não conversam entre si.

**Decisão.** Um arquivo para o cliente, um para o administrador e um para o provedor são a fonte. Deles saem os tipos e a interface em Go e os tipos em TypeScript. OpenAPI 3.0.3, que os dois geradores suportam há mais tempo que a 3.1.

**Alternativas.** gRPC: precisaria de um tradutor para o navegador, e a única chamada entre serviços é ao provedor, que imita um terceiro. GraphQL: útil para muitos clientes com necessidades diferentes; aqui há um. Contrato gerado do código: chegaria depois de quem precisa dele.

**Consequências.** Divergência vira erro de compilação. Mudar o contrato passa pelo Tech Lead e afeta todas as frentes.
