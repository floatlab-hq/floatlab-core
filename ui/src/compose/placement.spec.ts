import { parse } from 'yaml'
import { describe, expect, it } from 'vitest'
import { composeHeader, inspectPlacement, readPlacement, writeComposeName, writePlacement } from './placement'

describe('Compose placement edits', () => {
  it('edits the name token and preserves formatting of the rest of a pasted file', () => {
    const source = '# hand edited\nname: old # header\nservices: {web: {image: nginx}}\n'
    const renamed = writeComposeName(source, 'new')
    expect(renamed).toBe(source.replace('old', 'new'))
    expect(composeHeader(renamed)).toEqual({ editable: true, name: 'new' })
    expect(writeComposeName('services: {}\n', 'test')).toBe('services: {}\nname: test\n')
    expect(parse(writeComposeName('{services: {}}', 'test')).name).toBe('test')
    expect(writeComposeName('\n# comment', 'test')).toBe('\n# comment\nname: test\n')
    expect(writeComposeName('services: [', 'test')).toBe('services: [')
  })

  it('fills empty and block scalars and respects a document end marker', () => {
    expect(writeComposeName('name:\nservices: {}\n', 'test')).toBe('name: test\nservices: {}\n')
    expect(writeComposeName('name: # comment\nservices: {}\n', 'test')).toBe('name: test # comment\nservices: {}\n')
    expect(writeComposeName('name: |\n  foo\nservices: {}\n', 'test')).toBe('name: test\nservices: {}\n')
    expect(writeComposeName('---\n# comment\n...\n', 'test')).toBe('---\n# comment\nname: test\n...\n')
  })

  it('updates only the nodes mapping and preserves node comments, schedules and extension fields', () => {
    const source = 'services: {web: {image: nginx}} # format\nx-fl-stack:\n  storage: {pool: data}\n  nodes:\n    # preferred\n    alpha: {type: primary}\n    beta: {type: backup, snapshots: d/21} # custom\n  failover: {mode: manual}\n'
    const changed = writePlacement(source, [{ name: 'beta', role: 'primary', snapshots: 'd/21' }, { name: 'alpha', role: 'backup', priority: 1, snapshots: 'h/24 d/60' }])
    expect(changed).toContain('services: {web: {image: nginx}} # format\nx-fl-stack:\n  storage: {pool: data}\n  nodes:\n    # preferred\n')
    expect(changed).toContain('# custom\n  failover: {mode: manual}\n')
    expect(readPlacement(changed)).toEqual([{ name: 'beta', role: 'primary', snapshots: 'd/21' }, { name: 'alpha', role: 'backup', priority: 1, snapshots: 'h/24 d/60' }])
    expect(readPlacement(writePlacement(changed, []))).toEqual([])
  })

  it('adds structure beneath valid source and preserves CRLF and flow mapping comments', () => {
    const source = 'services: {web: {image: nginx}}\r\n'
    const assignments = [{ name: 'alpha', role: 'primary' as const }]
    expect(writePlacement(source, assignments)).toBe(`${source}x-fl-stack:\r\n  nodes:\r\n    alpha:\r\n      type: primary\r\n`)
    const flow = 'services: {}\nx-fl-stack: {nodes: {beta: {type: primary}}} # annotation\n'
    const changed = writePlacement(flow, assignments)
    expect(readPlacement(changed)).toEqual(assignments)
    expect(changed).toMatch(/ # annotation\n$/)
    expect(readPlacement('x-fl-stack: {nodes: []}')).toBeUndefined()
  })

  it('sorts explicit priorities before legacy entries by name', () => {
    const source = 'x-fl-stack: { nodes: { z: {type: secondary}, a: {type: secondary}, b: {type: secondary, priority: 1}, t: {type: primary} } }'
    expect(readPlacement(source)?.map(node => node.name)).toEqual(['t', 'b', 'a', 'z'])
  })

  it('shows aliased placement without rewriting its shared anchor', () => {
    const source = 'x-primary: &primary {type: primary}\nx-fl-stack: {nodes: {alpha: *primary}}\n'
    expect(inspectPlacement(source)).toMatchObject({ editable: false, assignments: [{ name: 'alpha', role: 'primary' }] })
    expect(writePlacement(source, [])).toBe(source)
  })

  it('keeps node names visible and prevents removal of anchors used elsewhere', () => {
    const source = 'x-fl-stack:\n  nodes:\n    alpha: &rule {type: primary}\n    beta: {type: backup}\nx-rule: *rule\n'
    expect(inspectPlacement(source)).toMatchObject({ editable: false, assignments: [{ name: 'alpha' }, { name: 'beta' }] })
    expect(writePlacement(source, [{ name: 'beta', role: 'primary' }])).toBe(source)
    const unused = source.replace('x-rule: *rule\n', '')
    expect(inspectPlacement(unused)?.editable).toBe(true)
    const rewritten = writePlacement(unused, [{ name: 'beta', role: 'primary' }])
    expect(parse(rewritten)).toEqual({ 'x-fl-stack': { nodes: { beta: { type: 'primary' } } } })
  })
})
