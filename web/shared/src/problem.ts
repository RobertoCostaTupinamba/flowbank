// Erro da API (application/problem+json). A tela decide pelo `code`; a mensagem vem pronta em português.
export class ApiProblem extends Error {
  override name = 'ApiProblem'
  code: string
  status: number
  fields: Record<string, string>
  transactionId?: string
  retryAfter?: number

  constructor(p: {
    code: string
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

export async function problemFrom(response: Response): Promise<ApiProblem> {
  // Um proxy no caminho pode responder algo que não é o formato do contrato.
  const body = (await response.json().catch(() => null)) as {
    code?: string
    title?: string
    fields?: Record<string, string>
    transaction_id?: string
  } | null
  return new ApiProblem({
    code: body?.code ?? 'internal_error',
    status: response.status,
    title: body?.title ?? 'O servidor não conseguiu responder.',
    fields: body?.fields,
    transactionId: body?.transaction_id,
    retryAfter: Number(response.headers.get('Retry-After')) || undefined,
  })
}
