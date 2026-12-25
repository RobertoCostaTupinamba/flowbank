// Dinheiro é sempre inteiro em centavos. O texto é lido como texto: nada de ponto flutuante.
const MAX_CENTS = 100_000_000

// "1.234,56", "1234,56", ",50". Ponto só separa milhar, em grupos de três, sem zero à esquerda.
const PT_BR_AMOUNT = /^(?=,?\d)([1-9]\d{0,2}(?:\.\d{3})+|\d*)(?:,(\d{1,2}))?$/

export function parseCents(text: string): number | null {
  const match = PT_BR_AMOUNT.exec(text.trim())
  if (!match) return null
  const [, reais = '', centavos = ''] = match
  const cents = parseInt(reais.replaceAll('.', '') + centavos.padEnd(2, '0'), 10)
  return cents <= MAX_CENTS ? cents : null
}

export function formatCents(cents: number): string {
  const abs = Math.abs(cents)
  const rest = abs % 100
  const reais = ((abs - rest) / 100).toLocaleString('pt-BR')
  return `${cents < 0 ? '-' : ''}R$\u00a0${reais},${String(rest).padStart(2, '0')}`
}
