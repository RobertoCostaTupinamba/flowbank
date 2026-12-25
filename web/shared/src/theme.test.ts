import { readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const css = readFileSync(join(import.meta.dirname, 'theme.css'), 'utf8')
const colors: Record<string, string> = { white: '#ffffff' }
for (const [, name, hex] of css.matchAll(/--color-([a-z-]+):\s*(#[0-9a-f]{6})/g)) colors[name!] = hex!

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
  ])('%s sobre %s tem pelo menos 4,5:1', (text, background) => {
    expect(contrast(text, background)).toBeGreaterThanOrEqual(4.5)
  })
})
