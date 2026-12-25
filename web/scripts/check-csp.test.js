import { describe, expect, it } from 'vitest'
import { violations } from './check-csp.js'

describe("CSP default-src 'self' no HTML compilado", () => {
  it('aceita script e estilo em arquivo próprio', () => {
    const html = '<link rel="stylesheet" href="/assets/a.css"><script type="module" crossorigin src="/assets/a.js"></script>'
    expect(violations(html)).toEqual([])
  })

  it.each([
    '<script>alert(1)</script>',
    '<script type="module">import "x"</script>',
    '<style>a{}</style>',
    '<div style="color:red"></div>',
    '<body onload="x()">',
    '<link rel="icon" href="data:,">',
    '<script src="https://cdn.exemplo.test/a.js"></script>',
    '<link rel="stylesheet" href="//fonts.exemplo.test/a.css">',
  ])('recusa %s', (html) => {
    expect(violations(html)).not.toEqual([])
  })
})
