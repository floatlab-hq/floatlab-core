import { createApiClient } from '@floatlab/client'
import { expect, it } from 'vitest'

it.each(['getBackupConfig', 'getStackConfig'] as const)('returns Compose text and readable failures for %s', async method => {
  const api = createApiClient({ baseUrl: 'https://lab.invalid', fetch: async url => String(url).endsWith('missing') || String(url).includes('/missing/')
    ? new Response(JSON.stringify({ message: 'Missing configuration', status: 404 }), { status: 404 })
    : new Response('services: {}', { headers: { 'Content-Type': 'application/yaml' } }) })
  await expect(api[method]('app')).resolves.toBe('services: {}')
  await expect(api[method]('missing')).rejects.toMatchObject({ message: 'Missing configuration', status: 404 })
})
