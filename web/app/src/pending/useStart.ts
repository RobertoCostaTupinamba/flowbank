// A chave nasce aqui, uma vez, e é guardada antes de qualquer envio.
import { useState } from 'react'
import { claim, savePending, type Pending } from './store'

type Intent = Pending extends infer P ? (P extends Pending ? Pick<P, 'route' | 'body'> : never) : never

export function useStart(userId: string) {
  const [operation, setOperation] = useState<Pending>()
  const [failed, setFailed] = useState(false)
  function start(intent: Intent) {
    const pending = { ...intent, key: crypto.randomUUID(), sentAt: 0 } as Pending
    const release = claim(pending.key)
    try {
      savePending(userId, pending)
    } catch {
      release()
      return setFailed(true)
    }
    setOperation(pending)
  }
  return {
    operation,
    error: failed ? 'Não foi possível guardar o pedido neste navegador. Nada foi enviado.' : undefined,
    start,
  }
}
