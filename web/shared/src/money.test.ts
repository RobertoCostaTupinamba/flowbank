import { describe, expect, it } from 'vitest'
import { formatCents, parseCents } from './money'

describe('parseCents', () => {
  it.each([
    ['0,29', 29],
    ['1,15', 115],
    ['4,35', 435],
    ['1.234,56', 123456],
    ['12', 1200],
    ['1,2', 120],
    [' 12 ', 1200],
    [',50', 50],
    ['0', 0],
    ['1.000', 100000],
    ['1000000', 100000000],
    ['1.000.000,00', 100000000],
  ])('%j vira %i centavos', (text, cents) => {
    expect(parseCents(text)).toBe(cents)
  })

  it.each([
    '1234.56',
    '1.23',
    '1,234',
    '-1',
    '1e3',
    '',
    '   ',
    'abc',
    ',',
    '12,',
    '1,2,3',
    '1 000',
    '+1',
    'R$ 12',
    '0.500',
    '1.2345',
    '12.34,5',
    '1000000,01',
    '1.000.000,01',
    '99999999999999999999',
    '１２',
  ])('%j é erro de preenchimento', (text) => {
    expect(parseCents(text)).toBeNull()
  })
})

describe('formatCents', () => {
  const plain = (cents: number) => formatCents(cents).replace(/\s/g, ' ')

  it.each([
    [123456, 'R$ 1.234,56'],
    [0, 'R$ 0,00'],
    [5, 'R$ 0,05'],
    [-1500, '-R$ 15,00'],
    [-5, '-R$ 0,05'],
    [Number.MAX_SAFE_INTEGER, 'R$ 90.071.992.547.409,91'],
  ])('%i vira %s', (cents, text) => {
    expect(plain(cents)).toBe(text)
  })
})
