import { Dialog, ProblemAlert, Skeleton } from '@flowbank/shared/components'
import { focusManager, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { flushSync } from 'react-dom'
import { useNavigate } from 'react-router'
import { meQuery } from '../../queries'
import { isResuming, watchIdle } from './idle'
import { codeOf } from './problems'
import { hasExpired, noteExpired, rememberedUser, rememberUser } from './rememberUser'
import { currentUser, leaving, onSignal } from './session'

type End = 'out' | 'expired' | 'switch' | 'drop'

// Envolve todas as rotas com sessão, e é o único lugar que decide que ela acabou ou trocou de dono.
// Nada aparece antes de um GET /me desta entrada; enquanto uma conferência não termina, a tela fica
// escondida, mas montada, para quem continuar não perder o que estava fazendo.
export function SessionGate({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const navigate = useNavigate()
  const [person, setPerson] = useState<string>()
  const [check, setCheck] = useState<'checking' | 'ok' | { error: unknown }>('checking')
  const [end, setEnd] = useState<End>()
  const personRef = useRef<string>(undefined)
  const checking = useRef(false)
  const turn = useRef(0)
  const redoing = useRef(false)
  const mounted = useRef(true)
  const ended = useRef(false)
  const focused = useRef<Element>(null)
  const scrolled = useRef<number>(undefined)
  const me = useQuery({ ...meQuery, enabled: person !== undefined && !end })

  // `anew`: a resposta que está a caminho pode ser de antes de a pessoa sair daqui, então vale a próxima.
  const verify = useCallback(
    async (anew = false) => {
      // Vários motivos juntos fazem uma conferência só.
      if ((checking.current && !anew) || ended.current) return
      checking.current = true
      const mine = ++turn.current
      const owner = personRef.current ?? rememberedUser()
      focused.current ??= document.activeElement
      if (personRef.current) scrolled.current ??= document.documentElement.scrollTop
      try {
        // O que estiver em voo pode ter saído antes de o token mudar: não serve de resposta.
        await queryClient.cancelQueries({ queryKey: meQuery.queryKey })
        // Antes de qualquer resposta da rede: nada novo aparece até saber de quem é.
        setCheck('checking')
        const data = await currentUser()
        if (ended.current || mine !== turn.current) return
        const previous = personRef.current ?? queryClient.getQueryData(meQuery.queryKey)?.id
        if (previous && previous !== data.id) {
          if (personRef.current) return setEnd('switch')
          queryClient.clear()
        }
        personRef.current = data.id
        queryClient.setQueryData(meQuery.queryKey, data)
        rememberUser(data.id)
        noteExpired(false)
        setPerson(data.id)
        setCheck('ok')
        checking.current = false
        // Só consultas se refazem; uma escrita recusada nunca é repetida sozinha. Um 401 da própria
        // releitura não reabre a conferência, senão viraria um laço.
        redoing.current = true
        await queryClient.refetchQueries({ type: 'active', predicate: (query) => codeOf(query.state.error) === 'unauthenticated' })
        redoing.current = false
      } catch (error) {
        if (ended.current || mine !== turn.current) return
        checking.current = false
        if (codeOf(error) !== 'unauthenticated') return setCheck({ error })
        // Quem nunca entrou, ou saiu por vontade própria, não tem sessão que explicar.
        const expired = !leaving.current && (owner !== null || hasExpired())
        setEnd((decided) => decided ?? (expired ? 'expired' : 'out'))
        // A tela pode ter ido para o login sozinha: a limpeza não pode depender do portão estar montado.
        // Se outra pessoa já entrou, o marcador e os dados são dela.
        if (!mounted.current && [owner, null].includes(rememberedUser())) {
          queryClient.clear()
          noteExpired(expired)
          rememberUser(null)
        }
      }
    },
    [queryClient],
  )

  useEffect(() => {
    mounted.current = true
    return () => void (mounted.current = false)
  }, [])

  useEffect(() => queueMicrotask(() => void verify()), [verify])

  // Voltar o foco: outra pessoa pode ter entrado em outra aba sem o evento chegar.
  useEffect(
    () =>
      focusManager.subscribe((isFocused) => {
        if (isFocused && personRef.current && !isResuming()) void verify(true)
      }),
    [verify],
  )

  useEffect(
    () =>
      watchIdle({
        // A consulta que espera a rede sairia sozinha quando ela voltasse.
        onIdle: () => void queryClient.cancelQueries({ fetchStatus: 'paused' }),
        onExpired: () => void verify(),
      }),
    [verify, queryClient],
  )

  useEffect(
    () =>
      onSignal((signal) => {
        if (signal === 'unauthenticated' && !redoing.current) void verify()
        if (signal === 'logout') setEnd('out')
        // O outro aviso de troca é o marcador, que quem entrou gravou.
        if (signal === 'response' && personRef.current && (rememberedUser() ?? personRef.current) !== personRef.current) void verify()
        if (signal === 'drop') {
          ended.current = true
          flushSync(() => setEnd('drop'))
          queryClient.clear()
        }
      }),
    [verify, queryClient],
  )

  // Um GET /me da atualização periódica também pode ser antigo: confere antes de sair.
  useEffect(() => {
    if (codeOf(me.error) === 'unauthenticated') queueMicrotask(() => void verify())
  }, [me.error, me.errorUpdatedAt, verify])

  // Decidido no render: os filhos não chegam a desenhar o dado de outra pessoa.
  const ending: End | undefined = end ?? (person && me.data && me.data.id !== person ? 'switch' : undefined)

  // Roda depois de a área protegida sair da tela.
  useEffect(() => {
    if (!ending) return
    ended.current = true
    void queryClient.cancelQueries()
    queryClient.clear()
    // Na troca, o marcador pode já ser da pessoa nova; no aviso de outra aba, foi ela que o mudou.
    // As pendências de operação ficam. O motivo vai antes: apagar o marcador é o que avisa as outras abas.
    if (ending === 'expired') noteExpired(true)
    if (ending === 'out' || ending === 'expired' || (ending === 'switch' && rememberedUser() === personRef.current)) rememberUser(null)
    if (ending === 'switch') window.location.reload()
    if (ending === 'out' || ending === 'expired') void navigate('/entrar', { replace: true, state: ending })
  }, [ending, navigate, queryClient])

  // O navegador tira o foco do que é escondido e, com a página mais curta, a leva ao topo: devolve os dois.
  useLayoutEffect(() => {
    if (check !== 'ok' || !focused.current) return
    if (document.activeElement === document.body) (focused.current as HTMLElement).focus({ preventScroll: true })
    focused.current = null
    if (scrolled.current !== undefined) document.documentElement.scrollTop = scrolled.current
    scrolled.current = undefined
  }, [check])

  if (ending) return null
  const failed = typeof check === 'object'
  return (
    <>
      {check === 'checking' && (
        <div className="mx-auto max-w-3xl px-5 py-8">
          <Skeleton />
        </div>
      )}
      {person && <div hidden={check !== 'ok'}>{children}</div>}
      {/* Modal, para ficar acima de um diálogo que a tela tenha deixado aberto. */}
      <Dialog open={failed} title="Não conseguimos conferir sua sessão" onClose={() => void verify()} closeLabel="Tentar de novo">
        {failed && <ProblemAlert problem={check.error} />}
      </Dialog>
    </>
  )
}
