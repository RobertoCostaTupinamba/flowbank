// Falha se a compilação tiver algo que a CSP (default-src 'self') bloquearia, ou dado fictício do MSW.
import { readdirSync, readFileSync } from 'node:fs'
import { extname, join } from 'node:path'

const OUTSIDE = String.raw`(?:data:|https?:|//)`
const attribute = (value) => new RegExp(String.raw`<[^>]+\s(?:src|href)\s*=\s*["']?${value}`, 'i')

const RULES = {
  '.html': [
    [/<script(?![^>]*\ssrc=)[^>]*>/i, 'script embutido'],
    [/<style[\s>]/i, 'estilo embutido'],
    [/<[^>]+\sstyle=/i, 'atributo style'],
    [/<[^>]+\son\w+=/i, 'manipulador embutido'],
    [/<[^>]+\ssrcdoc=/i, 'documento embutido'],
    [/<base[\s>]/i, 'elemento base'],
    [attribute('(?:https?:)?//'), 'recurso de fora'],
    [attribute('data:'), 'recurso data:'],
  ],
  '.css': [
    [new RegExp(String.raw`url\(\s*["']?${OUTSIDE}`, 'i'), 'url() de fora ou data:'],
    [new RegExp(String.raw`@import\s*(?:url\(\s*)?["']?${OUTSIDE}`, 'i'), '@import de fora'],
  ],
}
const MOCKS = /exemplo\.test|mockServiceWorker/

export const violations = (text, type = '.html') =>
  (RULES[type] ?? []).filter(([pattern]) => pattern.test(text)).map(([, name]) => name)

export function checkDist(dir) {
  return readdirSync(dir, { recursive: true }).flatMap((file) => {
    const type = extname(file)
    if (!['.html', '.css', '.js'].includes(type)) return []
    const text = readFileSync(join(dir, file), 'utf8')
    const found = violations(text, type)
    if (MOCKS.test(text) || MOCKS.test(file)) found.push('mock do MSW na compilação')
    return found.map((name) => `${join(dir, file)}: ${name}`)
  })
}

if (process.argv[1] === import.meta.filename) {
  const found = process.argv.slice(2).flatMap(checkDist)
  if (found.length > 0) {
    console.error(found.join('\n'))
    process.exit(1)
  }
}
