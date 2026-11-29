/// <reference lib="webworker" />
import { BrowserMessageReader, BrowserMessageWriter, createConnection, TextDocumentSyncKind, TextDocuments } from 'vscode-languageserver/browser'
import { TextDocument } from 'vscode-languageserver-textdocument'
import { complete, schemaDocument, validate, yamlService } from './language'

const worker = self as unknown as DedicatedWorkerGlobalScope
const connection = createConnection(new BrowserMessageReader(worker), new BrowserMessageWriter(worker))
const documents = new TextDocuments(TextDocument)
let validationTimer: ReturnType<typeof setTimeout> | undefined

connection.onInitialize(() => ({
  serverInfo: { name: 'FloatLab Compose' },
  capabilities: {
    textDocumentSync: TextDocumentSyncKind.Full,
    completionProvider: { triggerCharacters: [':', ' ', '-'] },
    hoverProvider: true,
  },
}))

documents.onDidChangeContent(({ document }) => {
  const snapshot = TextDocument.create(document.uri, document.languageId, document.version, document.getText())
  clearTimeout(validationTimer)
  validationTimer = setTimeout(async () => {
    let diagnostics
    try { diagnostics = await validate(snapshot) } catch {
      diagnostics = [{ message: 'Live validation could not check this file.', severity: 2 as const, range: { start: { line: 0, character: 0 }, end: { line: 0, character: 1 } } }]
    }
    if (documents.get(snapshot.uri)?.version === snapshot.version) await connection.sendDiagnostics({ uri: snapshot.uri, version: snapshot.version, diagnostics })
  }, 120)
})

connection.onCompletion(({ textDocument, position }) => {
  const document = documents.get(textDocument.uri)
  return document ? complete(document, position) : null
})
connection.onHover(({ textDocument, position }) => {
  const document = documents.get(textDocument.uri)
  return document ? yamlService.doHover(schemaDocument(document), position) : null
})

documents.listen(connection)
connection.listen()
