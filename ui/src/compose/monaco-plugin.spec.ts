import { flushPromises } from '@vue/test-utils'
import type { editor } from 'monaco-editor/esm/vs/editor/editor.api.js'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { attachComposeLanguage } from './monaco-plugin'

const mocks = vi.hoisted(() => ({
  completion: vi.fn(), hover: vi.fn(), lenses: vi.fn(), command: vi.fn(), markers: vi.fn(),
  notify: vi.fn(), request: vi.fn(), diagnostics: vi.fn(), listen: vi.fn(), disconnect: vi.fn(), dispose: vi.fn(),
}))

vi.mock('monaco-editor/esm/vs/editor/editor.api.js', () => ({
  editor: { registerCommand: mocks.command, setModelMarkers: mocks.markers },
  languages: { registerCompletionItemProvider: mocks.completion, registerHoverProvider: mocks.hover,
    registerCodeLensProvider: mocks.lenses, CompletionItemKind: { Property: 9 }, CompletionItemInsertTextRule: { InsertAsSnippet: 4 } },
  MarkerSeverity: { Error: 8, Warning: 4, Info: 2 },
}))

vi.mock('./worker-connection', () => ({
  startComposeWorker: () => ({ worker, connection: { sendRequest: mocks.request, sendNotification: mocks.notify,
    onNotification: mocks.diagnostics, listen: mocks.listen, dispose: mocks.disconnect } }),
}))

let worker: TestWorker
class TestWorker extends EventTarget {
  terminate = vi.fn()
}

beforeEach(() => {
  vi.resetAllMocks()
  worker = new TestWorker()
  for (const register of [mocks.completion, mocks.hover, mocks.lenses, mocks.command]) register.mockReturnValue({ dispose: mocks.dispose })
  mocks.request.mockResolvedValue(null)
  mocks.notify.mockResolvedValue(undefined)
})

function fixture() {
  const uri = 'file:///draft/compose.yaml'
  const source = 'services:\n  app:\n    image: alpine\n'
  const model = {
    uri: { scheme: 'file', path: '/draft/compose.yaml', toString: () => uri },
    getValue: vi.fn(() => source), getVersionId: vi.fn(() => 2),
    getLineContent: vi.fn(() => '    image: alpine'),
    getWordUntilPosition: vi.fn(() => ({ startColumn: 5, endColumn: 5 })), getPositionAt: () => ({ lineNumber: 2, column: 3 }),
    onDidChangeContent: vi.fn<(listener: () => void) => { dispose(): void }>().mockReturnValue({ dispose: mocks.dispose }),
    onWillDispose: vi.fn<(listener: () => void) => { dispose(): void }>().mockReturnValue({ dispose: mocks.dispose }),
  }
  const options = { onAction: vi.fn(), isReadOnly: vi.fn(() => false), onDiagnostics: vi.fn(), onUnavailable: vi.fn() }
  const plugin = attachComposeLanguage(model as unknown as editor.ITextModel, options)
  return { model, options, plugin, uri, source }
}

describe('Monaco Compose plugin', () => {
  it('synchronizes a model, applies its diagnostics, and provides only its completion, hover, and actions', async () => {
    const { model, options, plugin, uri, source } = fixture()
    await flushPromises()
    expect(mocks.notify).toHaveBeenCalledWith('textDocument/didOpen', { textDocument: { uri, languageId: 'yaml', version: 2, text: source } })
    model.getVersionId.mockReturnValue(3)
    model.getValue.mockReturnValue(source.replace('alpine', 'nginx'))
    vi.mocked(model.onDidChangeContent).mock.lastCall?.[0]()
    expect(mocks.notify).toHaveBeenLastCalledWith('textDocument/didChange', {
      textDocument: { uri, version: 3 }, contentChanges: [{ text: source.replace('alpine', 'nginx') }],
    })
    const range = { start: { line: 2, character: 4 }, end: { line: 2, character: 9 } }
    const diagnostics = [{ range, severity: 1, message: 'Invalid property' }]
    const [, publish] = mocks.diagnostics.mock.lastCall!
    publish({ uri, version: 2, diagnostics })
    publish({ uri: 'file:///other/compose.yaml', version: 3, diagnostics })
    expect(options.onDiagnostics).not.toHaveBeenCalled()
    publish({ uri, version: 3, diagnostics })
    expect(options.onDiagnostics).toHaveBeenCalledWith(diagnostics)
    expect(mocks.markers).toHaveBeenCalledWith(model, 'floatlab-compose', [expect.objectContaining({ startLineNumber: 3, startColumn: 5, severity: 8 })])

    const position = { lineNumber: 3, column: 5 }, token = { isCancellationRequested: false }
    const [selector, completions] = mocks.completion.mock.lastCall!
    expect(selector).toEqual({ language: 'yaml', scheme: 'file', pattern: '**/draft/compose.yaml' })
    expect(await completions.provideCompletionItems({}, position, {}, token)).toBeUndefined()
    mocks.request.mockResolvedValueOnce({ items: [{ label: 'image', kind: 10 }] })
    expect(await completions.provideCompletionItems(model, position, {}, token)).toMatchObject({ suggestions: [{ label: 'image', kind: 9 }] })
    expect(mocks.request).toHaveBeenLastCalledWith('textDocument/completion', { textDocument: { uri }, position: { line: 2, character: 4 } })

    const [, hover] = mocks.hover.mock.lastCall!
    mocks.request.mockResolvedValueOnce({ contents: { kind: 'markdown', value: 'Container image' }, range })
    expect(await hover.provideHover(model, position, token)).toMatchObject({ contents: [{ value: 'Container image' }] })
    const [, lenses] = mocks.lenses.mock.lastCall!
    const [action] = lenses.provideCodeLenses(model).lenses[0].command.arguments
    const [, command] = mocks.command.mock.lastCall!
    command(undefined, action)
    expect(options.onAction).toHaveBeenCalledWith(action)
    options.isReadOnly.mockReturnValue(true)
    expect(lenses.provideCodeLenses(model)).toBeUndefined()
    command(undefined, action)
    expect(options.onAction).toHaveBeenCalledOnce()
    plugin.dispose()
  })

  it.each(['x-fl', 'x-fl-', 'x-fl-auto-u'])('replaces the entire %s key prefix when the server omits the edit range', async prefix => {
    const { model, plugin } = fixture()
    await flushPromises()
    const line = `    ${prefix}`
    const column = line.length + 1
    model.getLineContent.mockReturnValue(line)
    model.getWordUntilPosition.mockReturnValue({ startColumn: line.lastIndexOf('-') + 2, endColumn: column })
    mocks.request.mockResolvedValueOnce({ items: [{ label: 'x-fl-auto-upgrade', kind: 10, insertText: 'x-fl-auto-upgrade: ' }] })
    const [, completions] = mocks.completion.mock.lastCall!
    const { suggestions } = await completions.provideCompletionItems(model, { lineNumber: 3, column }, {}, { isCancellationRequested: false })
    const { range, insertText } = suggestions[0]
    expect(line.slice(0, range.startColumn - 1) + insertText + line.slice(range.endColumn - 1)).toBe('    x-fl-auto-upgrade: ')
    plugin.dispose()
  })

  it('ignores in-flight completions after worker failure and disposes registrations with the model', async () => {
    const { model, options, plugin } = fixture()
    await flushPromises()
    let resolve!: (value: unknown) => void
    mocks.request.mockReturnValueOnce(new Promise(done => { resolve = done }))
    const [, completions] = mocks.completion.mock.lastCall!
    const pending = completions.provideCompletionItems(model, { lineNumber: 3, column: 5 }, {}, { isCancellationRequested: false })
    worker.dispatchEvent(new Event('error'))
    resolve({ items: [{ label: 'image' }] })
    expect(await pending).toBeUndefined()
    expect(options.onUnavailable).toHaveBeenCalledOnce()
    expect(worker.terminate).toHaveBeenCalledOnce()
    expect(mocks.disconnect).toHaveBeenCalledOnce()
    vi.mocked(model.onWillDispose).mock.lastCall?.[0]()
    expect(mocks.dispose).toHaveBeenCalledTimes(6)
    plugin.dispose()
    expect(mocks.dispose).toHaveBeenCalledTimes(6)
  })
})
