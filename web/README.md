# Frontend do FlowBank

Três pacotes: `app` (cliente, porta 5173), `admin` (administrador, porta 5174) e `shared`.

```sh
npm ci
npm run dev:app      # ou dev:admin; o MSW responde no lugar do backend
VITE_MOCKS=off npm run dev:app   # repassa /v1 para 127.0.0.1:18080 (admin: 18081)
npm run generate     # tipos a partir de ../api/*.openapi.yaml
npm run check        # tipos, lint, testes, build (com conferência de CSP) e npm audit
```

## Para as frentes

- Cada frente edita só as suas pastas em `src/features/`: telas e dados fictícios (`mocks.ts`).
  Rotas e agregação dos mocks já estão prontas.
- `api` (`src/api.ts`) é tipado pelo contrato. Falha vira `ApiProblem` lançado; `code: 'no_response'`
  quer dizer resultado desconhecido.
- Dinheiro: `parseCents` e `formatCents` de `@flowbank/shared/money`; nunca `parseFloat` ou `Number()`.
- Componentes em `@flowbank/shared/components`.
- Ao entrar e sair, a aplicação do cliente chama `setSessionUser` de `@flowbank/shared/session`.
