// @vitest-environment node
import { existsSync, readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { parse } from 'yaml'
import { expect, it } from 'vitest'

const root = resolve(import.meta.dirname, '../..')
const methods = ['get', 'put', 'post', 'patch', 'delete', 'head', 'options', 'trace'] as const
type PathItem = { $ref?: string } & Partial<Record<typeof methods[number], { operationId: string }>>
type Contract = { paths: Record<string, PathItem> }

function managementOperations() {
  const documents = new Map<string, Contract>()
  function contract(file: string) {
    if (!documents.has(file)) documents.set(file, parse(readFileSync(resolve(root, '../api/openapi', file), 'utf8')))
    return documents.get(file)!
  }
  const expected = []
  for (const [route, item] of Object.entries(contract('openapi.yaml').paths)) {
    const path = item.$ref ? contract(item.$ref.split('#')[0]).paths[route] : item
    for (const method of methods) {
      const operation = path[method]
      if (!operation) continue
      expect(operation.operationId, method + ' ' + route).toBeTruthy()
      expected.push(operation.operationId + ' ' + method.toUpperCase() + ' ' + route)
    }
  }
  return expected
}

it('maps each management API method, path and operation ID to an existing Vue workflow exactly once', () => {
  const inventory = readFileSync(resolve(root, 'docs/api-coverage.md'), 'utf8')
  const directories = ['src/components', 'src/components/dashboard']
  const mapped = []
  for (const [, component, operation, route] of inventory.matchAll(/^\| [^|]+ \| `(\w+)` \| `(\w+)` \| `([^`]+)` \|$/gm)) {
    expect(directories.some(dir => existsSync(resolve(root, dir, component + '.vue'))), component).toBe(true)
    mapped.push(operation + ' ' + route)
  }
  expect(mapped.sort()).toEqual(managementOperations().sort())
})
