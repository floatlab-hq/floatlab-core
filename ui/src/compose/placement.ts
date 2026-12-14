import { Document, isAlias, isMap, isNode, isScalar, parseDocument, stringify, visit, YAMLMap, type Node } from 'yaml'

export const placementRoles = ['primary', 'secondary', 'backup'] as const
export type PlacementRole = typeof placementRoles[number]
export type Assignment = { name: string; role: PlacementRole; snapshots?: string; priority?: number }
export const defaultSchedules: Record<PlacementRole, string> = { primary: '', secondary: 'h/24', backup: 'h/24 d/60' }

const extensionKey = 'x-fl-stack'
const isBlank = (node: unknown): boolean => node == null || (isScalar(node) && node.value === null && node.range?.[0] === node.range?.[1])
const lineBreak = (source: string) => source.includes('\r\n') ? '\r\n' : '\n'

export function composeHeader(source: string): { editable: boolean; name: string } {
  const document = parseDocument(source)
  const name = document.get('name')
  return {
    editable: !document.errors.length && (isBlank(document.contents) || isMap(document.contents)),
    name: typeof name === 'string' ? name : '',
  }
}

export function writeComposeName(source: string, name: string): string {
  return writeHeaderField(source, 'name', name)
}

export function writeNetworkPool(source: string, pool: string): string {
  return writeHeaderField(source, 'x-fl-network-pool', pool.replaceAll('$', () => '$$'))
}

function writeHeaderField(source: string, key: string, value: string): string {
  const document = parseDocument(source)
  const root = document.contents
  if (document.errors.length || (!isBlank(root) && !isMap(root))) return source
  const previous = document.get(key, true)
  if (isScalar(previous) && previous.range) {
    const [start, end] = previous.range
    const prefix = start === end && source[start - 1] === ':' ? ' ' : ''
    const suffix = source[end - 1] === '\n' ? lineBreak(source) : source[end] === '#' ? ' ' : ''
    return source.slice(0, start) + prefix + stringify(value).trimEnd() + suffix + source.slice(end)
  }
  return setMappingField(source, isMap(root) ? root : null, key, value, document.range?.[1])
}

export function readPlacement(source: string): Assignment[] | undefined {
  return inspectPlacement(source)?.assignments
}

export function inspectPlacement(source: string): { editable: boolean; assignments: Assignment[] } | undefined {
  const document = parseDocument(source)
  if (document.errors.length || (!isBlank(document.contents) && !isMap(document.contents))) return
  let editable = true
  function resolve(value: unknown) {
    if (!isAlias(value)) return value
    // shortcut: Shared placement anchors stay editable in YAML until sidebar edits can detach aliases locally.
    editable = false
    return value.resolve(document)
  }
  const extension = resolve(document.get(extensionKey, true))
  if (isBlank(extension)) return { editable: editable && !referencesPlacementAnchor(document, extension), assignments: [] }
  if (!isMap(extension)) return
  const nodes = resolve(extension.get('nodes', true))
  if (isBlank(nodes)) return { editable: editable && !referencesPlacementAnchor(document, extension, nodes), assignments: [] }
  if (!isMap(nodes)) return
  const assignments: Assignment[] = []
  for (const entry of nodes.items) {
    const node = resolve(entry.value)
    if (!isScalar(entry.key) || typeof entry.key.value !== 'string' || !isMap(node)) return
    const roleValue = resolve(node.get('type', true))
    const role = placementRoles.find(value => isScalar(roleValue) && value === roleValue.value)
    if (!role) return
    const snapshots = resolve(node.get('snapshots', true))
    const priority = resolve(node.get('priority', true))
    assignments.push({ name: entry.key.value, role, snapshots: isScalar(snapshots) && typeof snapshots.value === 'string' ? snapshots.value : undefined, priority: isScalar(priority) && typeof priority.value === 'number' ? priority.value : undefined })
  }
  assignments.sort((left, right) => {
    const roleOrder = placementRoles.indexOf(left.role) - placementRoles.indexOf(right.role)
    const nameOrder = left.name === right.name ? 0 : left.name < right.name ? -1 : 1
    return roleOrder || (left.priority ?? Infinity) - (right.priority ?? Infinity) || nameOrder
  })
  return { editable: editable && !referencesPlacementAnchor(document, extension, nodes), assignments }
}

function referencesPlacementAnchor(document: Document, extension: unknown, nodes?: unknown): boolean {
  const targets = new Set<Node>()
  const names = new Set<string>()
  function collect(node: Node) {
    if ('anchor' in node && node.anchor) {
      targets.add(node)
      names.add(node.anchor)
    }
  }
  if (isNode(extension)) collect(extension)
  if (isNode(nodes)) visit(nodes, { Node: (_, node) => collect(node) })
  if (!targets.size) return false

  let shared = false
  visit(document, { Alias: (_, alias) => {
    if (!names.has(alias.source)) return
    const target = alias.resolve(document)
    if (!target || !targets.has(target)) return
    shared = true
    return visit.BREAK
  } })
  return shared
}

export function writePlacement(source: string, assignments: Assignment[]): string {
  if (!inspectPlacement(source)?.editable) return source
  const document = parseDocument(source)
  const extension = document.get(extensionKey, true)
  const nodes = isMap(extension) ? extension.get('nodes', true) : undefined
  const next = isMap(nodes) ? nodes.clone() as YAMLMap : new YAMLMap()
  for (const item of [...next.items]) {
    const key = item.key
    if (isScalar(key) && !assignments.some(assignment => assignment.name === key.value)) next.delete(key)
  }
  for (const { name, role, snapshots, priority } of assignments) {
    const previous = next.get(name, true)
    const policy = isMap(previous) ? previous : new YAMLMap()
    if (policy.get('type') !== role) policy.set('type', role)
    if (snapshots !== undefined && policy.get('snapshots') !== snapshots) policy.set('snapshots', snapshots)
    if (snapshots === undefined && typeof policy.get('snapshots') === 'string') policy.delete('snapshots')
    if (priority !== undefined && policy.get('priority') !== priority) policy.set('priority', priority)
    if (priority === undefined) policy.delete('priority')
    if (!isMap(previous)) next.set(name, policy)
  }
  if (isMap(nodes)) return replaceMap(source, nodes, next)
  if (isMap(extension)) return setMappingField(source, extension, 'nodes', next)
  const newExtension = new YAMLMap()
  newExtension.set('nodes', next)
  return setMappingField(source, isMap(document.contents) ? document.contents : null, extensionKey, newExtension, document.range?.[1])
}

function replaceMap(source: string, previous: YAMLMap, replacement: YAMLMap): string {
  const [start, end] = previous.range!
  replacement.commentBefore = undefined
  replacement.spaceBefore = false
  replacement.anchor = undefined
  if (previous.flow) replacement.comment = undefined
  const document = new Document()
  document.contents = replacement
  const eol = lineBreak(source)
  const indentation = previous.flow ? '' : ' '.repeat(start - source.slice(0, start).lastIndexOf('\n') - 1)
  const rendered = document.toString({ verifyAliasOrder: false }).trimEnd().replace(/\n([^\n]*)/g, (_, line: string) => eol + (line ? indentation + line : ''))
  return source.slice(0, start) + rendered + (source[end - 1] === '\n' ? eol : '') + source.slice(end)
}

function setMappingField(source: string, map: YAMLMap | null, key: string, value: Node | string, emptyEnd = source.length): string {
  if (map && (map.flow || map.has(key))) {
    const next = map.clone() as YAMLMap
    next.set(key, value)
    return replaceMap(source, map, next)
  }
  const [start, end] = map?.range ?? [0, emptyEnd]
  const eol = lineBreak(source)
  const indentation = ' '.repeat(start - source.slice(0, start).lastIndexOf('\n') - 1)
  const document = new Document()
  document.set(key, value)
  const rendered = indentation + document.toString({ verifyAliasOrder: false }).trimEnd().replace(/\n/g, eol + indentation)
  const separator = end > 0 && source[end - 1] !== '\n' ? eol : ''
  return source.slice(0, end) + separator + rendered + eol + source.slice(end)
}
