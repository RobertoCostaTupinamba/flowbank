// Os códigos dos dois contratos, mais `no_response`; problem.test.ts confere contra o YAML.
export const PROBLEM_CODES = [
  'invalid_request',
  'unauthenticated',
  'invalid_credentials',
  'invalid_code',
  'cross_origin',
  'not_found',
  'validation_failed',
  'rate_limited',
  'temporarily_unavailable',
  'internal_error',
  'step_up_required',
  'email_taken',
  'second_factor_required',
  'second_factor_too_new',
  'reversal_exists',
  'insufficient_funds',
  'daily_limit_exceeded',
  'daily_deposit_limit_exceeded',
  'wallet_frozen',
  'not_reversible',
  'idempotency_key_reused',
  'already_decided',
  'action_exists',
  'second_person_required',
  'no_response',
] as const
export type ProblemCode = (typeof PROBLEM_CODES)[number]

// Erro da API (application/problem+json). A tela decide pelo `code`; a mensagem vem pronta em português.
export class ApiProblem extends Error {
  override name = 'ApiProblem'
  code: ProblemCode
  status: number
  fields: Record<string, string>
  transactionId?: string
  retryAfter?: number

  constructor(p: {
    code: ProblemCode
    status: number
    title: string
    fields?: Record<string, string>
    transactionId?: string
    retryAfter?: number
  }) {
    super(p.title)
    this.code = p.code
    this.status = p.status
    this.fields = p.fields ?? {}
    this.transactionId = p.transactionId
    this.retryAfter = p.retryAfter
  }
}

export const codeOf = (error: unknown) => (error instanceof ApiProblem ? error.code : undefined)
export const fieldsOf = (error: unknown) => (error instanceof ApiProblem ? error.fields : {})

const isObject = (value: unknown): value is Record<string, unknown> => typeof value === 'object' && value !== null && !Array.isArray(value)
const asString = (value: unknown) => (typeof value === 'string' ? value : undefined)

export async function problemFrom(response: Response): Promise<ApiProblem> {
  // Um proxy no caminho pode responder algo que não é o formato do contrato: nenhum tipo é presumido.
  const parsed: unknown = await response.json().catch(() => null)
  const body = isObject(parsed) ? parsed : {}
  const fields = isObject(body.fields) ? Object.entries(body.fields).filter(([, message]) => typeof message === 'string') : []
  return new ApiProblem({
    code: PROBLEM_CODES.find((code) => code === body.code) ?? 'internal_error',
    status: response.status,
    title: asString(body.title) ?? 'O servidor não conseguiu responder.',
    fields: Object.fromEntries(fields) as Record<string, string>,
    transactionId: asString(body.transaction_id),
    retryAfter: Number(response.headers.get('Retry-After')) || undefined,
  })
}
