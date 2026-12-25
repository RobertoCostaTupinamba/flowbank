import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { NavLink, Outlet, useLocation } from 'react-router'
import { focusRing } from './Button'
import { TitleSuffix } from './TitleSuffix'

// Fora do componente: a navegação entre os dois layouts monta outro Layout.
let shownPath: string | undefined

export function Layout({
  name,
  links = [],
  actions,
  notice,
  titleSuffix = 'FlowBank',
}: {
  name: string
  links?: { to: string; label: string }[]
  actions?: ReactNode
  notice?: ReactNode
  titleSuffix?: string
}) {
  const { pathname, key } = useLocation()
  const main = useRef<HTMLElement>(null)
  // Menu recolhido na tela estreita; a partir de `sm` os links ficam sempre à mostra.
  const [open, setOpen] = useState(false)
  const menuButton = useRef<HTMLButtonElement>(null)
  // Qualquer mudança de localização (link, histórico, redirecionamento) fecha o menu.
  const [shownKey, setShownKey] = useState(key)
  if (shownKey !== key) {
    setShownKey(key)
    setOpen(false)
  }
  const menuId = useId()
  const list = useRef<HTMLUListElement>(null)
  // A lista fecha e o caminho é o mesmo (link da própria tela, # ou ?): nada mais tira o foco de dentro
  // dela. No computador ela não se esconde e o botão não existe, então o foco fica onde está.
  useLayoutEffect(() => {
    if (shownPath === pathname && list.current?.contains(document.activeElement)) menuButton.current?.focus()
  }, [key, pathname])
  // Na troca de tela (não no carregamento), leva o foco ao conteúdo.
  useEffect(() => {
    // Se a tela nova já pôs o foco em um campo (autoFocus), ele fica lá.
    if (shownPath !== undefined && shownPath !== pathname && !main.current?.contains(document.activeElement))
      main.current?.focus()
    shownPath = pathname
  }, [pathname])
  return (
    <TitleSuffix value={titleSuffix}>
      <div className="min-h-screen">
        <a
          href="#conteudo"
          className={`sr-only focus:not-sr-only focus:absolute focus:rounded-md focus:bg-white focus:p-2 focus:text-brand ${focusRing}`}
        >
          Ir para o conteúdo
        </a>
        {/* [--focus:white]: o anel de foco de tudo aqui dentro, inclusive das ações, fica branco sobre o roxo. */}
        <header className="bg-brand text-white [--focus:white]">
          <div className="mx-auto max-w-3xl px-5 py-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <p className="text-lg font-bold">{name}</p>
              <div className="flex items-center gap-2">
                {actions}
                {links.length > 0 && (
                  <button
                    ref={menuButton}
                    type="button"
                    aria-expanded={open}
                    aria-controls={menuId}
                    onClick={() => setOpen(!open)}
                    className={`min-h-11 rounded-full bg-brand-dark px-4 font-semibold sm:hidden ${focusRing}`}
                  >
                    Menu
                  </button>
                )}
              </div>
            </div>
            {links.length > 0 && (
              <nav aria-label="Principal">
                <ul ref={list} id={menuId} className={`mt-3 flex-col gap-1 sm:flex sm:flex-row sm:flex-wrap ${open ? 'flex' : 'hidden'}`}>
                  {links.map((link) => (
                    <li key={link.to}>
                      <NavLink
                        to={link.to}
                        end={link.to === '/'}
                        className={`flex min-h-11 items-center rounded-full px-3 font-medium hover:bg-brand-dark aria-[current=page]:bg-white aria-[current=page]:font-bold aria-[current=page]:text-brand-dark ${focusRing}`}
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
        <main ref={main} id="conteudo" tabIndex={-1} className="mx-auto max-w-3xl px-5 py-8 outline-none">
          {notice}
          <Outlet />
        </main>
      </div>
    </TitleSuffix>
  )
}
