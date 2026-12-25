const timeZone = 'America/Sao_Paulo'
const date = { day: '2-digit', month: '2-digit', year: 'numeric' } as const
const dateTime = new Intl.DateTimeFormat('pt-BR', { ...date, hour: '2-digit', minute: '2-digit', timeZone })
const day = new Intl.DateTimeFormat('pt-BR', { ...date, timeZone })
// "2026-12-25" (business_day) é meia-noite UTC para o JavaScript: convertido, voltaria um dia.
const plainDay = new Intl.DateTimeFormat('pt-BR', { ...date, timeZone: 'UTC' })

export const formatDateTime = (iso: string) => dateTime.format(new Date(iso))
export const formatDate = (iso: string) => (iso.length === 10 ? plainDay : day).format(new Date(iso))
