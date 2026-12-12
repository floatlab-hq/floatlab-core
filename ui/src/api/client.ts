import { createApiClient } from '@floatlab/client'

export type TerminalApi = {
  openTerminal(stack: string, container: string, rows: number, cols: number, command?: string[]): WebSocket
}

export function browserApi(token?: string) {
  const baseUrl = new URL('/api/v1', window.location.origin)
  return {
    ...createApiClient({ baseUrl: baseUrl.href, token }),
    openTerminal(stack: string, container: string, rows: number, cols: number, command: string[] = []) {
      if (!token) throw new Error('Sign in to open a terminal.')
      const endpoint = new URL(`${baseUrl.href}/stacks/${encodeURIComponent(stack)}/containers/${encodeURIComponent(container)}/terminal`)
      endpoint.protocol = baseUrl.protocol === 'https:' ? 'wss:' : 'ws:'
      endpoint.search = new URLSearchParams({ rows: String(rows), cols: String(cols) }).toString()
      for (const arg of command) endpoint.searchParams.append('command', arg)
      return new WebSocket(endpoint, ['floatlab.terminal.v1', `bearer.${token}`])
    },
  }
}
