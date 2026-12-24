// Gera os SVGs e as páginas HTML a partir dos .mmd, .md e contratos deste diretório.
// Edite só as fontes; .svg e .html são gerados.
//
// Em uma pasta temporária, fora do repositório, com o Google Chrome instalado:
//   npm init -y
//   PUPPETEER_SKIP_DOWNLOAD=1 npm i @mermaid-js/mermaid-cli@12.2.0 puppeteer@25 marked@18.4.4
//   node <repositório>/docs/architecture/tools/build.mjs
import { execFileSync } from 'node:child_process'
import { existsSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { dirname, join, posix, relative, resolve } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const work = process.cwd()
const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const chrome = process.env.CHROME ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
const { Marked } = await import(pathToFileURL(join(work, 'node_modules/marked/lib/marked.esm.js')))

const files = readdirSync(root, { recursive: true }).map(f => f.split('\\').join('/')).sort()
const escape = s => s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
const isSource = f => /\.(sql|yaml|json)$/.test(f) && !f.startsWith('tools/')
const slug = s => s.toLowerCase().replace(/<[^>]+>|&\w+;/g, '').replace(/[^\p{L}\p{N}\s_-]/gu, '').trim().replace(/\s/g, '-')

writeFileSync(join(work, 'puppeteer.json'), JSON.stringify({ executablePath: chrome }))
if (!process.argv.includes('--html-only')) {
  for (const f of files.filter(f => f.endsWith('.mmd'))) {
    const id = posix.basename(f, '.mmd')
    execFileSync(join(work, 'node_modules/.bin/mmdc'), ['-q', '-p', join(work, 'puppeteer.json'), '-c', join(root, 'tools/mermaid.json'),
      '-b', 'white', '-I', `d${id}`, '-i', join(root, f), '-o', join(root, f.replace('.mmd', '.svg'))])
    console.log('svg ', f)
  }
}

const nav = [['index', 'Índice'], ['alternativas', 'Alternativas'], ['servicos', 'Serviços'], ['avaliacao-dos-padroes', 'Padrões'], ['regras-financeiras', 'Regras financeiras'],
  ['modelo-de-dados', 'Dados'], ['contratos-api', 'API'], ['contratos-eventos', 'Eventos'], ['seguranca', 'Segurança'], ['modelo-de-ameacas', 'Ameaças'], ['auditoria-e-risco', 'Auditoria e risco'], ['operacao', 'Operação'],
  ['tecnologias', 'Tecnologias'], ['etapas', 'Etapas'], ['suposicoes-riscos-perguntas', 'Riscos e perguntas'], ['adr/README', 'ADRs'], ['evidencias', 'Evidências']]
const css = `:root{color-scheme:light}*{box-sizing:border-box}body{margin:0;font:16px/1.6 -apple-system,"Segoe UI",Helvetica,Arial,sans-serif;color:#1f2933;background:#fff}
nav{border-bottom:1px solid #d9e2ec;background:#f7fafd;padding:.6rem 1.25rem;display:flex;flex-wrap:wrap;gap:.25rem 1rem;font-size:.9rem}nav a[aria-current]{color:#1f2933;font-weight:600;text-decoration:none}
main{max-width:64rem;margin:0 auto;padding:1.5rem 1.25rem 4rem}a{color:#0b5cad}h1{line-height:1.2;overflow-wrap:anywhere}h2{margin-top:2.5rem;border-bottom:1px solid #d9e2ec;padding-bottom:.3rem}h3{margin-top:2rem}
.table{overflow-x:auto}table{border-collapse:collapse;width:100%;font-size:.93rem}th,td{border:1px solid #d9e2ec;padding:.45rem .6rem;text-align:left;vertical-align:top}th{background:#f0f4f8}
code{font:.88em ui-monospace,Menlo,Consolas,monospace;background:#f0f4f8;padding:.1em .3em;border-radius:3px;overflow-wrap:anywhere}pre{background:#f7fafd;border:1px solid #d9e2ec;border-radius:6px;padding:1rem;overflow-x:auto;line-height:1.45}pre code{background:none;padding:0;overflow-wrap:normal}
figure{margin:1rem calc(50% - min(50vw - 1.25rem,42rem))}figure img{display:block;max-width:100%;margin:0 auto;border:1px solid #d9e2ec;border-radius:6px;padding:.75rem;background:#fff}@media(max-width:48rem){figure a{display:block;overflow-x:auto}figure img{max-width:none;margin:0}}figure details{max-width:61.5rem;margin:0 auto}summary{cursor:pointer;font-size:.9rem;color:#52606d;margin-top:.4rem}`

function page(file, title, body) {
  const up = '../'.repeat(file.split('/').length - 1)
  const links = nav.map(([f, label]) => `<a href="${up}${f}.html"${`${f}.html` === file ? ' aria-current="page"' : ''}>${label}</a>`).join('')
  writeFileSync(join(root, file), `<!doctype html>\n<html lang="pt-BR">\n<meta charset="utf-8">\n<meta name="viewport" content="width=device-width,initial-scale=1">\n<title>${title} · FlowBank</title>\n<style>${css}</style>\n<nav aria-label="Documentos">${links}</nav>\n<main>\n${body}</main>\n</html>\n`)
}

for (const f of files.filter(isSource)) {
  const name = posix.basename(f)
  page(`${f}.html`, name, `<h1>${name}</h1>\n<p><a href="${name}" download>Baixar o arquivo</a></p>\n<pre><code>${escape(readFileSync(join(root, f), 'utf8'))}</code></pre>\n`)
}

for (const f of files.filter(f => f.endsWith('.md'))) {
  const dir = dirname(join(root, f))
  const marked = new Marked({ gfm: true, renderer: {
    heading({ tokens, depth, text }) { return `<h${depth} id="${slug(text)}">${this.parser.parseInline(tokens)}</h${depth}>\n` },
    table(token) { return `<div class="table">${Object.getPrototypeOf(this).table.call(this, token)}</div>\n` },
    paragraph({ tokens }) {
      const html = this.parser.parseInline(tokens)
      return tokens.length === 1 && tokens[0].type === 'image' ? html : `<p>${html}</p>\n`
    },
    link({ href, tokens }) {
      const [path, hash] = href.split('#')
      const target = path && !/^https?:/.test(path) ? relative(root, resolve(dir, path)) : ''
      const to = isSource(target) ? `${path}.html` : target && !target.startsWith('..') ? path.replace(/\.md$/, '.html') : path
      return `<a href="${to}${hash ? `#${hash}` : ''}">${this.parser.parseInline(tokens)}</a>`
    },
    image({ href, text }) {
      const mmd = join(dir, href.replace('.svg', '.mmd'))
      const width = Math.ceil(readFileSync(join(dir, href), 'utf8').match(/viewBox="\S+ \S+ (\S+)/)[1]) + 26 // borda e respiro
      const source = existsSync(mmd) ? `<details><summary>Ver o código Mermaid</summary><pre><code>${escape(readFileSync(mmd, 'utf8'))}</code></pre></details>` : ''
      return `<figure><a href="${href}"><img src="${href}" alt="${escape(text)}" width="${width}"></a>${source}</figure>\n`
    },
  } })
  const md = readFileSync(join(root, f), 'utf8')
  page(f.replace(/\.md$/, '.html'), md.match(/^# (.+)$/m)[1], marked.parse(md))
}

// Confere todo link local e toda âncora das páginas geradas.
const pages = readdirSync(root, { recursive: true }).filter(f => f.endsWith('.html'))
const ids = f => new Set([...readFileSync(f, 'utf8').matchAll(/ id="([^"]+)"/g)].map(m => m[1]))
let broken = 0
for (const p of pages) {
  for (const [, href] of readFileSync(join(root, p), 'utf8').matchAll(/(?:href|src)="([^"]+)"/g)) {
    if (/^https?:/.test(href)) continue
    const [path, hash] = href.split('#')
    const target = path ? resolve(root, dirname(p), path) : join(root, p)
    if (!existsSync(target) || (hash && !ids(target).has(decodeURIComponent(hash)))) { broken++; console.error('link quebrado', p, href) }
  }
}
console.log(`${pages.length} páginas, ${broken} links quebrados`)
process.exitCode = broken ? 1 : 0
