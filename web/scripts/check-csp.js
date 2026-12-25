// Falha se o HTML compilado tiver algo que a CSP (default-src 'self') bloquearia.
import { readFileSync } from 'node:fs'
import { join } from 'node:path'

const RULES = [
  [/<script(?![^>]*\ssrc=)[^>]*>/i, 'script embutido'],
  [/<style[\s>]/i, 'estilo embutido'],
  [/<[^>]+\sstyle=/i, 'atributo style'],
  [/<[^>]+\son\w+=/i, 'manipulador embutido'],
  [/<[^>]+\s(?:src|href)=["'](?:https?:)?\/\//i, 'recurso de fora'],
  [/<[^>]+\s(?:src|href)=["']data:/i, 'recurso data:'],
]

export const violations = (html) => RULES.filter(([pattern]) => pattern.test(html)).map(([, name]) => name)

if (process.argv[1] === import.meta.filename) {
  const found = process.argv.slice(2).flatMap((dir) =>
    violations(readFileSync(join(dir, 'index.html'), 'utf8')).map((name) => `${dir}: ${name}`),
  )
  if (found.length > 0) {
    console.error(found.join('\n'))
    process.exit(1)
  }
}
