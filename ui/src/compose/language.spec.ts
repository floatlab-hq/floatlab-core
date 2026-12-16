import { describe, expect, it } from 'vitest'
import { TextDocument } from 'vscode-languageserver-textdocument'
import { complete, validate } from './language'

let version = 0
const document = (text: string) => TextDocument.create('file:///editor/compose.yaml', 'yaml', ++version, text)
const messages = async (text: string) => (await validate(document(text))).map(value => typeof value.message === 'string' ? value.message : value.message.value)

describe('Compose language service', () => {
  it('accepts private network grants by stack ID and rejects names', async () => {
    const yaml = (id: string) => `x-fl-stack:
  nodes: {alpha: {type: primary}}
  network:
    allow_from: [${id}]
services:
  web: {image: nginx, expose: [80]}
`
    expect(await messages(yaml('8e3e1425-c55e-46fc-b120-a9c23797d099'))).toEqual([])
    expect(await messages(yaml('reports'))).not.toHaveLength(0)
  })

  it('validates the bundled Compose schema even when the pasted file disables validation in a modeline', async () => {
    const invalid = await validate(document('# yaml-language-server: $schema=none\nservices:\n  app:\n    imge: alpine\n'))
    expect(invalid).toEqual(expect.arrayContaining([expect.objectContaining({ message: expect.stringContaining('imge'), severity: 1 })]))
    expect(await messages('services: [')).not.toHaveLength(0)
    expect(await messages('services:\n  app:\n    image: alpine\n')).toEqual([])
  })

  it('validates FloatLab because placement and storage options go beyond the Compose schema', async () => {
    const text = `x-fl-stack:
  nodes:
    node-a: {type: primary, priority: 2}
    node-b: {type: secondary, priority: 1, snapshots: h/24 h/48}
    node-c: {type: secondary, priority: 1}
services:
  web:
    image: alpine
    network_mode: host
    volumes:
      - type: volume
        source: data
        target: /data
        x-fl-recordsize: 7K
        x-fl-snapshot: {missing: h/24}
volumes:
  data: {}
`
    expect(await messages(text)).toEqual(expect.arrayContaining(['The primary node cannot have a priority.',
      'The secondary priority is already used by another node.', 'FloatLab does not allow host networking.',
      expect.stringContaining('snapshot schedule'), expect.stringContaining('declared under'), expect.stringContaining('pattern')]))
  })

  it('completes standard keys, extensions, and document-local references', async () => {
    const top = await complete(document(''), { line: 0, character: 0 })
    expect(top.items.map(item => item.label)).toEqual(expect.arrayContaining(['services', 'x-fl-stack']))
    const services = document('services:\n  database: {image: postgres}\n  web:\n    image: alpine\n    depends_on:\n      - da\n')
    const deps = await complete(services, { line: 5, character: 10 })
    expect(deps.items).toEqual(expect.arrayContaining([expect.objectContaining({ label: 'database', textEdit: expect.objectContaining({ newText: 'database' }) })]))
    const volumes = document('services:\n  web:\n    volumes:\n      - type: volume\n        source: da\nvolumes:\n  data: {}\n')
    const mounts = await complete(volumes, { line: 4, character: 18 })
    expect(mounts.items).toEqual(expect.arrayContaining([expect.objectContaining({ label: 'data' })]))
  })

  it.each([
    ['x-fl-stack:\n  nodes:\n    local:\n      type: ', ['primary', 'secondary', 'backup']],
    ['services:\n  app:\n    image: alpine\n    x-fl-auto-upgrade: ', ['disabled', 'patch', 'minor', 'major']],
    ['services:\n  app:\n    image: alpine\n    volumes:\n      - type: volume\n        source: data\n        target: /data\n        x-fl-', ['x-fl-quota', 'x-fl-recordsize', 'x-fl-compression', 'x-fl-snapshot']],
    ['x-fl-alert-rules:\n  - metric: ', ['container_cpu_percent', 'managed_volume_used_percent']],
  ] as const)('suggests FloatLab fields and values for %s', async (text, expected) => {
    const lines = text.split('\n')
    const result = await complete(document(text), { line: lines.length - 1, character: lines.at(-1)!.length })
    expect(result.items.map(item => item.label)).toEqual(expect.arrayContaining([...expected]))
  })

  it('rejects unknown and misplaced extensions and malformed FloatLab settings', async () => {
    const text = `x-fl-healt-timeout: 30s
x-fl-health-timeout: 0s
x-fl-stack:
  nodes:
    local: {type: primary}
    standby: {type: secondary, priority: 0}
  failover: {mode: instant, auto_trigger_after: tomorrow}
services:
  app:
    image: alpine
    x-fl-network-pool: lan
    x-fl-auto-upgrade: hourly
    x-fl-one-shot: yes
    volumes:
      - type: volume
        source: data
        target: /data
        x-fl-quota: lots
        x-fl-compression: zip
        x-fl-snapshots: h/24
volumes:
  data:
    x-fl-quota: 10G
`
    const errors = (await validate(document(text))).filter(diagnostic => diagnostic.severity === 1)
    expect(errors.map(diagnostic => diagnostic.range.start.line + 1)).toEqual(expect.arrayContaining([1, 2, 6, 7, 11, 12, 13, 18, 19, 20, 23]))
  })

  it('accepts Compose fragments and leaves interpolated FloatLab values to backend validation', async () => {
    const text = `x-app: &app {image: alpine}
x-primary: &primary {type: primary}
x-fl-health-timeout: \${HEALTH_TIMEOUT:-30s}
x-fl-stack:
  nodes:
    local: {<<: *primary}
    backup: {type: backup, snapshots: '\${BACKUP_SNAPSHOTS:-h/24 d/60}'}
services:
  app:
    <<: *app
    x-fl-auto-upgrade: \${AUTO_UPGRADE:-patch}
`
    expect((await validate(document(text))).filter(diagnostic => diagnostic.severity === 1)).toEqual([])
  })

  it('flags duplicate FloatLab alert rules and nonpositive durations', async () => {
    const text = `services: {app: {image: alpine}}
x-fl-alert-rules:
  - {name: high-memory, metric: container_memory_percent, comparator: gt, duration: 1m30s, severity: warning, message: High memory}
  - {name: high-memory, metric: container_memory_percent, comparator: gt, duration: -2s, severity: warning, message: High memory}
`
    const errors = (await validate(document(text))).filter(diagnostic => diagnostic.severity === 1)
    expect(errors).toHaveLength(2)
    expect(errors.map(diagnostic => diagnostic.range.start.line)).toEqual([3, 3])
    expect(errors.some(diagnostic => diagnostic.message === 'An alert rule named high-memory already exists.')).toBe(true)
  })
})
