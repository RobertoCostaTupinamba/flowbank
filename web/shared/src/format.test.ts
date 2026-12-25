import { describe, expect, it } from 'vitest'
import { formatDate, formatDateTime } from './format'

describe('datas em America/Sao_Paulo', () => {
  it('converte o instante UTC para o dia e a hora de São Paulo', () => {
    expect(formatDateTime('2026-12-25T02:05:00Z')).toBe('24/12/2026, 23:05')
    expect(formatDate('2026-12-25T02:05:00Z')).toBe('24/12/2026')
    expect(formatDateTime('2026-12-25T03:00:00Z')).toBe('25/12/2026, 00:00')
  })

  it('uma data sem hora (business_day) não volta um dia', () => {
    expect(formatDate('2026-12-25')).toBe('25/12/2026')
  })
})
