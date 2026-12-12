import { afterEach, expect, it, vi } from 'vitest'
import { browserApi } from './client'

afterEach(() => vi.unstubAllGlobals())

it.each([['https:', 'wss:'], ['http:', 'ws:']])('opens same-origin terminal sessions over %s without credentials in URLs', (scheme, socket) => {
  const connect = vi.fn(class {})
  vi.stubGlobal('window', { location: { origin: `${scheme}//lab.test:8900` } })
  vi.stubGlobal('WebSocket', connect)
  expect(() => browserApi().openTerminal('app', 'web', 10, 20)).toThrow('Sign in')
  browserApi('session').openTerminal('app one', 'web/2', 10, 20)
  expect(connect.mock.calls).toHaveLength(1)
  const [url, protocols] = connect.mock.calls[0] as unknown as [URL, string[]]
  expect(url.href).toBe(`${socket}//lab.test:8900/api/v1/stacks/app%20one/containers/web%2F2/terminal?rows=10&cols=20`)
  expect(protocols).toEqual(['floatlab.terminal.v1', 'bearer.session'])
})

it('encodes every terminal command argument as a separate query parameter', () => {
  const connect = vi.fn(class {})
  vi.stubGlobal('WebSocket', connect)
  const argv = ['/bin/bash', '-c', 'echo hello & world', '']
  browserApi('session').openTerminal('app', 'web', 24, 80, argv)
  const [url] = connect.mock.calls[0] as unknown as [URL]
  expect(url.searchParams.getAll('command')).toEqual(argv)
  expect(url.href).not.toContain('session')
})
