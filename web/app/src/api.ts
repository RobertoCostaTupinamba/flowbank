import { createClient } from '@flowbank/shared/api'
import type { paths } from './schema'

export const api = createClient<paths>(new URL('/v1', location.origin).href)
