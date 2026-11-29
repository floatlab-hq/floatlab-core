/// <reference types="vite/client" />
import { editor, Uri } from 'monaco-editor/esm/vs/editor/editor.api.js'
import 'monaco-editor/esm/vs/editor/editor.all.js'
import 'monaco-editor/esm/vs/basic-languages/yaml/yaml.contribution.js'
import EditorWorker from 'monaco-editor/esm/vs/editor/editor.worker.js?worker'
import type { PublishDiagnosticsParams } from 'vscode-languageserver'
import { watch } from 'vue'
import { minimalTextChange, type ComposeAction, type TextChange } from './actions'
import { activeTheme } from '../themes'
import { attachComposeLanguage } from './monaco-plugin'

globalThis.MonacoEnvironment ??= { getWorker: () => new EditorWorker() }
let nextEditor = 0

export function mountComposeEditor(container: HTMLElement, options: {
  source: string
  disabled: boolean
  onChange(source: string): void
  onAction(action: ComposeAction): void
  onDiagnostics(value: PublishDiagnosticsParams['diagnostics']): void
  onUnavailable(): void
}) {
  const id = `compose-${++nextEditor}`
  const uri = Uri.parse(`file:///${id}/compose.yaml`)
  const model = editor.createModel(options.source, 'yaml', uri)
  const stopTheme = watch(activeTheme, ({ colors }) => {
    editor.defineTheme('floatlab-compose', {
      base: colors.mode === 'light' ? 'vs' : 'vs-dark', inherit: true, rules: [],
      colors: {
        'editor.background': colors.background,
        'editor.foreground': colors.foreground,
        'editorCodeLens.foreground': colors.accent,
        'editorError.foreground': colors.red,
        'editorWarning.foreground': colors.yellow,
      },
    })
    editor.setTheme('floatlab-compose')
  }, { immediate: true })
  const view = editor.create(container, {
    model, ariaLabel: 'Compose configuration', automaticLayout: true, readOnly: options.disabled,
    minimap: { enabled: false }, tabSize: 2, insertSpaces: true, detectIndentation: false,
    scrollBeyondLastLine: false, wordWrap: 'on', quickSuggestions: { other: true, comments: false, strings: true },
  })
  const documentChanges = model.onDidChangeContent(() => options.onChange(model.getValue()))
  const plugin = attachComposeLanguage(model, {
    isReadOnly: () => view.getOption(editor.EditorOption.readOnly),
    onAction: options.onAction,
    onDiagnostics: options.onDiagnostics,
    onUnavailable: options.onUnavailable,
  })

  function edit(changes: TextChange[]) {
    if (!changes.length) return
    model.pushStackElement()
    model.pushEditOperations(view.getSelections(), changes.map(({ start, end, text }) => {
      const a = model.getPositionAt(start)
      const b = model.getPositionAt(end)
      return { range: { startLineNumber: a.lineNumber, startColumn: a.column, endLineNumber: b.lineNumber, endColumn: b.column }, text }
    }), () => view.getSelections())
    model.pushStackElement()
  }

  return {
    focus: () => view.focus(),
    setSource: (source: string) => { if (model.getValue() !== source) edit([minimalTextChange(model.getValue(), source)]) },
    setDisabled: (readOnly: boolean) => view.updateOptions({ readOnly }),
    edit,
    dispose() {
      plugin.dispose()
      documentChanges.dispose()
      stopTheme()
      view.dispose()
      model.dispose()
    },
  }
}
