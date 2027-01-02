import { useRef, useState } from 'react'

// Envio que leva senha ou código. Ao contrário de useMutation, não guarda a função nem o corpo em
// cache nenhum: terminada a tentativa, sobram o resultado e a mensagem de erro.
export function useAttempt<T>({
  send,
  onSuccess,
  onError,
  onSettled,
}: {
  send: () => Promise<T>
  onSuccess?: (data: T) => unknown
  onError?: (error: unknown) => unknown
  onSettled?: (error: unknown) => unknown
}) {
  const [state, setState] = useState<{ isPending: boolean; isSuccess: boolean; data?: T; error: unknown }>(idle)
  const running = useRef(false)

  async function mutate() {
    if (running.current) return
    running.current = true
    setState({ ...idle, isPending: true })
    try {
      const data = await send()
      setState({ ...idle, isSuccess: true, data })
      onSettled?.(null)
      onSuccess?.(data)
    } catch (error) {
      setState({ ...idle, error })
      onSettled?.(error)
      onError?.(error)
    } finally {
      running.current = false
    }
  }

  return { ...state, mutate: () => void mutate(), reset: () => setState(idle) }
}

const idle = { isPending: false, isSuccess: false, data: undefined, error: null }
