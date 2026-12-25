import { ApiProblem } from '@flowbank/shared/problem'

export const codeOf = (error: unknown) => (error instanceof ApiProblem ? error.code : undefined)
// Onde a tela só pede a senha. No login vale a mensagem do servidor, que não revela se o e-mail existe.
export const wrongPassword = (error: unknown) =>
  codeOf(error) === 'invalid_credentials' ? new ApiProblem({ code: 'invalid_credentials', status: 401, title: 'Senha incorreta.' }) : error
export const fieldsOf = (error: unknown) => (error instanceof ApiProblem ? error.fields : {})
