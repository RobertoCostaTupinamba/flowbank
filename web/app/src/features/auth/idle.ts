// A sessão acaba no servidor 30 minutos depois do último pedido, e consulta automática também é pedido.
// Sem interação, a aba passa a contar como oculta para o TanStack Query, e toda repetição para.
import { focusManager } from '@tanstack/react-query'

const IDLE_MS = 5 * 60_000
// O minuto a mais cobre o pedido que ainda estava a caminho: conferir antes do prazo renovaria a sessão.
const EXPIRED_MS = 31 * 60_000

// De todas as abas, porque a sessão é uma só: duas janelas paradas não podem mantê-la em revezamento.
const KEY = 'flowbank.lastRequest'
let here = 0
export function noteRequest() {
  here = Date.now()
  try {
    localStorage.setItem(KEY, String(here))
  } catch {
    // cheio ou bloqueado: vale só o desta aba
  }
}
function lastRequest() {
  try {
    return Math.max(here, Number(localStorage.getItem(KEY)) || 0)
  } catch {
    return here
  }
}

// Mexer na tela que já estava à frente só a atualiza; voltar a ela também confere a sessão (SessionGate).
let resuming = false
export const isResuming = () => resuming

// `scroll` fica de fora porque a própria página o dispara; `click` e `input` cobrem leitor de tela e ditado.
const gestures = ['keydown', 'pointerdown', 'pointermove', 'wheel', 'touchmove', 'click', 'input']
const returns = ['focus', 'visibilitychange']

export function watchIdle({ onIdle, onExpired }: { onIdle: () => void; onExpired: () => void }) {
  let last = Date.now()
  let idle = false
  // Pelo relógio, e não por um prazo só: o temporizador não anda com o computador suspenso.
  function check() {
    if (Date.now() - lastRequest() >= EXPIRED_MS) onExpired()
    if (idle || Date.now() - last < IDLE_MS) return
    idle = true
    focusManager.setFocused(false)
    onIdle()
  }
  function interact(event: Event) {
    if (document.visibilityState === 'hidden') return
    check()
    last = Date.now()
    if (!idle) return
    idle = false
    resuming = gestures.includes(event.type)
    focusManager.setFocused(undefined)
    resuming = false
  }
  const timer = setInterval(check, 1000)
  const events = [...gestures, ...returns]
  events.forEach((name) => window.addEventListener(name, interact, { passive: true }))
  return () => {
    clearInterval(timer)
    events.forEach((name) => window.removeEventListener(name, interact))
    if (idle) focusManager.setFocused(undefined)
  }
}
