import { isAlias, isMap, isScalar, isSeq, parseDocument, type Node } from 'yaml'
import type { CompletionItem, Diagnostic, Position, Range } from 'vscode-languageserver'
import { TextDocument } from 'vscode-languageserver-textdocument'
import { getLanguageService } from 'yaml-language-server/out/src/languageservice/yamlLanguageService.js'
import { ErrorCode } from 'yaml-language-server/out/src/languageservice/jsonLanguageTypes.js'
import { composeSchema, composeSchemaURI } from './schema'
import { validSchedule } from './actions'

export const yamlService = getLanguageService({
  schemaRequestService: async uri => {
    if (uri === composeSchemaURI) return JSON.stringify(composeSchema)
    throw new Error('Only the bundled Compose schema is available')
  },
  workspaceContext: { resolveRelativePath: (path, resource) => new URL(path, resource).href },
  clientCapabilities: { textDocument: { completion: { completionItem: { snippetSupport: true } } } },
})
yamlService.configure({
  validate: true, completion: true, hover: true, hoverSchemaSource: false,
  schemas: [{ uri: composeSchemaURI, fileMatch: ['**/compose.yaml'], schema: composeSchema }],
  customTags: ['!reset scalar', '!reset sequence', '!reset map', '!override scalar', '!override sequence', '!override map'],
})

// Preserve positions while keeping Compose's schema authoritative for pasted comments.
export function schemaDocument(document: TextDocument) {
  const text = document.getText()
  const filtered = text.replace(/(^[ \t]*#)[^\S\r\n]*(?:yaml-language-server:\s*)?\$schema=[^\r\n]*/gm, match => match.replace(/[^#\r\n]/g, ' '))
  return filtered === text ? document : TextDocument.create(document.uri, document.languageId, document.version, filtered)
}

function range(document: TextDocument, start: number, end: number): Range {
  return { start: document.positionAt(start), end: document.positionAt(end) }
}

export async function validate(document: TextDocument): Promise<Diagnostic[]> {
  const text = document.getText()
  if (!text.trim()) return []
  const diagnostics = await yamlService.doValidation(schemaDocument(document), false)
  for (const diagnostic of diagnostics) {
    if (diagnostic.severity !== 2 || !diagnostic.source?.startsWith('yaml-schema:')) continue
    if (diagnostic.code === ErrorCode.PropertyExpected || (diagnostic.source.startsWith('yaml-schema: x-fl-') && !document.getText(diagnostic.range).includes('${'))) {
      diagnostic.severity = 1
    }
  }
  const doc = parseDocument(text, { merge: true })
  if (doc.errors.length || !isMap(doc.contents)) return diagnostics
  const error = (node: Node | undefined | null, message: string) => {
    const [start, end] = node?.range ?? [0, Math.min(text.length, 1)]
    diagnostics.push({ range: range(document, start, end), severity: 1, message, source: 'FloatLab' })
  }
  const alerts = doc.get('x-fl-alert-rules', true)
  if (isSeq(alerts)) {
    const ruleNames = new Set<string>()
    for (const rule of alerts.items) {
      if (!isMap(rule)) continue
      const name = rule.get('name', true)
      if (!isScalar(name) || typeof name.value !== 'string' || name.value.includes('${')) continue
      if (ruleNames.has(name.value)) error(name, `An alert rule named ${name.value} already exists.`)
      ruleNames.add(name.value)
    }
  }
  const placement = doc.getIn(['x-fl-stack', 'nodes'], true)
  const names = new Set<string>()
  if (isMap(placement)) {
    let primaries = 0
    let hasInterpolatedRole = false
    const priorities = new Set<string>()
    for (const { key, value } of placement.items) {
      if (isScalar(key)) names.add(String(key.value))
      const node = isAlias(value) ? value.resolve(doc) : value
      if (!isMap(node)) continue
      let role: unknown
      try { role = node.toJS(doc).type } catch { continue }
      const priority = node.get('priority', true)
      if (role === 'primary') primaries++
      if (typeof role === 'string' && role.includes('${')) hasInterpolatedRole = true
      if (isScalar(priority)) {
        const id = `${role}:${priority.value}`
        if (role === 'primary') error(priority, 'The primary node cannot have a priority.')
        else if (priorities.has(id)) error(priority, `The ${role} priority is already used by another node.`)
        priorities.add(id)
      }
      const snapshots = node.get('snapshots', true)
      if (isScalar(snapshots) && typeof snapshots.value === 'string' && !snapshots.value.includes('${') && !validSchedule(snapshots.value)) error(snapshots, 'Use a snapshot schedule such as h/24 d/60, with each interval unit appearing once.')
    }
    if (primaries > 1 || (primaries === 0 && !hasInterpolatedRole)) error(placement, 'Select exactly one primary node.')
  }
  const services = doc.get('services', true)
  if (isMap(services)) for (const { value } of services.items) {
    if (!isMap(value)) continue
    const mode = value.get('network_mode', true)
    if (isScalar(mode) && mode.value === 'host') error(mode, 'FloatLab does not allow host networking.')
    const volumes = value.get('volumes', true)
    if (!isSeq(volumes)) continue
    for (const volume of volumes.items) {
      if (!isMap(volume)) continue
      const snapshots = volume.get('x-fl-snapshot', true)
      if (isScalar(snapshots) && typeof snapshots.value === 'string' && !snapshots.value.includes('${') && !validSchedule(snapshots.value)) error(snapshots, 'Use a snapshot schedule such as h/24 d/60.')
      if (isMap(snapshots)) for (const { key, value: schedule } of snapshots.items) {
        if (names.size && isScalar(key) && !names.has(String(key.value))) error(key, 'Select a node declared under x-fl-stack.nodes.')
        if (isScalar(schedule) && typeof schedule.value === 'string' && !schedule.value.includes('${') && !validSchedule(schedule.value)) error(schedule, 'Use a snapshot schedule such as h/24 d/60.')
      }
    }
  }
  return diagnostics
}

export async function complete(document: TextDocument, position: Position) {
  const completion = await yamlService.doComplete(schemaDocument(document), position, false)
  completion.items.push(...references(document, position))
  return completion
}

export function references(document: TextDocument, position: Position): CompletionItem[] {
  const lines = document.getText().split('\n')
  const line = lines[position.line]?.slice(0, position.character) ?? ''
  const lineKey = line.match(/^\s*(?:-\s*)?([\w-]+):\s*/)
  const keys = lineKey ? [lineKey[1]] : []
  let indent = line.match(/^\s*/)?.[0].length ?? 0
  if (!line.trim() || line.trimStart().startsWith('-')) indent++
  for (let row = position.line - 1; row >= 0 && indent > 0; row--) {
    const key = lines[row].match(/^( *)(?:- +)?([\w.-]+):/)
    if (!key || key[1].length >= indent) continue
    keys.push(key[2])
    indent = key[1].length
  }
  const doc = parseDocument(document.getText(), { merge: true })
  const isService = keys.at(-1) === 'services'
  const matches = (key: string) => keys.includes(key)
  const group = matches('x-fl-snapshot') ? ['x-fl-stack', 'nodes']
    : isService && matches('volumes') ? ['volumes']
    : isService && matches('networks') ? ['networks']
    : isService && matches('configs') ? ['configs']
    : isService && matches('secrets') ? ['secrets']
    : isService && keys.some(key => ['depends_on', 'extends', 'network_mode', 'volumes_from', 'links', 'ipc', 'pid'].includes(key)) ? ['services'] : undefined
  if (!group) return []
  if (group[0] === 'volumes' && lineKey && lineKey[1] !== 'source') return []
  const definitions = doc.getIn(group, true)
  if (!isMap(definitions)) return []
  const prefix = matches('network_mode') || matches('ipc') || matches('pid') ? 'service:' : ''
  const keyName = group[0] === 'x-fl-stack' || (!lineKey && !line.trimStart().startsWith('-') && ['depends_on', 'networks'].includes(keys[0]))
  const token = line.match(/[\w.:-]*$/)?.[0] ?? ''
  const includesPrefix = prefix && token.startsWith(prefix)
  const start = { line: position.line, character: position.character - token.length + (includesPrefix ? prefix.length : 0) }
  return definitions.items.flatMap(({ key }) => {
    if (!isScalar(key) || typeof key.value !== 'string') return []
    const label = `${prefix}${key.value}`
    return [{ label, kind: 18, textEdit: { range: { start, end: position }, newText: `${includesPrefix ? '' : prefix}${key.value}${keyName ? ': ' : ''}` } }]
  })
}
