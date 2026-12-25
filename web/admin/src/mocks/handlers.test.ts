// @vitest-environment node
import { describe, expect, it } from 'vitest'
import contract from '../../../../api/admin.openapi.yaml?raw'
import { readContract } from '../../../shared/src/test/contract'
import { handlers } from './handlers'

const { operations, check } = readContract(contract)

describe('MSW de admin', () => {
  it('leu o contrato inteiro', () => {
    expect(operations.length).toBe(20)
  })

  it.each(operations)('$operationId responde com dados válidos', async (operation) => {
    expect(await check(handlers, operation)).toEqual([])
  })
})
