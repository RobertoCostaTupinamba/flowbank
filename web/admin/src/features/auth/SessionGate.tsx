import { Dialog, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { codeOf } from '@flowbank/shared/problem'
import { useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { api } from '../../api'
import { deadline, onSignal } from './session'

const IDLE_MS = 15 * 60_000
// `click` e `input` cobrem leitor de tela e ditado.
const gestures = ['keydown', 'pointerdown', 'pointermove', 'wheel', 'touchmove', 'click', 'input']

// Envolve as telas internas: nada aparece antes do GET /me, e é aqui que a sessão acaba.
export function SessionGate({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [check, setCheck] = useState<'checking' | 'ok' | { error: unknown }>('checking')
  const [entered, setEntered] = useState(false)
  const [end, setEnd] = useState<'expired' | 'out'>()
  const person = useRef<string>(undefined)
  const checking = useRef(false)
  const focused = useRef<Element>(null)
  const scrolled = useRef(0)

  // Limpa na hora, e não num efeito: nada que rode neste mesmo evento encontra dado para refazer.
  const finish = useCallback(
    (reason?: 'out') => {
      queryClient.clear()
      // Só quem já estava dentro tem o que ser avisado.
      setEnd((decided) => decided ?? reason ?? (person.current ? 'expired' : 'out'))
    },
    [queryClient],
  )

  const verify = useCallback(async () => {
    if (checking.current) return
    checking.current = true
    if (person.current) {
      focused.current ??= document.activeElement
      scrolled.current = document.documentElement.scrollTop
    }
    setCheck('checking')
    try {
      const { id } = (await api.GET('/me')).data!
      // O cookie agora é de outra pessoa: a tela continua escondida até a página recarregar.
      if (person.current && person.current !== id) return window.location.reload()
      person.current = id
      setEntered(true)
      setCheck('ok')
    } catch (error) {
      // O 401 chega pelo aviso de session.ts.
      if (codeOf(error) !== 'unauthenticated') setCheck({ error })
    } finally {
      checking.current = false
    }
  }, [])

  useEffect(() => onSignal((signal) => finish(signal === 'logout' ? 'out' : undefined)), [finish])

  useEffect(() => {
    // Pelo relógio, e não por um prazo só: o temporizador não anda com o computador suspenso.
    let last = Date.now()
    const passed = () => {
      if (Date.now() - last < IDLE_MS) return false
      finish()
      return true
    }
    // O relógio vem antes: o primeiro movimento depois de acordar não recomeça o prazo.
    const interact = () => {
      if (!passed()) last = Date.now()
    }
    // Voltar à aba não é interação.
    const comeBack = () => {
      if (document.visibilityState !== 'hidden' && !passed()) void verify()
    }
    deadline.passed = passed
    const timer = setInterval(passed, 1000)
    // Na captura: antes da tela e antes do TanStack Query, que refaz consultas quando a aba volta.
    gestures.forEach((name) => window.addEventListener(name, interact, { capture: true, passive: true }))
    window.addEventListener('visibilitychange', comeBack, true)
    // Sem captura: ela traria também o foco de cada campo.
    window.addEventListener('focus', comeBack)
    queueMicrotask(() => void verify())
    return () => {
      deadline.passed = () => false
      clearInterval(timer)
      gestures.forEach((name) => window.removeEventListener(name, interact, true))
      window.removeEventListener('visibilitychange', comeBack, true)
      window.removeEventListener('focus', comeBack)
    }
  }, [finish, verify])

  useEffect(() => {
    if (end) void navigate('/entrar', { replace: true, state: end })
  }, [end, navigate])

  // O navegador tira o foco do que é escondido e, com a página mais curta, a leva ao topo: devolve os dois.
  useLayoutEffect(() => {
    if (check !== 'ok' || !focused.current) return
    ;(focused.current as HTMLElement).focus({ preventScroll: true })
    document.documentElement.scrollTop = scrolled.current
    focused.current = null
  }, [check])

  if (end) return null
  const failed = typeof check === 'object'
  return (
    <>
      {check === 'checking' && (
        <div className="mx-auto max-w-3xl px-5 py-8">
          <Skeleton />
        </div>
      )}
      {entered && <div hidden={check !== 'ok'}>{children}</div>}
      {/* Modal, para ficar acima de um diálogo que a tela tenha deixado aberto. */}
      <Dialog open={failed} title="Não conseguimos conferir sua sessão" onClose={() => void verify()} closeLabel="Tentar de novo">
        {failed && <ProblemAlert problem={check.error} />}
      </Dialog>
    </>
  )
}
