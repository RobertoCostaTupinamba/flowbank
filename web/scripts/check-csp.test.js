import { describe, expect, it } from 'vitest'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { checkDist, violations } from './check-csp.js'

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

describe('conferência dos arquivos compilados', () => {
  const html = '<script type="module" src="/a.js"></script>'
  const check = (files) => {
    const dir = mkdtempSync(join(tmpdir(), 'csp-'))
    mkdirSync(join(dir, 'assets'))
    for (const [name, text] of Object.entries({ 'index.html': html, ...files })) writeFileSync(join(dir, name), text)
    const found = checkDist(dir)
    rmSync(dir, { recursive: true })
    return found
  }

  it('aceita o que vem do próprio servidor', () => {
    expect(check({ 'assets/a.css': '/*! https://tailwindcss.com */ a{background:url(/assets/a.png)}', 'assets/a.js': 'x()' })).toEqual([])
  })

  it.each([
    ['assets/a.css', 'a{background:url(data:image/png;base64,AA)}'],
    ['assets/a.css', '@font-face{src:url("https://fontes.invalid/a.woff2")}'],
    ['assets/a.css', 'a{background:url( //cdn.invalid/a.png)}'],
    ['assets/a.css', '@import "https://fontes.invalid/a.css";'],
    ['assets/a.js', 'const e="ana@exemplo.test"'],
    ['assets/a.js', 'register("/mockServiceWorker.js")'],
    ['mockServiceWorker.js', ''],
    ['index.html', '<script src=https://cdn.invalid/a.js></script>'],
    ['index.html', '<iframe srcdoc="<p>x</p>"></iframe>'],
    ['index.html', '<base href="/x/">'],
  ])('recusa %s com %s', (name, text) => {
    expect(check({ [name]: text })).not.toEqual([])
  })
})
