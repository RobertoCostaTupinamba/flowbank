import { act, fireEvent, screen } from '@testing-library/react'
import { delay, http, HttpResponse } from 'msw'
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { listPending } from '../../pending/store'
import { click, open, server, storeFromOtherTab, type, wait } from '../../test/app'
import { me } from '../auth/mocks'
import { transaction } from '../transactions/mocks'
import { wallet } from '../wallets/mocks'

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterAll(() => server.close())
beforeEach(() => {
  localStorage.clear()
  vi.useFakeTimers()
})
afterEach(() => {
  server.resetHandlers()
  vi.useRealTimers()
})

const recipient = '019b5170-0a00-7000-8000-000000000002'
type Post = { key: string | null; body: unknown }

const problem =
  (status: number, code: string, title: string, extra: object = {}) =>
  () =>
    HttpResponse.json({ status, code, title, ...extra }, { status })
function serve(...replies: (() => Response)[]) {
  const posts: Post[] = []
  server.use(
    http.post('*/v1/transfers', async ({ request }) => {
      posts.push({ key: request.headers.get('Idempotency-Key'), body: await request.json() })
      const reply = replies[posts.length - 1] // acabaram: o servidor conclui
      return reply ? reply() : HttpResponse.json(transaction, { status: 201 })
    }),
    http.get('*/v1/transactions', () => HttpResponse.json({ items: [], next_cursor: null })),
  )
  return posts
}
const heading = (name: string) => screen.getByRole('heading', { level: 1, name })
async function toReview(amount = '15,00') {
  open('/transferir')
  await wait(10)
  type('Código da carteira de destino', `  ${recipient}  `)
  await click('Continuar')
  await wait(10)
  type('Valor', amount)
  await click('Continuar')
  await click('Continuar') // descrição é opcional
}
async function confirm() {
  await click('Transferir')
  await wait(10)
}

describe('transferir', () => {
  it('sem carteira, convida a criar uma', async () => {
    server.use(http.get('*/v1/wallets', () => HttpResponse.json({ items: [] })))
    open('/transferir')
    await wait(10)
    expect(screen.getByRole('link', { name: 'Criar carteira' }).getAttribute('href')).toBe('/carteiras')
  })

  it('uma pergunta por vez, até o comprovante', async () => {
    const posts = serve()
    let lookups = 0
    server.use(
      http.get('*/v1/recipients/:id', () => {
        lookups++
        return HttpResponse.json({ wallet_id: recipient, display_name: 'Bruno Fictício' })
      }),
    )
    open('/transferir')
    await wait(10)
    expect(heading('Para quem você quer transferir?')).toBeTruthy()
    type('Código da carteira de destino', recipient)
    await click('Continuar')
    await wait(10)
    expect(heading('Qual o valor?')).toBeTruthy()
    // O foco não fica no campo anterior nem o texto passa adiante.
    expect((screen.getByLabelText('Valor') as HTMLInputElement).value).toBe('')
    expect(screen.getByText(/Bruno Fictício/)).toBeTruthy()
    type('Valor', '15,00')
    await click('Continuar')
    type('Descrição (opcional)', ' Almoço ')
    await click('Continuar')
    expect(heading('Confirme a transferência')).toBeTruthy()
    expect(posts).toEqual([])
    await confirm()
    expect(posts).toHaveLength(1)
    expect(posts[0]!.body).toEqual({
      source_wallet_id: wallet.id,
      destination_wallet_id: recipient,
      amount_cents: 1500,
      description: 'Almoço',
    })
    expect(posts[0]!.key).toMatch(/^[0-9a-f-]{36}$/)
    expect(heading('Transferência concluída')).toBeTruthy()
    expect(screen.getByRole('link', { name: 'Ver transação' }).getAttribute('href')).toBe(`/transacoes/${transaction.id}`)
    expect(listPending(me.id)).toEqual([])
    await wait(120_000)
    expect(lookups).toBe(1)
  })

  it.each([
    ['0,29', 29],
    ['1,15', 115],
    ['4,35', 435],
  ])('%s sai como %i centavos', async (text, cents) => {
    const posts = serve()
    await toReview(text)
    await confirm()
    expect(posts[0]!.body).toMatchObject({ amount_cents: cents })
  })

  it.each(['', '0', '1,234'])('o valor "%s" não passa', async (amount) => {
    await toReview(amount)
    expect(heading('Qual o valor?')).toBeTruthy()
    expect(screen.getByRole('alert').textContent).toContain('Digite um valor')
  })

  it('entre carteiras próprias não consulta destinatário; a bloqueada não envia', async () => {
    const savings = { ...wallet, id: '019b5170-0a00-7000-8000-000000000003', name: 'Reserva' }
    const frozen = { ...wallet, id: '019b5170-0a00-7000-8000-000000000004', name: 'Parada', frozen: true }
    server.use(http.get('*/v1/wallets', () => HttpResponse.json({ items: [wallet, savings, frozen] })))
    const posts = serve()
    open('/transferir')
    await wait(10)
    expect(heading('De qual carteira?')).toBeTruthy()
    expect(screen.getByRole<HTMLInputElement>('radio', { name: /Parada/ }).disabled).toBe(true)
    await click(/Principal/, 'radio')
    await click('Continuar')
    await click(/Reserva/, 'radio')
    await click('Continuar')
    type('Valor', '1,00')
    await click('Continuar')
    await click('Continuar')
    await confirm()
    expect(posts[0]!.body).toMatchObject({ destination_wallet_id: savings.id })
  })

  // I4: a resposta de uma consulta que a pessoa já deixou para trás.
  it.each([
    [
      'voltar e trocar a origem',
      async () => {
        await click('Voltar')
        await click(/Reserva/, 'radio')
      },
      'De qual carteira?',
    ],
    ['editar o código', async () => type('Código da carteira de destino', recipient.replace(/2$/, '9')), 'Para quem você quer transferir?'],
    ['escolher uma carteira própria', async () => click(/Reserva/, 'radio'), 'Para quem você quer transferir?'],
  ])('resposta do destinatário depois de %s é descartada', async (_name, change, title) => {
    const savings = { ...wallet, id: '019b5170-0a00-7000-8000-000000000003', name: 'Reserva' }
    let status = 200
    server.use(
      http.get('*/v1/wallets', () => HttpResponse.json({ items: [wallet, savings] })),
      http.get('*/v1/recipients/:id', async () => {
        await delay(500)
        return HttpResponse.json(
          { wallet_id: recipient, display_name: 'Bruno Fictício', status, code: 'not_found', title: 'x' },
          { status },
        )
      }),
    )
    for (status of [200, 404]) {
      const { unmount } = open('/transferir')
      await wait(10)
      await click(/Principal/, 'radio')
      await click('Continuar')
      type('Código da carteira de destino', recipient)
      await click('Continuar')
      await wait(100)
      await change()
      await wait(1_000)
      expect(heading(title)).toBeTruthy()
      expect(screen.queryByRole('alert')).toBeNull()
      expect(screen.getByRole<HTMLButtonElement>('button', { name: 'Continuar' }).disabled).toBe(false)
      unmount()
    }
  })

  it.each([
    ['nao-e-um-codigo', 'Confira o código'],
    [wallet.id, 'diferente da origem'],
  ])('destino "%s" é recusado antes de consultar', async (code, message) => {
    server.use(http.get('*/v1/recipients/:id', () => HttpResponse.error()))
    open('/transferir')
    await wait(10)
    type('Código da carteira de destino', code)
    await click('Continuar')
    expect(screen.getByRole('alert').textContent).toContain(message)
  })

  it('destino desconhecido e limite de tentativas são explicados no campo', async () => {
    let calls = 0
    server.use(
      http.get('*/v1/recipients/:id', () =>
        ++calls === 1
          ? problem(404, 'not_found', 'Não encontrado.')()
          : HttpResponse.json(
              { status: 429, code: 'rate_limited', title: 'Muitas tentativas.' },
              { status: 429, headers: { 'Retry-After': '30' } },
            ),
      ),
    )
    open('/transferir')
    await wait(10)
    type('Código da carteira de destino', recipient)
    await click('Continuar')
    await wait(10)
    expect(screen.getByRole('alert').textContent).toContain('Não encontramos')
    await click('Continuar')
    await wait(10)
    expect(screen.getByRole('alert').textContent).toContain('30 s')
    await wait(120_000)
    expect(calls).toBe(2)
  })

  it('armazenamento que recusa gravar: não envia e avisa', async () => {
    const posts = serve()
    await toReview()
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new DOMException('cheio', 'QuotaExceededError')
    })
    await confirm()
    expect(screen.getByRole('alert').textContent).toContain('Nada foi enviado')
    expect(posts).toEqual([])
    expect(heading('Confirme a transferência')).toBeTruthy()
  })

  it('sem resposta: avisa, e nenhum caminho gera outra chave', async () => {
    const posts = serve(
      () => HttpResponse.error(),
      () => HttpResponse.error(),
      () => HttpResponse.error(),
      () => HttpResponse.error(),
    )
    await toReview()
    await confirm()
    await wait(8_000)
    expect(posts).toHaveLength(4)
    expect(heading('Não sabemos se a operação foi concluída')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /Transferir|Continuar|Voltar/ })).toBeNull()
    await click('Verificar')
    await wait(20_000)
    await click('Enviar de novo')
    await wait(10)
    expect(posts).toHaveLength(5)
    expect(new Set(posts.map((p) => p.key)).size).toBe(1)
    expect(heading('Transferência concluída')).toBeTruthy()
  })

  it('fechar a tela no meio mantém a chave e não mostra a operação duas vezes', async () => {
    const posts = serve(() => HttpResponse.error())
    const { router } = open('/transferir')
    await wait(10)
    type('Código da carteira de destino', recipient)
    await click('Continuar')
    await wait(10)
    type('Valor', '2,00')
    await click('Continuar')
    await click('Continuar')
    await confirm()
    expect(screen.queryByRole('region', { name: 'Operações pendentes' })).toBeNull()
    await act(() => router.navigate('/carteiras'))
    expect(screen.getByRole('region', { name: 'Operações pendentes' })).toBeTruthy()
    await wait(10_000)
    // A repetição que já corria termina e conclui com a mesma chave.
    expect(new Set(posts.map((p) => p.key)).size).toBe(1)
    expect(screen.getByRole('region', { name: 'Operações pendentes' }).textContent).toContain('concluída')
  })

  it('acima do teto pede o código e envia de novo com a mesma chave', async () => {
    const posts = serve(problem(403, 'step_up_required', 'Confirme.'))
    let code = ''
    server.use(
      http.post('*/v1/sessions/current/step-up', async ({ request }) => {
        code = ((await request.json()) as { code: string }).code
        return HttpResponse.json({ stage: 'full' })
      }),
    )
    await toReview('1.500,00')
    await confirm()
    expect(screen.getByRole('dialog', { name: 'Confirme sua identidade' })).toBeTruthy()
    fireEvent.change(screen.getByLabelText('Código de 6 dígitos'), { target: { value: '123456' } })
    await click('Confirmar')
    await wait(10)
    expect(code).toBe('123456')
    expect(posts).toHaveLength(2)
    expect(posts[1]!.key).toBe(posts[0]!.key)
    expect(heading('Transferência concluída')).toBeTruthy()
  })

  it('cancelar o código não gera outra chave', async () => {
    const posts = serve(problem(403, 'step_up_required', 'Confirme.'), problem(403, 'step_up_required', 'Confirme.'))
    await toReview('1.500,00')
    await confirm()
    await click('Cancelar')
    expect(listPending(me.id)).toHaveLength(1)
    await click('Digitar o código')
    expect(screen.getByRole('dialog', { name: 'Confirme sua identidade' })).toBeTruthy()
    expect(posts).toHaveLength(1)
  })

  it.each([
    [400, 'invalid_request', 'Pedido inválido.'],
    [404, 'not_found', 'Carteira não encontrada.'],
    [409, 'reversal_exists', 'Já existe.'],
    [422, 'insufficient_funds', 'Saldo insuficiente.'],
    [422, 'daily_limit_exceeded', 'Passa do limite diário.'],
    [422, 'wallet_frozen', 'Carteira bloqueada.'],
    [422, 'idempotency_key_reused', 'Chave já usada.'],
    [403, 'cross_origin', 'Pedido de outro site.'],
  ])('%i %s mostra a mensagem e encerra', async (status, code, title) => {
    serve(problem(status, code, title))
    await toReview()
    await confirm()
    expect(heading('Transferência recusada')).toBeTruthy()
    expect(screen.getByRole('alert').textContent).toContain(title)
    expect(listPending(me.id)).toEqual([])
    await click('Nova transferência')
    expect(heading('Para quem você quer transferir?')).toBeTruthy()
  })

  it('resposta fora da tabela não é recusa: mantém a chave e não libera outra', async () => {
    serve(problem(413, 'x', 'Grande demais.'))
    await toReview()
    await confirm()
    expect(heading('Não sabemos se a operação foi concluída')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Nova transferência' })).toBeNull()
    expect(listPending(me.id)).toHaveLength(1)
  })

  it.each([
    ['sem segundo fator, conta o teto dele', {}, ['ainda restam R$ 985,00', 'Sem o segundo fator, o teto é R$ 1.000,00 por dia.']],
    [
      'com ele, conta o limite diário',
      { second_factor_enabled: true, second_factor_trusted_at: '2026-01-01T00:00:00Z' },
      ['ainda restam R$ 4.985,00'],
    ],
  ])('daily_limit_exceeded diz quando o limite se renova e quanto resta: %s', async (_name, over, texts) => {
    serve(problem(422, 'daily_limit_exceeded', 'Esta transferência passa do seu limite diário.'))
    server.use(http.get('*/v1/me', () => HttpResponse.json({ ...me, ...over })))
    await toReview('6.000,00')
    await confirm()
    const shown = screen.getByRole('main').textContent!.replace(/\u00a0/g, ' ')
    for (const text of ['O limite se renova à meia-noite, no horário de Brasília.', ...texts]) expect(shown).toContain(text)
  })

  it('outra recusa não fala do limite', async () => {
    serve(problem(422, 'insufficient_funds', 'Saldo insuficiente.'))
    await toReview()
    await confirm()
    expect(screen.queryByText(/meia-noite|ainda restam/)).toBeNull()
  })

  it('recusa por limite encontrada pela consulta diz o mesmo', async () => {
    serve()
    server.use(
      http.post('*/v1/transfers', () => HttpResponse.error()),
      http.get('*/v1/transactions', () =>
        HttpResponse.json({ items: [{ ...transaction, status: 'rejected', rejection_code: 'daily_limit_exceeded' }], next_cursor: null }),
      ),
    )
    await toReview()
    await confirm()
    await wait(8_000)
    await click('Verificar')
    await wait(10)
    expect(heading('Transferência recusada')).toBeTruthy()
    expect(screen.getByText(/se renova à meia-noite/)).toBeTruthy()
    expect(screen.getByText(/ainda restam/)).toBeTruthy()
  })

  it('second_factor_too_new serve a quem ligou e a quem trocou, e diz quando o teto acaba', async () => {
    serve(problem(403, 'second_factor_too_new', 'Seu segundo fator foi ligado há menos de 24 horas.'))
    server.use(
      http.get('*/v1/me', () =>
        HttpResponse.json({ ...me, second_factor_enabled: true, second_factor_trusted_at: '2026-12-26T15:30:00Z' }),
      ),
    )
    await toReview('1.500,00')
    await confirm()
    expect(screen.getByRole('alert').textContent!.replace(/\u00a0/g, ' ')).toBe(
      'Seu segundo fator foi ligado ou trocado há menos de 24 horas. Até completar esse prazo, você pode enviar até R$ 1.000,00 por dia.',
    )
    expect(screen.getByText(/O teto acaba em 26\/12\/2026/)).toBeTruthy()
  })

  it('second_factor_required leva a ligar o segundo fator', async () => {
    serve(problem(403, 'second_factor_required', 'Ligue o segundo fator.'))
    await toReview('1.500,00')
    await confirm()
    expect(screen.getByRole('link', { name: 'Ligar o segundo fator' }).getAttribute('href')).toBe('/seguranca/segundo-fator')
  })

  it('401 pede para entrar de novo e mantém a pendência', async () => {
    serve(problem(401, 'unauthenticated', 'Sessão vencida.'))
    await toReview()
    await confirm()
    expect(screen.getByRole('link', { name: 'Entrar de novo' })).toBeTruthy()
    expect(listPending(me.id)).toHaveLength(1)
  })

  it('avisa quando já há um envio igual sem resposta', async () => {
    serve()
    storeFromOtherTab(me.id, {
      body: { source_wallet_id: wallet.id, destination_wallet_id: recipient, amount_cents: 1500 },
    })
    await toReview()
    expect(screen.getByText(/Já há um envio igual/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Transferir outra vez' })).toBeTruthy()
  })
})
