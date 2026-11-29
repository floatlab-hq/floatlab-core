import { BrowserMessageReader, BrowserMessageWriter, createMessageConnection } from 'vscode-jsonrpc/browser'

export function startComposeWorker() {
  const worker = new Worker(new URL('./compose.worker.ts', import.meta.url), { type: 'module', name: 'FloatLab Compose' })
  try {
    return { worker, connection: createMessageConnection(new BrowserMessageReader(worker), new BrowserMessageWriter(worker)) }
  } catch (error) {
    worker.terminate()
    throw error
  }
}
