import { describe, expect, it } from 'vitest'
import { parse } from 'yaml'
import admin from '../../../api/admin.openapi.yaml?raw'
import app from '../../../api/app.openapi.yaml?raw'
import { ApiProblem, PROBLEM_CODES, problemFrom } from './problem'

type Contract = { components: { schemas: { Problem: { properties: { code: { enum: string[] } } } } } }
const codes = (yaml: string) => (parse(yaml) as Contract).components.schemas.Problem.properties.code.enum

describe('códigos de erro', () => {
  it('são os dos dois contratos mais no_response', () => {
    expect([...PROBLEM_CODES].sort()).toEqual([...new Set([...codes(app), ...codes(admin), 'no_response'])].sort())
  })

  it('erro de digitação no código não compila', () => {
    const problem = new ApiProblem({ code: 'step_up_required', status: 403, title: 'x' })
    // @ts-expect-error código que não existe
    expect(problem.code === 'step_up_requird').toBe(false)
  })
})

describe('problemFrom', () => {
  const from = (body: unknown) => problemFrom(new Response(JSON.stringify(body), { status: 422 }))

  it('não confia nos tipos do corpo', async () => {
    const problem = await from({ code: 5, title: {}, fields: { a: { b: 1 }, c: 'ok' }, transaction_id: 7 })
    expect(problem).toMatchObject({ code: 'internal_error', message: 'O servidor não conseguiu responder.', fields: { c: 'ok' } })
    expect(problem.transactionId).toBeUndefined()
  })

  it.each([null, 'texto', [1], { code: 'inventado', fields: 'x' }])('aceita %j sem quebrar', async (body) => {
    expect(await from(body)).toMatchObject({ code: 'internal_error', status: 422, fields: {} })
  })
})
