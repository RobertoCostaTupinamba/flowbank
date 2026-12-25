# ADR 002: Dinheiro em centavos inteiros, só em real

**Situação:** aprovada pelo dono em 24/12/2026. **Revista com o adendo:** vale também para o provedor, a auditoria e o risco.

**Contexto.** Float é proibido. O valor atravessa PostgreSQL, Go, JSON e JavaScript.

**Decisão.** Inteiro em centavos em todo lugar, inclusive entre serviços: `BIGINT` no PostgreSQL, `INTEGER` em tabela `STRICT` no SQLite, `int64`, número inteiro no JSON. Saldo limitado a 2^53 − 1, para o JavaScript nunca perder precisão. Não há campo de moeda.

**Alternativas.** `NUMERIC`: exato no banco, mas exigiria uma biblioteca decimal em Go e texto no JSON. Valor como texto no JSON: seguro, mas obriga conversão em todo uso, e o limite já elimina o risco. Coluna de moeda: não há segunda moeda.

**Consequências.** Não existe arredondamento, porque nada divide valores. Taxa, juros ou câmbio exigirão novo ADR.
