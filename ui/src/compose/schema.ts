import type { JSONSchema } from 'yaml-language-server/out/src/languageservice/jsonSchema.js'
import upstream from './compose-spec.json'
import { compressionModes, quotaPattern, recordSizes } from './actions'

export const composeSchemaURI = 'floatlab://schemas/compose'
const schedule = { type: 'string', description: 'Snapshot retention tiers, such as h/24 d/60.', examples: ['h/24', 'h/24 d/60'] }
const positiveDuration = '\\+?(?=.*[1-9])(?:(?:[0-9]+(?:\\.[0-9]*)?|\\.[0-9]+)(?:ns|us|µs|μs|ms|s|m|h))+'
const duration = { type: 'string', pattern: `^${positiveDuration}$`, examples: ['30s', '5m'] }
const optionalDuration = { ...duration, pattern: `^(?:${positiveDuration})?$` }

function addFloatLabOptions(scope: JSONSchema, options: Record<string, JSONSchema> = {}) {
  const patterns = scope.patternProperties!
  patterns['^x-(?!fl-)'] = patterns['^x-']!
  delete patterns['^x-']
  for (const [key, definition] of Object.entries(options)) scope.properties![key] = { title: key, ...definition }
}

// This is the schema shipped by compose-go v2.11.0, which also validates deployments.
const schema = upstream as unknown as JSONSchema
const service = schema.$defs!.service
const mounts = (service.properties!.volumes as JSONSchema).items as JSONSchema
const longMount = mounts.oneOf![1] as JSONSchema
schema.$id = composeSchemaURI
Object.assign(schema.properties!.services as JSONSchema, { defaultSnippets: [{ body: { '${1:app}': { image: '${2:alpine}' } } }] })
addFloatLabOptions(schema, {
  'x-fl-stack': {
    type: 'object', additionalProperties: false, required: ['nodes'],
    description: 'FloatLab placement, failover, and storage settings.',
    properties: {
      nodes: {
        type: 'object', minProperties: 1,
        additionalProperties: {
          type: 'object', required: ['type'], additionalProperties: false,
          properties: {
            type: { enum: ['primary', 'secondary', 'backup'] },
            priority: { type: 'integer', minimum: 1, description: 'Lower values have higher priority within the same role.' },
            snapshots: schedule,
          },
        },
      },
      network: {
        type: 'object', additionalProperties: false,
        properties: {
          allow_from: {
            description: 'Stack UUIDs allowed to connect to this app’s declared private ports. Lab hosts always have access.',
            type: 'array', uniqueItems: true,
            items: { type: 'string', pattern: '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' },
          },
        },
      },
      failover: {
        type: 'object', additionalProperties: false,
        properties: {
          mode: { enum: ['manual', 'auto'] },
          auto_trigger_after: optionalDuration,
        },
      },
      storage: {
        type: 'object', additionalProperties: false,
        properties: { pool: { type: 'string', examples: ['floatlab'] } },
      },
    },
  },
  'x-fl-network-pool': { type: 'string', description: 'FloatLab network pool for published ports.' },
  'x-fl-health-timeout': { ...optionalDuration, description: 'Maximum time to wait for the workload to become healthy.' },
  'x-fl-alert-rules': {
    type: 'array',
    items: {
      type: 'object', additionalProperties: false, required: ['name', 'metric', 'comparator', 'duration', 'severity', 'message'],
      properties: {
        name: { type: 'string', minLength: 1 },
        metric: { enum: ['container_cpu_percent', 'container_memory_percent', 'container_restart_count', 'managed_volume_used_percent', 'managed_volume_free_bytes'] },
        service: { type: 'string' }, mount: { type: 'string' },
        comparator: { enum: ['lt', 'lte', 'eq', 'gte', 'gt'] },
        threshold: { type: 'number' }, duration,
        severity: { type: 'string', minLength: 1 }, message: { type: 'string', minLength: 1 },
      },
    },
  },
})
addFloatLabOptions(service, {
  'x-fl-one-shot': { type: 'boolean', description: 'Wait for the service to complete successfully during readiness checks.' },
  'x-fl-auto-upgrade': { enum: ['disabled', 'patch', 'minor', 'major'] },
  'x-fl-managed-image': { type: 'string' },
})
addFloatLabOptions(longMount, {
  'x-fl-recordsize': { type: 'string', pattern: '^(([48]|16|32|64|128|256|512)[kK]|1[mM])$', examples: recordSizes },
  'x-fl-quota': { type: 'string', pattern: quotaPattern, examples: ['10G', 'none'] },
  'x-fl-compression': { type: 'string', pattern: '^(?:[nN][oO][nN][eE]|[lL][zZ]4|[gG][zZ][iI][pP]|[zZ][sS][tT][dD])$', examples: compressionModes },
  'x-fl-snapshot': { oneOf: [schedule, { type: 'object', additionalProperties: schedule }], description: 'Override the primary schedule or the schedules for named nodes.' },
})
addFloatLabOptions(schema.$defs!.volume)

export const composeSchema = schema
