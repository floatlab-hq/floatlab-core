import { editor, languages, MarkerSeverity, type IPosition, type IRange } from 'monaco-editor/esm/vs/editor/editor.api.js'
import type { CompletionItem, CompletionList, Hover, PublishDiagnosticsParams, Range } from 'vscode-languageserver'
import { composeActions, type ComposeAction } from './actions'
import { startComposeWorker } from './worker-connection'

type Options = {
  isReadOnly(): boolean
  onAction(action: ComposeAction): void
  onDiagnostics(value: PublishDiagnosticsParams['diagnostics']): void
  onUnavailable(): void
}

function monacoRange(range: Range) {
  return { startLineNumber: range.start.line + 1, startColumn: range.start.character + 1, endLineNumber: range.end.line + 1, endColumn: range.end.character + 1 }
}

const completionKinds: Record<number, languages.CompletionItemKind> = {
  5: languages.CompletionItemKind.Field, 6: languages.CompletionItemKind.Variable,
  10: languages.CompletionItemKind.Property, 12: languages.CompletionItemKind.Value,
  13: languages.CompletionItemKind.Enum, 14: languages.CompletionItemKind.Keyword,
  15: languages.CompletionItemKind.Snippet, 18: languages.CompletionItemKind.Reference,
  20: languages.CompletionItemKind.EnumMember, 21: languages.CompletionItemKind.Constant,
}

function monacoCompletion(item: CompletionItem, fallback: IRange): languages.CompletionItem {
  const edit = item.textEdit
  const range = edit ? ('range' in edit ? monacoRange(edit.range) : { insert: monacoRange(edit.insert), replace: monacoRange(edit.replace) }) : fallback
  return {
    label: item.label,
    kind: completionKinds[item.kind ?? 0] ?? languages.CompletionItemKind.Text,
    detail: item.detail,
    documentation: typeof item.documentation === 'string' ? item.documentation : item.documentation?.value,
    filterText: item.filterText,
    sortText: item.sortText,
    insertText: edit?.newText ?? item.insertText ?? item.label,
    insertTextRules: item.insertTextFormat === 2 ? languages.CompletionItemInsertTextRule.InsertAsSnippet : undefined,
    range,
    additionalTextEdits: item.additionalTextEdits?.map(edit => ({ range: monacoRange(edit.range), text: edit.newText })),
  }
}

export function attachComposeLanguage(model: editor.ITextModel, options: Options) {
  const textDocument = { uri: model.uri.toString() }
  const selector = { language: 'yaml', scheme: model.uri.scheme, pattern: `**${model.uri.path}` }
  const command = `floatlab.compose.action.${textDocument.uri}`
  const markerOwner = 'floatlab-compose'
  let state: 'starting' | 'ready' | 'unavailable' | 'disposed' = 'starting'
  let session: ReturnType<typeof startComposeWorker> | undefined

  function disconnect() {
    clearTimeout(timeout)
    session?.connection.dispose()
    session?.worker.terminate()
    session = undefined
    editor.setModelMarkers(model, markerOwner, [])
  }

  function unavailable() {
    if (state === 'disposed' || state === 'unavailable') return
    state = 'unavailable'
    disconnect()
    options.onUnavailable()
  }

  async function request<T>(method: string, position: IPosition) {
    if (state !== 'ready' || !session) return
    const version = model.getVersionId()
    try {
      const result = await session.connection.sendRequest<T>(method, {
        textDocument, position: { line: position.lineNumber - 1, character: position.column - 1 },
      })
      if (state === 'ready' && version === model.getVersionId()) return result
    } catch {
      // Monaco may still have a request in flight when the editor closes.
    }
  }

  const disposables = [
    editor.registerCommand(command, (_, action: ComposeAction) => {
      if (!options.isReadOnly()) options.onAction(action)
    }),
    languages.registerCodeLensProvider(selector, {
      provideCodeLenses(target) {
        if (target !== model || options.isReadOnly()) return
        return {
          lenses: composeActions(model.getValue()).map(action => {
            const { lineNumber, column } = model.getPositionAt(action.offset)
            return {
              range: { startLineNumber: lineNumber, endLineNumber: lineNumber, startColumn: column, endColumn: column },
              command: { id: command, title: action.title, arguments: [action] },
            }
          }),
          dispose() {},
        }
      },
    }),
    languages.registerCompletionItemProvider(selector, {
      triggerCharacters: [':', ' ', '-'],
      async provideCompletionItems(target, position, _context, token) {
        if (target !== model || token.isCancellationRequested) return
        const result = await request<CompletionList | null>('textDocument/completion', position)
        if (!result || token.isCancellationRequested) return
        // Monaco splits words at hyphens, including those inside Compose extension keys.
        const { lineNumber, column } = position
        const beforeCursor = model.getLineContent(lineNumber).slice(0, column - 1)
        const extension = beforeCursor.match(/(?:^|[\s{,])(x-[\w-]*)$/)?.[1]
        const startColumn = extension ? column - extension.length : model.getWordUntilPosition(position).startColumn
        const fallback = { startLineNumber: lineNumber, endLineNumber: lineNumber, startColumn, endColumn: column }
        return { suggestions: result.items.map(item => monacoCompletion(item, fallback)), incomplete: result.isIncomplete }
      },
    }),
    languages.registerHoverProvider(selector, {
      async provideHover(target, position, token) {
        if (target !== model || token.isCancellationRequested) return
        const result = await request<Hover | null>('textDocument/hover', position)
        if (!result || token.isCancellationRequested) return
        const contents = Array.isArray(result.contents) ? result.contents : [result.contents]
        return { range: result.range && monacoRange(result.range), contents: contents.map(content => ({ value: typeof content === 'string' ? content : content.value })) }
      },
    }),
    model.onDidChangeContent(() => {
      if (state !== 'ready' || !session) return
      void session.connection.sendNotification('textDocument/didChange', {
        textDocument: { ...textDocument, version: model.getVersionId() }, contentChanges: [{ text: model.getValue() }],
      }).catch(unavailable)
    }),
  ]

  const timeout = setTimeout(unavailable, 10_000)
  try {
    session = startComposeWorker()
    session.worker.addEventListener('error', unavailable)
    const rpc = session.connection
    rpc.onNotification('textDocument/publishDiagnostics', (params: PublishDiagnosticsParams) => {
      if (state !== 'ready' || params.uri !== textDocument.uri || params.version !== model.getVersionId()) return
      editor.setModelMarkers(model, markerOwner, params.diagnostics.map(diagnostic => ({
        ...monacoRange(diagnostic.range),
        message: typeof diagnostic.message === 'string' ? diagnostic.message : diagnostic.message.value,
        source: diagnostic.source,
        severity: diagnostic.severity === 1 ? MarkerSeverity.Error : diagnostic.severity === 2 ? MarkerSeverity.Warning : MarkerSeverity.Info,
      })))
      options.onDiagnostics(params.diagnostics)
    })
    rpc.listen()
    void rpc.sendRequest('initialize', { processId: null, rootUri: null, capabilities: {} }).then(async () => {
      if (state !== 'starting') return
      await rpc.sendNotification('initialized', {})
      if (state !== 'starting') return
      state = 'ready'
      await rpc.sendNotification('textDocument/didOpen', {
        textDocument: { ...textDocument, languageId: 'yaml', version: model.getVersionId(), text: model.getValue() },
      })
      clearTimeout(timeout)
    }).catch(unavailable)
  } catch { unavailable() }

  function dispose() {
    if (state === 'disposed') return
    state = 'disposed'
    disconnect()
    for (const registration of disposables) registration.dispose()
  }

  disposables.push(model.onWillDispose(dispose))
  return { dispose }
}
