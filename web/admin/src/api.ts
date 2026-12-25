import { createClient } from '@flowbank/shared/api'
import type { paths } from './schema'

export const api = createClient<paths>('/v1')
