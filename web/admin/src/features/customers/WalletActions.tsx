import { Button, Dialog, focusRing, ProblemAlert, TextField } from '@flowbank/shared/components'
import { ApiProblem, fieldsOf } from '@flowbank/shared/problem'
import { useState, type FormEvent } from 'react'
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

export function WalletActions({ wallet, onChanged }: { wallet: S['AdminWallet']; onChanged: () => void }) {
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
  const act = useAct({
    send: async () => {
      try {
        return (await api.POST('/actions', { body: { kind, wallet_id: wallet.id, reason: typed } })).data!
      } catch (error) {
        // Resultado desconhecido: o pedido pode ter sido executado, então a página é consultada de novo.
        if (error instanceof ApiProblem && (error.code === 'no_response' || error.status >= 500)) onChanged()
        throw error
      }
    },
    onSuccess: ({ status }) => {
      setOpen(false)
      if (status === 'pending') setRequestedAt(wallet.frozen_at)
      else onChanged()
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
      <Button variant="secondary" className="mt-2" onClick={show}>
        {texts[current].button}
      </Button>
      {requestedAt && requestedAt === wallet.frozen_at && (
        <span role="status" className="block">
          Pedido enviado. Outro administrador precisa confirmar em até 24 horas.{' '}
          <Link to="/atos" className={`rounded-sm font-medium text-brand underline ${focusRing}`}>
            Atos
          </Link>
        </span>
      )}
      {/* Fora da linha: o detalhe do ListRow é um <span>, que não aceita <dialog> nem <form>. */}
      {createPortal(
        <Dialog open={open} title={title} onClose={close} closeDisabled={act.busy}>
          <form noValidate onSubmit={submit} className="flex flex-col gap-3">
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
        </Dialog>,
        document.body,
      )}
      {createPortal(act.dialog, document.body)}
    </>
  )
}
