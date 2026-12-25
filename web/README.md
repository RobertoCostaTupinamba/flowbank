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
- `api` (`src/api.ts`) é tipado pelo contrato. Falha vira `ApiProblem` lançado.
- **Resultado desconhecido** (o pedido pode ter sido executado): `code: 'no_response'` **e todo 5xx**.
- Dinheiro: `parseCents` e `formatCents` de `@flowbank/shared/money`; nunca `parseFloat` ou `Number()`.
- Componentes em `@flowbank/shared/components`. A confirmação por código é o `StepUpDialog`, de todas
  as frentes: recebe a função que envia o código e não conhece rota nem operação.
  Monte-o **fora** do `<form>` da operação: um formulário dentro de outro não é HTML válido.
- Ao entrar e sair, a aplicação do cliente chama `setSessionUser` de `@flowbank/shared/session`.

## Donos do que é comum no cliente

| Onde | Dono | O que falta |
|---|---|---|
| `features/auth/SessionGate.tsx` | F1 | `GET /me` ao voltar o foco, 401 leva ao login, `setSessionUser` |
| `features/auth/LogoutButton.tsx` | F1 | Sair |
| `features/notifications/NotificationsBadge.tsx` | F2 | Contador de avisos, consultado a cada 15 s |
| `web/app/src/pending/` (lista de pendências em `localStorage`) | F2 | Criar; F4 vem depois e só usa |
