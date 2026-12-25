import { useEffect, useRef, type ReactNode } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router'
import { focusRing } from './Button'

// Fora do componente: a navegação entre os dois layouts monta outro Layout.
let shownPath: string | undefined

export function Layout({
  name,
  links = [],
  actions,
}: {
  name: string
  links?: { to: string; label: string }[]
  actions?: ReactNode
}) {
  const { pathname } = useLocation()
  const main = useRef<HTMLElement>(null)
  // Na troca de tela (não no carregamento), leva o foco ao conteúdo.
  useEffect(() => {
    // Se a tela nova já pôs o foco em um campo (autoFocus), ele fica lá.
    if (shownPath !== undefined && shownPath !== pathname && !main.current?.contains(document.activeElement))
      main.current?.focus()
    shownPath = pathname
  }, [pathname])
  return (
    <div className="min-h-screen">
      <a href="#conteudo" className={`sr-only focus:not-sr-only focus:absolute focus:bg-white focus:p-2 ${focusRing}`}>
        Ir para o conteúdo
      </a>
      <header className="border-b border-slate-300 bg-white">
        <div className="mx-auto max-w-4xl px-4 py-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="font-semibold">{name}</p>
            {actions && <div className="flex items-center gap-2">{actions}</div>}
          </div>
          {links.length > 0 && (
            <nav aria-label="Principal">
              <ul className="mt-2 flex flex-wrap gap-x-1">
                {links.map((link) => (
                  <li key={link.to}>
                    <NavLink
                      to={link.to}
                      end={link.to === '/'}
                      className={`flex min-h-11 items-center rounded-md px-2 text-slate-700 hover:underline aria-[current=page]:font-semibold aria-[current=page]:text-blue-800 aria-[current=page]:underline ${focusRing}`}
                    >
                      {link.label}
                    </NavLink>
                  </li>
                ))}
              </ul>
            </nav>
          )}
        </div>
      </header>
      <main ref={main} id="conteudo" tabIndex={-1} className="mx-auto max-w-4xl px-4 py-6 outline-none">
        <Outlet />
      </main>
    </div>
  )
}
