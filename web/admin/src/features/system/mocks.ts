import { http, HttpResponse } from 'msw'
import type { components } from '../../schema'

type S = components['schemas']

const status = {
  oldest_unpublished_event_seconds: 0,
  dead_messages: 0,
  last_audit_checkpoint_at: '2026-12-20T12:00:00Z',
  last_reconciliation_at: '2026-12-20T12:00:00Z',
  last_reconciliation_findings: 0,
} satisfies S['SystemStatus']

export const handlers = [http.get('*/v1/system-status', () => HttpResponse.json(status))]
