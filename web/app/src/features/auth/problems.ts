import { ApiProblem, codeOf, fieldsOf } from '@flowbank/shared/problem'

export { codeOf, fieldsOf }
// Onde a tela só pede a senha. No login vale a mensagem do servidor, que não revela se o e-mail existe.
export const wrongPassword = (error: unknown) =>
  codeOf(error) === 'invalid_credentials' ? new ApiProblem({ code: 'invalid_credentials', status: 401, title: 'Senha incorreta.' }) : error
