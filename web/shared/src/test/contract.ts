// Percorre um contrato OpenAPI e confere que o MSW responde a cada operação com um corpo válido.
import { getResponse, type RequestHandler } from 'msw'
import { parse } from 'yaml'

type Schema = {
  $ref?: string
  allOf?: Schema[]
  type?: 'object' | 'array' | 'string' | 'integer' | 'number' | 'boolean'
  nullable?: boolean
  enum?: unknown[]
  required?: string[]
  properties?: Record<string, Schema>
  additionalProperties?: Schema
  items?: Schema
  format?: string
  minimum?: number
  maximum?: number
  minItems?: number
  maxItems?: number
}
type Response_ = { $ref?: string; content?: Record<string, { schema: Schema }> }
type Operation = { operationId: string; responses: Record<string, Response_> }

const formats: Record<string, RegExp> = {
  uuid: /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/,
  date: /^\d{4}-\d{2}-\d{2}$/,
  'date-time': /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z$/,
}

export function readContract(yaml: string) {
  const document = parse(yaml) as { paths: Record<string, Record<string, unknown>> }
  const resolve = <T extends { $ref?: string }>(node: T): T =>
    node.$ref
      ? resolve(
          node.$ref
            .slice(2)
            .split('/')
            .reduce((o, key) => (o as Record<string, unknown>)[key], document as unknown) as T,
        )
      : node

  function errors(value: unknown, input: Schema, at: string): string[] {
    const schema = resolve(input)
    if (value === null) return schema.nullable ? [] : [`${at}: null`]
    const own = (schema.allOf ?? []).flatMap((part) => errors(value, part, at))
    const bad = (why: string) => [...own, `${at}: ${why} (${JSON.stringify(value)})`]
    if (schema.enum && !schema.enum.includes(value)) return bad('fora do enum')
    switch (schema.type) {
      case 'object': {
        if (typeof value !== 'object' || Array.isArray(value)) return bad('não é objeto')
        const object = value as Record<string, unknown>
        return [
          ...own,
          ...(schema.required ?? []).filter((key) => !(key in object)).map((key) => `${at}.${key}: ausente`),
          ...Object.entries(object).flatMap(([key, child]) => {
            const childSchema = schema.properties?.[key] ?? schema.additionalProperties
            return childSchema ? errors(child, childSchema, `${at}.${key}`) : [`${at}.${key}: fora do contrato`]
          }),
        ]
      }
      case 'array':
        if (!Array.isArray(value)) return bad('não é lista')
        if (value.length < (schema.minItems ?? 0) || value.length > (schema.maxItems ?? Infinity)) return bad('tamanho')
        return [...own, ...value.flatMap((item, i) => errors(item, schema.items!, `${at}[${i}]`))]
      case 'string':
        if (typeof value !== 'string') return bad('não é texto')
        return formats[schema.format ?? '']?.test(value) === false ? bad(`não é ${schema.format}`) : own
      case 'integer':
        if (!Number.isSafeInteger(value)) return bad('não é inteiro')
        if ((value as number) < (schema.minimum ?? -Infinity) || (value as number) > (schema.maximum ?? Infinity))
          return bad('fora da faixa')
        return own
      case 'number':
      case 'boolean':
        return typeof value === schema.type ? own : bad(`não é ${schema.type}`)
      default:
        return own
    }
  }

  const operations = Object.entries(document.paths).flatMap(([path, item]) =>
    Object.entries(item)
      .filter(([method]) => ['get', 'post', 'put', 'patch', 'delete'].includes(method))
      .map(([method, operation]) => {
        const { operationId, responses } = operation as Operation
        const status = Object.keys(responses).find((code) => code.startsWith('2'))!
        return { operationId, path, method: method.toUpperCase(), status: Number(status), response: responses[status]! }
      }),
  )

  // Lista o que está errado; vazia quando o mock cobre a operação.
  async function check(handlers: RequestHandler[], operation: (typeof operations)[number]): Promise<string[]> {
    const { path, method, status, response, operationId } = operation
    const url = `http://localhost/v1${path.replace(/\{\w+\}/g, '019b5170-0a00-7000-8000-000000000001')}`
    const mocked = await getResponse(handlers, new Request(url, { method }))
    if (!mocked) return [`${operationId}: sem mock`]
    if (mocked.status !== status) return [`${operationId}: status ${mocked.status}, esperado ${status}`]
    const schema = resolve(response).content?.['application/json']?.schema
    const text = await mocked.text()
    if (!schema) return text === '' ? [] : [`${operationId}: não devia ter corpo`]
    return errors(JSON.parse(text), schema, operationId)
  }

  return { operations, check, errors }
}
