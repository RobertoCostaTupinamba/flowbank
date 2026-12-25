import { ApiProblem } from '@flowbank/shared/problem'

export const codeOf = (error: unknown) => (error instanceof ApiProblem ? error.code : undefined)
export const fieldsOf = (error: unknown) => (error instanceof ApiProblem ? error.fields : {})
