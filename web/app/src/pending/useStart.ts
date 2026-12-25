// A chave nasce aqui, uma vez, e é guardada antes de qualquer envio.
import { useState } from 'react'
import { claim, createPending, type Intent, type Pending } from './store'

export function useStart(userId: string) {
  const [operation, setOperation] = useState<Pending>()
  const [failed, setFailed] = useState(false)
  function start(intent: Intent) {
    try {
      const pending = createPending(userId, intent)
      claim(pending.key)
      setOperation(pending)
    } catch {
      setFailed(true)
    }
  }
  return {
    operation,
    error: failed ? 'Não foi possível guardar o pedido neste navegador. Nada foi enviado.' : undefined,
    start,
  }
}
