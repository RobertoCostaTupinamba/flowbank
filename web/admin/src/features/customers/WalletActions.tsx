import { Button, Dialog, focusRing, ProblemAlert, TextField } from '@flowbank/shared/components'
import { ApiProblem, fieldsOf } from '@flowbank/shared/problem'
import { useEffect, useRef, useState, type FormEvent } from 'react'
import { createPortal } from 'react-dom'
import { Link } from 'react-router'
import { api } from '../../api'
import type { components } from '../../schema'
import { useAct } from '../auth/useAct'

type S = components['schemas']

const texts = {
  freeze_wallet: {
    button: 'Bloquear',
    title: 'Bloquear carteira',
    text: 'O cliente deixa de enviar dinheiro desta carteira na hora. Ela continua recebendo. Ele não vê o motivo.',
  },
  unfreeze_wallet: {
    button: 'Pedir desbloqueio',
    title: 'Pedir desbloqueio',
    text: 'Outro administrador precisa confirmar em até 24 horas.',
  },
}

export function WalletActions({
  wallet,
  onChanged,
  dialogs,
}: {
  wallet: S['AdminWallet']
  onChanged: () => void
  dialogs: HTMLElement | null // onde os diálogos são desenhados: fora da linha e dentro do que o SessionGate esconde
}) {
  const [open, setOpen] = useState(false)
  const [reason, setReason] = useState('')
  // O bloqueio para o qual o desbloqueio foi pedido: um bloqueio novo não herda o aviso.
  const [requestedAt, setRequestedAt] = useState<string | null>(null)
  const current = wallet.frozen_at ? 'unfreeze_wallet' : 'freeze_wallet'
  // Fixado na abertura: depois de um bloqueio sem resposta a carteira volta bloqueada, e tentar de novo
  // tem de repetir o bloqueio, não pedir o desbloqueio.
  const [kind, setKind] = useState<keyof typeof texts>(current)
  const { title, text, button } = texts[kind]
  const typed = reason.trim()
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => void (mounted.current = false)
  }, [])
  // Sem a tela, consultar o cliente de novo seria um acesso auditado que ninguém pediu.
  function changed() {
    if (mounted.current) onChanged()
  }
  const act = useAct({
    send: async () => {
      try {
        return (await api.POST('/actions', { body: { kind, wallet_id: wallet.id, reason: typed } })).data!
      } catch (error) {
        // Resultado desconhecido: o pedido pode ter sido executado, então a página é consultada de novo.
        if (error instanceof ApiProblem && (error.code === 'no_response' || error.status >= 500)) changed()
        throw error
      }
    },
    onSuccess: ({ status }) => {
      setOpen(false)
      if (status === 'pending') setRequestedAt(wallet.frozen_at)
      else changed()
    },
  })
  function show() {
    setKind(current)
    setReason('')
    act.reset()
    setOpen(true)
  }
  // Esc e o botão: com o envio em curso o resultado ainda vai aparecer aqui.
  function close() {
    if (!act.busy) setOpen(false)
  }
  function submit(event: FormEvent) {
    event.preventDefault()
    if (typed) act.run()
  }
  return (
    <>
      {/* O nome no rótulo: sem ele, um leitor de tela ouve o mesmo botão em toda carteira. */}
      <Button variant="secondary" className="mt-2" aria-label={`${texts[current].button} ${wallet.name}`} onClick={show}>
        {texts[current].button}
      </Button>
      {/* Sempre na tela: uma região que entra já com o texto não é anunciada por todo leitor de tela. */}
      <span role="status" className="block">
        {requestedAt && requestedAt === wallet.frozen_at && (
          <>
            Pedido enviado. Outro administrador precisa confirmar em até 24 horas.{' '}
            <Link to="/atos" className={`rounded-sm font-medium text-brand underline ${focusRing}`}>
              Atos
            </Link>
          </>
        )}
      </span>
      {/* Fora da linha: o detalhe do ListRow é um <span>, que não aceita <dialog> nem <form>. */}
      {dialogs &&
        createPortal(
          <>
            <Dialog open={open} title={title} onClose={close} closeDisabled={act.busy}>
              <form noValidate onSubmit={submit} className="flex flex-col gap-3">
                {/* Só com o diálogo aberto: fechado, o nome não fica repetido na página. */}
                {open && (
                  <div>
                    <p className="break-words font-medium">{wallet.name}</p>
                    <p className="break-all font-mono">{wallet.id}</p>
                  </div>
                )}
                <p>{text}</p>
                <TextField
                  label="Motivo"
                  required
                  maxLength={500}
                  readOnly={act.busy}
                  value={reason}
                  error={fieldsOf(act.error).reason}
                  onChange={(event) => setReason(event.target.value)}
                />
                <ProblemAlert problem={act.error} />
                <Button type="submit" disabled={!typed || act.busy}>
                  {button}
                </Button>
              </form>
            </Dialog>
            {act.dialog}
          </>,
          dialogs,
        )}
    </>
  )
}
