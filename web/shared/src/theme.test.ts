import { readFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const css = readFileSync(join(import.meta.dirname, 'theme.css'), 'utf8')
const colors: Record<string, string> = { white: '#ffffff' }
for (const [, name, hex] of css.matchAll(/--color-([a-z-]+):\s*(#[0-9a-f]{6})/g)) colors[name!] = hex!

// Os vermelhos dos erros são do Tailwind, escritos em oklch: convertidos para sRGB (Björn Ottosson).
const tailwind = readFileSync(createRequire(import.meta.url).resolve('tailwindcss/theme.css'), 'utf8')
for (const [, name, l, c, h] of tailwind.matchAll(/--color-(red-\d+): oklch\(([\d.]+)% ([\d.]+) ([\d.]+)\)/g)) {
  const [L, a, b] = [Number(l) / 100, Number(c) * Math.cos((Number(h) * Math.PI) / 180), Number(c) * Math.sin((Number(h) * Math.PI) / 180)]
  const x = (L + 0.3963377774 * a + 0.2158037573 * b) ** 3
  const y = (L - 0.1055613458 * a - 0.0638541728 * b) ** 3
  const z = (L - 0.0894841775 * a - 1.291485548 * b) ** 3
  const channels = [
    4.0767416621 * x - 3.3077115913 * y + 0.2309699292 * z,
    -1.2684380046 * x + 2.6097574011 * y - 0.3413193965 * z,
    -0.0041960863 * x - 0.7034186147 * y + 1.707614701 * z,
  ]
  colors[name!] = `#${channels
    .map((v) => Math.min(1, Math.max(0, v <= 0.0031308 ? 12.92 * v : 1.055 * v ** (1 / 2.4) - 0.055)))
    .map((v) =>
      Math.round(v * 255)
        .toString(16)
        .padStart(2, '0'),
    )
    .join('')}`
}

// Contraste da WCAG 2.
function luminance(hex: string) {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255
    return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4
  })
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!
}
function contrast(a: string, b: string) {
  const [light, dark] = [luminance(colors[a]!), luminance(colors[b]!)].sort((x, y) => y - x)
  return (light! + 0.05) / (dark! + 0.05)
}

describe('cores', () => {
  it('são as aprovadas', () => {
    expect(colors).toMatchObject({ brand: '#6d1fb0', 'brand-dark': '#4f1485', 'brand-soft': '#f3ebfa' })
  })

  // Cada par de texto e fundo que as peças usam.
  it.each([
    ['white', 'brand'],
    ['white', 'brand-dark'],
    ['brand', 'white'],
    ['brand', 'brand-soft'],
    ['brand-dark', 'white'],
    ['brand-dark', 'brand-soft'],
    ['ink', 'white'],
    ['ink', 'brand-soft'],
    ['muted', 'white'],
    ['muted', 'brand-soft'],
    ['money-in', 'white'],
    ['money-in', 'brand-soft'],
    // Erros de campo (também dentro de Card) e ProblemAlert.
    ['red-700', 'white'],
    ['red-700', 'brand-soft'],
    ['red-900', 'red-50'],
    // Botão desabilitado, inclusive "Carregando…", usa muted sobre brand-soft, já acima.
  ])('%s sobre %s tem pelo menos 4,5:1', (text, background) => {
    expect(contrast(text, background)).toBeGreaterThanOrEqual(4.5)
  })
})
