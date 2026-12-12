import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, expect, it, vi } from 'vitest'
import { interactiveFixtureApi, stack } from '../../dashboard/live-fixtures'
import ContainerConsole from './ContainerConsole.vue'

const terminal = vi.hoisted(() => ({
  write: vi.fn(), focus: vi.fn(), dispose: vi.fn(), fit: vi.fn(), disconnect: vi.fn(),
  input: (() => {}) as (data: string) => void, resize: (() => {}) as (size: { rows: number; cols: number }) => void,
}))
vi.mock('@xterm/xterm', () => ({
  Terminal: class {
    rows = 24
    cols = 80
    open = vi.fn()
    loadAddon = vi.fn()
    write = terminal.write
    focus = terminal.focus
    dispose = terminal.dispose
    onData(handler: typeof terminal.input) { terminal.input = handler }
    onResize(handler: typeof terminal.resize) { terminal.resize = handler }
  },
}))
vi.mock('@xterm/addon-fit', () => ({ FitAddon: class { fit = terminal.fit } }))
enableAutoUnmount(afterEach)
afterEach(() => { vi.clearAllMocks(); vi.unstubAllGlobals() })

async function show() {
  const api = interactiveFixtureApi([stack])
  const container = (await api.listContainers(stack.id))[0]!
  const socket = { readyState: WebSocket.OPEN, close: vi.fn(), send: vi.fn() } as unknown as WebSocket
  vi.stubGlobal('ResizeObserver', class {
    constructor(readonly resize: () => void) {}
    observe() { this.resize() }
    disconnect = terminal.disconnect
  })
  const openTerminal = vi.fn(() => socket)
  const execContainer = vi.fn(api.execContainer)
  const wrapper = mount(ContainerConsole, { props: { api: { openTerminal, execContainer }, container } })
  const click = async (name: string) => {
    await wrapper.findAll('button').find(item => item.text() === name)!.trigger('click')
    await vi.dynamicImportSettled()
    await flushPromises()
  }
  return { wrapper, click, openTerminal, execContainer, socket }
}

it('preserves argv boundaries and renders output, non-zero status and failures', async () => {
  const { wrapper, click, execContainer } = await show()
  await wrapper.get('input').setValue('echo')
  await click('Add argument')
  await wrapper.findAll('input')[1]!.setValue('two words')
  await click('Add argument')
  await wrapper.get('[aria-label="Remove argument 2"]').trigger('click')
  execContainer.mockResolvedValueOnce({ exit_code: 1, stdout: 'out', stderr: 'err' })
  await wrapper.get('form').trigger('submit'); await flushPromises()
  expect(execContainer).toHaveBeenCalledWith(stack.id, 'container-1', ['echo', 'two words'], expect.any(String))
  expect(wrapper.get('[role=status]').text()).toBe('Exit code 1')
  expect(wrapper.get('[aria-label="Standard output"]').text()).toBe('out')
  expect(wrapper.get('[aria-label="Standard error"]').text()).toBe('err')
  execContainer.mockRejectedValueOnce(new Error('Invalid command'))
  await wrapper.get('form').trigger('submit'); await flushPromises()
  expect(wrapper.get('[role=alert]').text()).toBe('Invalid command')
  await click('Close console')
  expect(wrapper.emitted('close')).toHaveLength(1)
})

it('connects an interactive terminal, forwards data and resize and cleans up', async () => {
  const { wrapper, click, openTerminal, socket } = await show()
  await click('Open terminal')
  expect(openTerminal).toHaveBeenCalledWith(stack.id, 'container-1', 24, 80, [])
  socket.onopen!(new Event('open'))
  expect(terminal.focus).toHaveBeenCalled()
  expect(terminal.fit).toHaveBeenCalledTimes(2)
  terminal.input('ls')
  expect(socket.send).toHaveBeenCalledWith(new TextEncoder().encode('ls'))
  terminal.resize({ rows: 30, cols: 90 })
  expect(socket.send).toHaveBeenCalledWith('{"type":"resize","rows":30,"cols":90}')
  socket.onmessage!(new MessageEvent('message', { data: new Uint8Array([10]).buffer }))
  expect(terminal.write).toHaveBeenCalledWith(new Uint8Array([10]))
  socket.onclose!(new CloseEvent('close', { code: 1008, reason: 'Not available' }))
  await flushPromises()
  expect(wrapper.text()).toContain('Not available')
  await click('Close terminal')
  expect(socket.close).toHaveBeenCalled()
  expect(terminal.dispose).toHaveBeenCalled()
  expect(terminal.disconnect).toHaveBeenCalled()
  await click('Open terminal')
  wrapper.unmount()
  expect(socket.close).toHaveBeenCalledTimes(2)
})

it('reports a failed connection and allows a retry', async () => {
  const { wrapper, click, openTerminal } = await show()
  openTerminal.mockImplementationOnce(() => { throw new Error('Offline') })
  await click('Open terminal')
  expect(wrapper.text()).toContain('Offline')
  await click('Open terminal')
  expect(wrapper.text()).toContain('connecting')
})

it('only sends the executable and arguments through the URL after an explicit choice', async () => {
  const { wrapper, click, openTerminal } = await show()
  await wrapper.get('input').setValue(' /bin/bash ')
  await click('Add argument')
  await wrapper.findAll('input')[1]!.setValue('two words')
  await click('Open terminal')
  expect(openTerminal).toHaveBeenCalledWith(stack.id, 'container-1', 24, 80, [])
  await click('Close terminal')
  expect(wrapper.text()).toContain('Never include secrets')
  await wrapper.get('input[type="checkbox"]').setValue(true)
  await click('Open terminal')
  expect(openTerminal).toHaveBeenLastCalledWith(stack.id, 'container-1', 24, 80, ['/bin/bash', 'two words'])
})
