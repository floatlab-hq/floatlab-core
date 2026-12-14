import { commandSpec } from '@floatlab/client'
import type { FieldSchema, FormSchema } from './schema'

// Sign-in lives on the login screen. Keep the remaining operations in lab workflow order.
const operationIds = [
  'getHealth', 'getReadiness', 'listLabMembers', 'getLabStatus', 'createLabInvitation', 'joinLab',
  'listNodes', 'getNodeHealth', 'listPrefixPools', 'listNetworkPools', 'createNetworkPool',
  'getHostNetwork', 'applyHostNetwork', 'getHostNetworkChange', 'confirmHostNetworkChange',
  'listCatalogApps', 'previewCatalogNetwork', 'installCatalogApp', 'listStacks', 'createStack', 'startStack', 'getStack',
  'getStackStatus', 'getStackContainers', 'deleteStack', 'getOperation', 'moveStack',
  'listBackupTargets', 'putBackupTarget', 'triggerReplication', 'listReplicationJobs',
  'getBackupConfig', 'listBackupSnapshots', 'restoreBackup', 'previewStackFailover', 'triggerStackFailover',
]

const hints: Record<string, string> = {
  'Idempotency-Key': 'Leave blank to generate a key. Reuse a key only when retrying the same request.',
  invitation: 'Paste the complete invitation JSON with lab_id, bootstrap_url, token, fingerprint and expires_at.',
  peer_url: 'Advertised HTTPS URL of the joining host, e.g. https://192.0.2.2:9443.',
  raft_address: 'Joining host and Raft port, e.g. 192.0.2.2:4002.',
  rqlite_address: 'Joining host and rqlite port, e.g. 192.0.2.2:4001.',
  node_ids: 'JSON array of eligible node IDs, e.g. ["node-id"].',
  config: 'Paste the current config JSON and edit version, excluded_macs, bonds, ipv4, dns_servers or default_pool_id. Static ipv4 uses mode, address, netmask and gateway.',
  snapshots: 'JSON array with one entry per dataset, e.g. [{"dataset":"floatlab/web/data","snapshot":"fl-ABC123"}].',
  schedule: 'For example, m/240 h/24 d/28.',
  recovery_point: 'Copy the recovery_point returned by the failover preview.',
  purge: 'Leave off to retain workload data. Turning this on permanently deletes the data.',
}

type Property = {
  type?: string
  description?: string
  deprecated?: boolean
  default?: unknown
  enum?: string[]
  properties?: Record<string, Property>
  required?: string[]
}

function field(key: string, name: string, property: Property = {}, required = false): FieldSchema {
  const base = {
    key, label: name.replaceAll('_', ' '), required,
    description: hints[name] ?? property.description,
  }
  if (property.type === 'boolean') {
    return { ...base, type: 'boolean', default: typeof property.default === 'boolean' ? property.default : undefined }
  }
  if (property.enum) return { ...base, type: 'enum', options: property.enum.map(value => ({ value, label: value })) }
  if (property.type === 'object' || property.type === 'array') return { ...base, type: 'multiline' }
  return { ...base, type: name === 'compose_file' ? 'multiline' : 'string' }
}

const modules = commandSpec.command.commands?.find(group => group.name === 'api')?.commands ?? []
const commands = modules.flatMap(group => (group.commands ?? []).map(command => ({ module: group.name, command })))

export const labOperations = operationIds.map(value => {
  const entry = commands.find(({ command }) => command.name === value)
  const http = entry?.command.metadata?.find(item => item.name === 'floatlab')?.value.http
  if (!entry || !http) throw new Error(`Missing lab operation ${value}`)
  const { module, command } = entry
  const idLabel = value === 'startStack' ? 'Stack ID or name' : http.path.startsWith('/stacks/') ? 'Stack ID' : 'Node ID'
  const fields = http.parameters.map(parameter => {
    const name = parameter.name === 'id' ? idLabel : parameter.name
    return field(parameter.option, name, parameter.schema, parameter.required && name !== 'Idempotency-Key')
  })
  const content = http.requestBody?.content
  const json = content?.['application/json']?.schema as Property | undefined
  const properties = Object.entries(json?.properties ?? {}).filter(([, property]) => !property.deprecated)
  for (const [name, property] of properties) {
    fields.push(field(name, name, property, json?.required?.includes(name)))
  }
  if (content?.['application/yaml']) {
    fields.push({
      key: '--body', label: 'Compose YAML', type: 'multiline',
      description: 'Paste Compose to create and start by name. Leave blank to start an existing stack by ID.',
    })
  }
  const schema: FormSchema = { name: value, fields }
  return {
    value, label: `${http.method} ${http.path}`, description: command.description ?? '', schema,
    // Pass argument tokens directly. Re-parsing a command line would change quotes and multiline Compose.
    args(values: Record<string, unknown>): string[] {
      const args = ['api', module, value]
      for (const { option } of http.parameters) {
        if (values[option] !== undefined) args.push(`${option}=${values[option]}`)
      }
      if (json) {
        const body = Object.fromEntries(properties.map(([key, property]) => {
          const input = values[key]
          if (typeof input === 'string' && (property.type === 'array' || property.type === 'object')) {
            try { return [key, JSON.parse(input)] }
            catch { throw new Error(`Enter valid JSON for ${key}.`) }
          }
          return [key, input]
        }))
        args.push(`--body=${JSON.stringify(body)}`)
      } else if (values['--body'] !== undefined) {
        args.push('--content-type=application/yaml', `--body=${values['--body']}`)
      }
      return args
    },
  }
})
