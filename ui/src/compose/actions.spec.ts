import { describe, expect, it } from 'vitest'
import { parse } from 'yaml'
import { applyTextChanges, changeEnvironment, changePort, changeVolume, composeActions, environments, minimalTextChange, ports, volumeSettings } from './actions'

const source = `# top comment
x-service: &shared
  image: alpine
  environment: &environment
    FOO: shared # retain this comment
services:
  alpha:
    <<: *shared
    volumes:
      - data:/var/lib/data:nocopy # retain this comment
      - /tmp:/tmp:ro
  beta: *shared
  gamma:
    image: alpine
    environment:
      - KEEP=yes # keep
      - EDIT=old # edit
    ports: ["[::1]:8080:80/udp"] # port comment
volumes:
  data: {}
x-fl-stack:
  nodes:
    alpha: {type: primary, snapshots: h/24}
    beta: {type: backup, snapshots: h/24 d/60}
`
const action = (service: string, field: 'environment' | 'ports' | 'volumes', input = source) => composeActions(input).find(action => action.service === service && action.field === field)!

describe('Compose inline edits', () => {
  it('anchors actions to sections and offers volume settings only for managed writable mounts', () => {
    const actions = composeActions(source)
    expect(actions.filter(action => action.field === 'volumes').map(action => action.title)).toEqual(['Advanced Volume Settings · /var/lib/data'])
    expect(source.slice(action('gamma', 'environment').offset)).toMatch(/^environment:/)
    expect(source.slice(action('beta', 'ports').offset)).toMatch(/^beta:/)
    expect(composeActions('services: [')).toEqual([])
  })

  it('expands a short mount and retains its inline comment and existing options', () => {
    const mount = action('alpha', 'volumes')
    const draft = volumeSettings(source, mount)!
    draft.recordsize = '64K'
    draft.quota = '10G'
    draft.compression = 'zstd'
    expect(draft.snapshots[1]).toMatchObject({ node: 'beta', inherited: 'h/24 d/60', inherit: true })
    draft.snapshots[1].inherit = false
    draft.snapshots[1].value = 'd/14'
    const edited = applyTextChanges(source, changeVolume(source, mount, draft))
    expect(edited).toContain('} # retain this comment\n      - /tmp:/tmp:ro')
    expect(parse(edited, { merge: true }).services.alpha.volumes[0]).toMatchObject({
      type: 'volume', source: 'data', target: '/var/lib/data', volume: { nocopy: true },
      'x-fl-recordsize': '64K', 'x-fl-quota': '10G', 'x-fl-compression': 'zstd', 'x-fl-snapshot': { beta: 'd/14' },
    })
  })

  it('changes a long mount without replacing neighboring options and drops an inherited override', () => {
    const input = source.replace('data:/var/lib/data:nocopy # retain this comment', 'type: volume\n        source: data\n        target: /var/lib/data\n        x-fl-recordsize: 64K # restore default\n        volume:\n          nocopy: true # retain explicit option\n        x-fl-snapshot:\n          alpha: h/8 # primary comment\n          beta: d/14 # retained override')
    const mount = action('alpha', 'volumes', input)
    const draft = volumeSettings(input, mount)!
    draft.recordsize = ''
    draft.snapshots[0].inherit = true
    const edited = applyTextChanges(input, changeVolume(input, mount, draft))
    expect(edited).toContain('nocopy: true # retain explicit option')
    expect(edited).toContain('beta: d/14 # retained override')
    expect(edited).toContain('# restore default')
    expect(parse(edited).services.alpha.volumes[0]).toEqual({ type: 'volume', source: 'data', target: '/var/lib/data', volume: { nocopy: true }, 'x-fl-snapshot': { beta: 'd/14' } })
  })

  it('creates service-local overrides for merge keys, service aliases, and attribute aliases', () => {
    for (const service of ['alpha', 'beta']) {
      const edited = applyTextChanges(source, changeEnvironment(source, action(service, 'environment'), 'FOO', { name: 'FOO', value: 'mine', inherited: false }))
      expect(edited).toContain('FOO: shared # retain this comment')
      const services = parse(edited, { merge: true }).services
      expect(services[service]).toMatchObject({ image: 'alpine', environment: { FOO: 'mine' } })
      expect(services[service === 'alpha' ? 'beta' : 'alpha'].environment.FOO).toBe('shared')
    }
    const input = source.replace('<<: *shared', 'image: alpine\n    environment: *environment # reference comment')
    const edited = applyTextChanges(input, changeEnvironment(input, action('alpha', 'environment', input), 'FOO', { name: 'FOO', value: 'mine', inherited: false }))
    expect(edited).toContain('environment: {FOO: "mine"} # reference comment')
    expect(parse(edited, { merge: true }).services.beta.environment.FOO).toBe('shared')
  })

  it('keeps sibling consumers unchanged when editing the service that defines an anchor', () => {
    for (const definition of [
      '&shared # service definition\n    image: alpine\n    environment: {FOO: original}',
      '&shared {image: alpine, environment: {FOO: original}}',
    ]) {
      const input = `services:\n  owner: ${definition}\n  follower: *shared\n`
      const edited = applyTextChanges(input, changeEnvironment(input, action('owner', 'environment', input), 'FOO', { name: 'FOO', value: 'new', inherited: false }))
      const result = parse(edited, { merge: true }).services
      expect(result.owner).toEqual({ image: 'alpine', environment: { FOO: 'new' } })
      expect(result.follower).toEqual({ image: 'alpine', environment: { FOO: 'original' } })
      if (input.includes('# service definition')) expect(edited).toContain('# service definition')
    }
  })

  it('retains shared fields and shared mount items when editing the declaring service', () => {
    const input = `services:
  owner:
    image: alpine
    environment: &env
      FOO: original # retain value comment
    ports: &ports ["8080:80"]
    volumes:
      - &mount {type: volume, source: data, target: /data}
  follower:
    image: alpine
    environment: *env
    ports: *ports
    volumes: [*mount]
volumes:
  data: {}
`
    const withEnv = applyTextChanges(input, changeEnvironment(input, action('owner', 'environment', input), 'FOO', { name: 'FOO', value: 'new', inherited: false }))
    const withPort = applyTextChanges(withEnv, changePort(withEnv, action('owner', 'ports', withEnv), 0, { target: '80', published: '8081', protocol: 'tcp' }))
    const mount = action('owner', 'volumes', withPort)
    const settings = volumeSettings(withPort, mount)!
    settings.recordsize = '64K'
    const edited = applyTextChanges(withPort, changeVolume(withPort, mount, settings))
    const result = parse(edited, { merge: true }).services
    expect(result.owner).toMatchObject({ environment: { FOO: 'new' }, ports: [{ published: '8081' }], volumes: [{ 'x-fl-recordsize': '64K' }] })
    expect(result.follower).toEqual({ image: 'alpine', environment: { FOO: 'original' }, ports: ['8080:80'], volumes: [{ type: 'volume', source: 'data', target: '/data' }] })
    expect(edited).toContain('# retain value comment')
  })

  it('renames a variable inherited through a mapping merge while retaining local entries', () => {
    const input = 'x-env: &shared {OLD: old, KEEP: same}\nservices:\n  app:\n    environment:\n      <<: *shared # retain note\n      LOCAL: local # retain comment\n  peer:\n    environment: *shared\n'
    const edited = applyTextChanges(input, changeEnvironment(input, action('app', 'environment', input), 'OLD', { name: 'NEW', value: 'new', inherited: false }))
    expect(edited).toContain('# retain note')
    expect(edited).toContain('LOCAL: local # retain comment')
    expect(parse(edited, { merge: true }).services).toEqual({ app: { environment: { LOCAL: 'local', KEEP: 'same', NEW: 'new' } }, peer: { environment: { OLD: 'old', KEEP: 'same' } } })
  })

  it('removes a Flow YAML setting without discarding adjacent comments or options', () => {
    const input = source.replace('data:/var/lib/data:nocopy # retain this comment', '{type: volume, x-fl-recordsize: 64K, # record-size note\n          source: data, target: /var/lib/data}')
    const mount = action('alpha', 'volumes', input)
    const draft = volumeSettings(input, mount)!
    draft.recordsize = ''
    draft.quota = '2G'
    const edited = applyTextChanges(input, changeVolume(input, mount, draft))
    expect(edited).toContain('# record-size note')
    expect(edited).toContain('source: data, target: /var/lib/data, x-fl-quota: "2G"')
    expect(parse(edited).services.alpha.volumes[0]).toEqual({ type: 'volume', source: 'data', target: '/var/lib/data', 'x-fl-quota': '2G' })
  })

  it('adds missing fields and preserves the environment list form and comments', () => {
    const environment = action('gamma', 'environment')
    expect(environments(source, environment)[1]).toEqual({ name: 'EDIT', value: 'old', inherited: false })
    const edited = applyTextChanges(source, changeEnvironment(source, environment, 'EDIT', { name: 'RENAMED', value: 'a=b', inherited: false }))
    expect(edited).toContain('- "RENAMED=a=b" # edit')
    expect(edited).toContain('- KEEP=yes # keep')
    const newPort = action('alpha', 'ports')
    const withPort = applyTextChanges(edited, changePort(edited, newPort, -1, { target: '80', published: '', protocol: 'tcp' }))
    expect(parse(withPort, { merge: true }).services.alpha.ports).toEqual([{ target: 80, protocol: 'tcp' }])
  })

  it('edits an existing port and retains its address and nearby comment', () => {
    const port = action('gamma', 'ports')
    expect(ports(source, port)).toEqual([{ target: '80', published: '8080', protocol: 'udp' }])
    const edited = applyTextChanges(source, changePort(source, port, 0, { target: '80', published: '80', protocol: 'tcp' }))
    expect(edited).toContain('] # port comment')
    expect(parse(edited, { merge: true }).services.gamma.ports).toEqual([{ target: 80, published: '80', protocol: 'tcp', host_ip: '::1' }])
  })

  it('produces one minimal external editor replacement', () => {
    const before = 'name: first\n# comment\nservices: {}\n'
    const after = before.replace('first', 'second')
    expect(minimalTextChange(before, after)).toEqual({ start: 6, end: 11, text: 'second' })
    expect(applyTextChanges(before, [minimalTextChange(before, after)])).toBe(after)
  })
})
