import { NavLink, Outlet } from 'react-router'
import { focusRing } from './Button'

export function Layout({ name, links = [] }: { name: string; links?: { to: string; label: string }[] }) {
  return (
    <div className="min-h-screen">
      <a href="#conteudo" className={`sr-only focus:not-sr-only focus:absolute focus:bg-white focus:p-2 ${focusRing}`}>
        Ir para o conteúdo
      </a>
      <header className="border-b border-slate-300 bg-white">
        <div className="mx-auto max-w-4xl px-4 py-3">
          <p className="font-semibold">{name}</p>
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
      <main id="conteudo" className="mx-auto max-w-4xl px-4 py-6">
        <Outlet />
      </main>
    </div>
  )
}
