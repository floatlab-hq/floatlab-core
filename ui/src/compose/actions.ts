import { isAlias, isMap, isNode, isScalar, isSeq, parseDocument, visit, type Node, type YAMLMap, type YAMLSeq } from 'yaml'

type Values = Record<string, unknown>
export type ComposeAction = { service: string; field: 'environment' | 'ports' | 'volumes'; offset: number; index?: number; title: string }
export type TextChange = { start: number; end: number; text: string }
export type VolumeSettings = { recordsize: string; quota: string; compression: string; snapshots: { node: string; inherited: string; value: string; inherit: boolean }[] }
export const recordSizes = ['4K', '8K', '16K', '32K', '64K', '128K', '256K', '512K', '1M']
export const compressionModes = ['none', 'lz4', 'gzip', 'zstd']
export const quotaPattern = '^(none|[1-9][0-9]*([KMGTPE]i?B?|[kmgtpe])?)$'

export function validSchedule(value: string) {
  if (value.includes('${')) return true
  const units = new Set<string>()
  for (const tier of value.trim().split(/\s+/).filter(Boolean)) {
    const match = tier.match(/^(?:[1-9]\d*)?(mo|m|h|d|w|y)\/[1-9]\d*$/)
    if (!match || units.has(match[1])) return false
    units.add(match[1])
  }
  return true
}

const mapping = (value: unknown): Values => value && typeof value === 'object' && !Array.isArray(value) ? value as Values : {}
const string = (value: unknown): string => value == null ? '' : String(value)
const keyText = (key: string) => /^[a-z_][\w.-]*$/i.test(key) && !/^(null|true|false)$/i.test(key) ? key : JSON.stringify(key)
const inline = (value: unknown): string => {
  if (Array.isArray(value)) return `[${value.map(inline).join(', ')}]`
  if (value && typeof value === 'object') return `{${Object.entries(value).filter(([, data]) => data !== undefined).map(([key, data]) => `${keyText(key)}: ${inline(data)}`).join(', ')}}`
  return JSON.stringify(value)
}

function read(source: string) {
  const doc = parseDocument(source, { merge: true, keepSourceTokens: true })
  if (doc.errors.length || !isMap(doc.contents)) return
  try { return { doc, root: mapping(doc.toJS()) } } catch { return }
}

export function composeActions(source: string): ComposeAction[] {
  const project = read(source)
  const services = project?.doc.get('services', true)
  if (!project || !isMap(services)) return []
  const effective = mapping(project.root.services)
  const volumeDefs = mapping(project.root.volumes)
  const actions: ComposeAction[] = []
  for (const { key, value } of services.items) {
    if (!isScalar(key) || !key.range || typeof key.value !== 'string' || (!isMap(value) && !isAlias(value))) continue
    const service = key.value
    const spec = mapping(effective[service])
    for (const [field, title] of [['environment', 'Environment'], ['ports', 'Ports']] as const) {
      const localKey = isMap(value) ? value.items.find(pair => isScalar(pair.key) && pair.key.value === field)?.key : undefined
      actions.push({ service, field, title, offset: isScalar(localKey) && localKey.range ? localKey.range[0] : key.range[0] })
    }
    const local = isMap(value) ? value.get('volumes', true) : undefined
    if (!Array.isArray(spec.volumes)) continue
    spec.volumes.forEach((entry, index) => {
      const mount = managedMount(entry, volumeDefs)
      if (!mount) return
      const item = isSeq(local) ? local.items[index] as Node | undefined : undefined
      actions.push({ service, field: 'volumes', index, title: `Advanced Volume Settings · ${mount.target}`, offset: item?.range?.[0] ?? key.range![0] })
    })
  }
  return actions
}

const bindPropagation = ['shared', 'slave', 'private', 'rshared', 'rslave', 'rprivate']
function managedMount(value: unknown, defs: Values): Values | undefined {
  let mount = mapping(value)
  if (typeof value === 'string') {
    const parts = value.match(/^((?:\$\{[^}]*\}|[^:])+):((?:\$\{[^}]*\}|[^:])+)(?::([\w,]+))?$/)
    if (!parts) return
    const [, source, target, options = ''] = parts
    const modes = options.split(',').filter(Boolean)
    if (modes.includes('ro') || modes.some(mode => !['rw', 'nocopy', 'z', 'Z', 'consistent', 'cached', 'delegated', ...bindPropagation].includes(mode))) return
    const type = /^[./~]/.test(source) ? 'bind' : 'volume'
    mount = { type, source, target }
    const propagation = modes.find(mode => bindPropagation.includes(mode))
    const selinux = modes.find(mode => mode === 'z' || mode === 'Z')
    if (propagation || selinux) mount.bind = { ...(propagation && { propagation }), ...(selinux && { selinux }) }
    if (modes.includes('nocopy')) mount.volume = { nocopy: true }
    const consistency = modes.find(mode => ['consistent', 'cached', 'delegated'].includes(mode))
    if (consistency) mount.consistency = consistency
  }
  if (!mount.source || !mount.target || mount.read_only === true || mount.read_only === 'true') return
  if (mount.type === 'volume' && !mapping(defs[string(mount.source)]).external || mount.type === 'bind') return mount
}

function target(source: string, action: ComposeAction) {
  const project = read(source)
  if (!project) return
  const service = mapping(mapping(project.root.services)[action.service])
  const local = project.doc.getIn(['services', action.service], true)
  if (!isMap(local) && !isAlias(local)) return
  const raw = service[action.field]
  return { ...project, service, local, raw, field: isMap(local) ? local.get(action.field, true) : undefined }
}

export function volumeSettings(source: string, action: ComposeAction): VolumeSettings | undefined {
  const data = target(source, action)
  if (!data || !Array.isArray(data.raw) || action.index === undefined) return
  const item = managedMount(data.raw[action.index], mapping(data.root.volumes))
  if (!item) return
  const settings = item['x-fl-snapshot']
  return {
    recordsize: string(item['x-fl-recordsize']), quota: string(item['x-fl-quota']), compression: string(item['x-fl-compression']),
    snapshots: Object.entries(mapping(mapping(data.root['x-fl-stack']).nodes)).map(([node, raw]) => {
      const { type, snapshots } = mapping(raw)
      const override = typeof settings === 'string' && type === 'primary' ? settings : mapping(settings)[node]
      return { node, inherited: string(snapshots), inherit: override === undefined, value: string(override) }
    }),
  }
}

export function changeVolume(source: string, action: ComposeAction, settings: VolumeSettings): TextChange[] {
  return preserveSharedAnchors(source, action, volumeChanges(source, action, settings))
}

function volumeChanges(source: string, action: ComposeAction, settings: VolumeSettings): TextChange[] {
  const data = target(source, action)
  if (!data || !Array.isArray(data.raw) || action.index === undefined) return []
  const item = managedMount(data.raw[action.index], mapping(data.root.volumes))
  if (!item) return []
  const patch: Values = {
    'x-fl-recordsize': settings.recordsize || undefined,
    'x-fl-quota': settings.quota || undefined,
    'x-fl-compression': settings.compression || undefined,
  }
  const prior = volumeSettings(source, action)?.snapshots
  if (JSON.stringify(prior) !== JSON.stringify(settings.snapshots)) {
    const overrides = settings.snapshots.filter(setting => !setting.inherit).map(({ node, value }) => [node, value])
    patch['x-fl-snapshot'] = overrides.length ? Object.fromEntries(overrides) : undefined
  }
  if (!Object.entries(patch).some(([key, value]) => value !== item[key])) return []
  const local = isSeq(data.field) ? data.field.items[action.index] : undefined
  if (isMap(local)) {
    const snapshot = local.get('x-fl-snapshot', true)
    const next = patch['x-fl-snapshot']
    const snapshotChanges = isMap(snapshot) && next ? patchMap(source, snapshot, { ...Object.fromEntries(snapshot.items.map(({ key }) => [string(isScalar(key) ? key.value : key), undefined])), ...mapping(next) }) : []
    if (isMap(snapshot) && next) delete patch['x-fl-snapshot']
    return [...patchMap(source, local, patch), ...snapshotChanges]
  }
  const updated = { ...item, ...patch }
  for (const key of Object.keys(patch)) if (patch[key] === undefined) delete updated[key]
  if (local) return replace(source, local as Node, inline(updated))
  return writeField(source, data.local, action.field, data.raw.map((value, index) => index === action.index ? updated : value))
}

export type Env = { name: string; value: string; inherited: boolean }
export function environments(source: string, action: ComposeAction): Env[] {
  const raw = target(source, action)?.raw
  return Array.isArray(raw) ? raw.map(entry => {
    const text = string(entry)
    const separator = text.indexOf('=')
    return separator < 0 ? { name: text, value: '', inherited: true } : { name: text.slice(0, separator), value: text.slice(separator + 1), inherited: false }
  }) : Object.entries(mapping(raw)).map(([name, value]) => ({ name, value: string(value), inherited: value == null }))
}

export function changeEnvironment(source: string, action: ComposeAction, previous: string, draft: Env): TextChange[] {
  return preserveSharedAnchors(source, action, environmentChanges(source, action, previous, draft))
}

function environmentChanges(source: string, action: ComposeAction, previous: string, draft: Env): TextChange[] {
  const data = target(source, action)
  if (!data || !draft.name.trim() || /[=\s]/.test(draft.name)) return []
  const entry = draft.inherited ? draft.name : `${draft.name}=${draft.value}`
  const value = draft.inherited ? null : draft.value
  if (isMap(data.field)) {
    const old = previous ? data.field.items.find(pair => isScalar(pair.key) && pair.key.value === previous) : undefined
    if (old && isScalar(old.key) && old.key.range) {
      return [ ...(draft.name !== previous ? replace(source, old.key, keyText(draft.name)) : []), ...replaceValue(source, old.key, old.value as Node | null, value) ]
    }
    if (previous && previous !== draft.name) {
      const merge = data.field.items.find(({ key }) => isScalar(key) && typeof key.value === 'symbol')?.key
      const keys = new Set(data.field.items.flatMap(({ key }) => isScalar(key) ? [String(key.value)] : []))
      const inherited = Object.entries(mapping(data.raw)).filter(([key]) => key !== previous && !keys.has(key))
      if (isScalar(merge) && typeof merge.value === 'symbol') return patchMap(source, data.field, { [merge.value]: undefined, ...Object.fromEntries(inherited), [draft.name]: value })
    }
    return patchMap(source, data.field, { [draft.name]: value })
  }
  if (Array.isArray(data.raw)) {
    const index = previous ? environments(source, action).findIndex(item => item.name === previous) : -1
    if (isSeq(data.field)) return index >= 0 ? replace(source, data.field.items[index] as Node, inline(entry)) : appendSequence(source, data.field, entry)
    const items = [...data.raw]
    if (index >= 0) items[index] = entry
    else items.push(entry)
    return writeField(source, data.local, action.field, items)
  }
  const env = { ...mapping(data.raw), [draft.name]: value }
  if (previous && previous !== draft.name) delete env[previous]
  return writeField(source, data.local, action.field, env)
}

export type Port = { target: string; published: string; protocol: string }
function portValue(value: unknown): Values {
  if (typeof value !== 'string' && typeof value !== 'number') return mapping(value)
  const parts = string(value).match(/^(?:(.*):)?(\d+(?:-\d+)?)(?:\/(\w+))?$/)
  if (!parts) return {}
  const [, host, target, protocol] = parts
  const separator = host?.lastIndexOf(':') ?? -1
  const published = host?.slice(separator + 1)
  const hostIP = separator >= 0 ? host?.slice(0, separator).replace(/^\[|\]$/g, '') : ''
  return { target, ...(published && { published }), ...(protocol && { protocol }), ...(hostIP && { host_ip: hostIP }) }
}

export function ports(source: string, action: ComposeAction): Port[] {
  const raw = target(source, action)?.raw
  return Array.isArray(raw) ? raw.map(value => {
    const port = portValue(value)
    return { target: string(port.target), published: string(port.published), protocol: string(port.protocol || 'tcp') }
  }) : []
}

export function validPort(value: string, optional = false): boolean {
  if (!value) return optional
  const parts = value.split('-')
  return parts.length <= 2 && parts.every(part => /^\d+$/.test(part) && Number(part) > 0 && Number(part) <= 65535) && (parts.length === 1 || Number(parts[0]) <= Number(parts[1]))
}

export function changePort(source: string, action: ComposeAction, index: number, draft: Port): TextChange[] {
  return preserveSharedAnchors(source, action, portChanges(source, action, index, draft))
}

function portChanges(source: string, action: ComposeAction, index: number, draft: Port): TextChange[] {
  const data = target(source, action)
  if (!data || !validPort(draft.target) || !validPort(draft.published, true) || !['tcp', 'udp'].includes(draft.protocol)) return []
  const items = Array.isArray(data.raw) ? [...data.raw] : []
  const previous = portValue(items[index])
  if (index >= 0 && !previous.target) return []
  const local = isSeq(data.field) ? data.field.items[index] : undefined
  const updates = { target: Number(draft.target), published: draft.published || undefined, protocol: draft.protocol }
  let value: unknown = { ...previous, ...updates }
  if (draft.target.includes('-')) {
    const host = string(previous.host_ip)
    const address = host.includes(':') ? `[${host}]` : host
    value = `${address ? `${address}:` : ''}${draft.published || address ? `${draft.published}:` : ''}${draft.target}/${draft.protocol}`
  } else if (isMap(local)) {
    return patchMap(source, local, updates)
  }
  if (isSeq(data.field)) return local ? replace(source, local as Node, inline(value)) : appendSequence(source, data.field, value)
  if (index >= 0) items[index] = value
  else items.push(value)
  return writeField(source, data.local, action.field, items)
}

function replace(source: string, node: Node, text: string): TextChange[] {
  if (!node.range) return []
  const [start, end] = node.range
  if (source[end - 1] === '\n' && !text.endsWith('\n')) text += source[end - 2] === '\r' ? '\r\n' : '\n'
  return source.slice(start, end) === text ? [] : [{ start, end, text }]
}

function replaceValue(source: string, key: Node, node: Node | null, value: unknown): TextChange[] {
  if (isScalar(node) && node.value === value) return []
  if (node?.range && node.range[0] !== node.range[1]) return replace(source, node, inline(value))
  const tail = source.slice(key.range![1])
  const colon = tail.match(/^[ \t]*:/)?.[0]
  const start = key.range![1] + (colon?.length ?? 0)
  return [{ start, end: start, text: `${colon ? '' : ':'} ${inline(value)}` }]
}

function indentAt(source: string, offset: number) {
  return offset - source.lastIndexOf('\n', offset - 1) - 1
}

function appendBlock(source: string, node: Node, prefix: string, content: string): TextChange {
  const end = node.range![1]
  const newline = source.includes('\r\n') ? '\r\n' : '\n'
  const indent = ' '.repeat(indentAt(source, node.range![0]))
  const hasNewline = source[end - 1] === '\n'
  return { start: end, end, text: `${hasNewline ? '' : newline}${indent}${prefix}${content}${hasNewline ? newline : ''}` }
}

function appendSequence(source: string, seq: YAMLSeq, value: unknown): TextChange[] {
  if (!seq.range) return []
  if (seq.flow) {
    const end = seq.range[1] - 1
    const last = (seq.items.at(-1) as Node | undefined)?.range?.[1] ?? end
    return [{ start: last, end: last, text: `${seq.items.length ? ', ' : ''}${inline(value)}` }]
  }
  return [appendBlock(source, seq, '- ', inline(value))]
}

function patchMap(source: string, map: YAMLMap, patch: Record<PropertyKey, unknown>): TextChange[] {
  const keys = map.items.map(({ key }) => isScalar(key) ? typeof key.value === 'symbol' ? key.value : string(key.value) : '')
  const inserted: string[] = []
  const changes: TextChange[] = []
  const removed = (key: PropertyKey) => Object.hasOwn(patch, key) && patch[key] === undefined
  const kept = map.items.filter((_, index) => !removed(keys[index]))
  for (const key of Reflect.ownKeys(patch)) {
    const value = patch[key]
    const pair = map.items[keys.indexOf(key)]
    if (!pair) {
      if (typeof key === 'string' && value !== undefined) inserted.push(`${keyText(key)}: ${inline(value)}`)
      continue
    }
    const keyNode = pair.key as Node
    const prior = pair.value as Node | null
    if (value === undefined && keyNode.range) {
      const keyEnd = keyNode.range[1]
      const colon = source.slice(keyEnd).match(/^[ \t]*:/)?.[0]
      const end = Math.max(prior?.range?.[1] ?? 0, keyEnd + (colon?.length ?? 0))
      if (map.flow) {
        changes.push({ start: keyNode.range[0], end, text: '' })
        continue
      }
      const tail = source.slice(end).match(/^[ \t]*(\r?\n|$)/)?.[0]
      const line = source.lastIndexOf('\n', keyNode.range[0] - 1) + 1
      const start = tail && !source.slice(line, keyNode.range[0]).trim() ? line : keyNode.range[0]
      changes.push({ start, end: start === line ? end + (tail?.length ?? 0) : end, text: '' })
    } else if (value !== undefined) {
      changes.push(...replaceValue(source, keyNode, prior, value))
    }
  }
  if (map.srcToken?.type === 'flow-collection' && kept.length !== map.items.length) {
    let index = 0
    let hasEntry = false
    for (const token of map.srcToken.items) {
      const keep = token.key ? !removed(keys[index++]) : hasEntry
      const comma = token.start.find(token => token.type === 'comma')
      if (comma && (!keep || !hasEntry)) changes.push({ start: comma.offset, end: comma.offset + 1, text: '' })
      if (keep) hasEntry = true
    }
  }
  if (inserted.length && map.range) {
    if (map.flow) {
      const last = kept.at(-1)
      const start = (last?.value as Node | undefined)?.range?.[1] ?? (last?.key as Node | undefined)?.range?.[1] ?? map.range[0] + 1
      changes.push({ start, end: start, text: `${last ? ', ' : ''}${inserted.join(', ')}` })
    } else {
      const newline = source.includes('\r\n') ? '\r\n' : '\n'
      const indent = ' '.repeat(indentAt(source, map.range[0]))
      changes.push(appendBlock(source, map, '', inserted.join(`${newline}${indent}`)))
    }
  }
  return changes
}

function writeField(source: string, service: Node, field: string, value: unknown): TextChange[] {
  if (isAlias(service)) return replace(source, service, `{<<: *${service.source}, ${field}: ${inline(value)}}`)
  return isMap(service) ? patchMap(source, service, { [field]: value }) : []
}

function preserveSharedAnchors(source: string, action: ComposeAction, changes: TextChange[]): TextChange[] {
  if (!changes.length) return changes
  const data = target(source, action)
  if (!data || !isMap(data.local)) return changes
  const { doc, local, field } = data
  const referenced = new Set<Node>()
  visit(doc, { Alias(_, alias) { const node = alias.resolve(doc); if (node) referenced.add(node) } })
  const sharedService = referenced.has(local)
  let sharedField = false
  if (isNode(field)) visit(field, (_, node) => { if (isNode(node) && referenced.has(node)) sharedField = true })
  if (!sharedService && !sharedField) return changes
  const next = target(applyTextChanges(source, changes), action)
  if (!next) throw new Error('The shared configuration anchor could not be preserved.')
  if (JSON.stringify(data.raw) === JSON.stringify(next.raw)) return []

  if (sharedService) {
    const services = doc.get('services', true)
    const pair = isMap(services) ? services.items.find(pair => isScalar(pair.key) && pair.key.value === action.service) : undefined
    const anchor = pair?.srcToken?.sep?.find(token => token.type === 'anchor')
    if (!anchor || !local.range || !isScalar(pair?.key) || !pair.key.range) throw new Error('The shared service anchor could not be preserved.')
    const [first, end] = local.range
    const original = source.slice(anchor.offset, end)
    if (local.flow) return [{ start: anchor.offset, end, text: `{<<: ${original}, ${action.field}: ${inline(next.raw)}}` }]
    const newline = source.includes('\r\n') ? '\r\n' : '\n'
    const [anchorLine, ...body] = original.replace(/\r?\n$/, '').split(/\r?\n/)
    const indent = ' '.repeat(indentAt(source, first))
    const sameLine = !source.slice(pair.key.range[1], anchor.offset).includes('\n')
    const originalBody = body.map(line => line.trim() ? `  ${line}` : line).join(newline)
    return [{ start: anchor.offset, end, text: `${sameLine ? newline + indent : ''}<<: ${anchorLine}${newline}${originalBody}${newline}${indent}${action.field}: ${inline(next.raw)}${original.endsWith('\n') ? newline : ''}` }]
  }

  // Keep anchors in a Compose extension and use a separate value for this service.
  const pair = local.items.find(pair => isScalar(pair.key) && pair.key.value === action.field)
  if (!isNode(pair?.key)) throw new Error('The shared configuration anchor could not be preserved.')
  let fragment = `x-compose-shared-${action.field}`
  for (let suffix = 2; local.has(fragment); suffix++) fragment = `x-compose-shared-${action.field}-${suffix}`
  const inserted = patchMap(source, local, { [fragment]: next.raw })
  return [...replace(source, pair.key, fragment), ...inserted.map(change => ({ ...change, text: change.text.replace(fragment, action.field) }))]
}

export function applyTextChanges(source: string, changes: TextChange[]): string {
  for (const { start, end, text } of [...changes].sort((a, b) => b.start - a.start || b.end - a.end)) {
    source = source.slice(0, start) + text + source.slice(end)
  }
  return source
}

export function minimalTextChange(before: string, after: string): TextChange {
  let start = 0
  while (start < before.length && start < after.length && before[start] === after[start]) start++
  let end = before.length
  let last = after.length
  while (end > start && last > start && before[end - 1] === after[last - 1]) { end--; last-- }
  return { start, end, text: after.slice(start, last) }
}
