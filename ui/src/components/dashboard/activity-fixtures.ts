import type { HttpApi } from '@floatlab/client'
import { node, stack } from '../../dashboard/live-fixtures'

export const alert = { id: 'a1', message: 'Memory usage above 90%', severity: 'warning', node_id: node.id, stack_id: stack.id, state: 'active', rule_id: 'memory', created_at: node.created_at, labels: { service: 'web' }, resource: { pool: 'tank' }, evaluation_state: 'firing' }
export const notification = { id: 'n1', alert_id: alert.id, severity: 'warning', title: 'Memory pressure', body: 'Check memory limits for plex.', node_id: node.id, state: 'unread', created_at: node.created_at }
export const builtIn = { id: 'memory', name: 'Service memory', severity: 'warning', condition: 'memory > 90', enabled: true, built_in: true, thresholds: { warning: 90, critical: 98 }, threshold_unit: 'percent', for_duration: '5m', critical_for_duration: '5m', recovery_duration: '2m', evaluations: [{ state: 'firing', observed: 96, labels: { app: stack.name }, evaluated_at: node.created_at }] }
export const custom = { id: 'local', name: 'High CPU', severity: 'warning', condition: 'cpu_usage_percent > 90', recovery_condition: 'cpu_usage_percent < 70', freshness_query: 'timestamp(cpu_usage_percent)', max_sample_age: '2m', recovery_duration: '1m', node_id: node.id, enabled: true, annotations: { description: 'CPU pressure' } }
export const data: Record<string, unknown> = {
  '/stacks/stack-1/alerts': { rows: [['app-rule', 'CPU saturation']] },
  '/alerts': [alert], '/alerts/a1': alert, '/notifications': [notification], '/notifications/n1': notification,
  '/alert-rules': [builtIn, custom], '/alert-rules/memory': builtIn, '/alert-rules/local': custom,
  '/logs/audit': [{ id: 'audit', actor: 'operator', resource_id: stack.id, action: 'stack.start', outcome: 'success', ts: node.created_at, details: '{"before":{"state":"Idle"}}' }],
  '/logs/search': [{ ts: node.created_at, stream: 'stderr', msg: 'Unable to read file', level: 'error', labels: { service: 'web' } }],
  '/stats/query': { series: [{ name: 'Available memory', labels: { host: node.name }, points: [{ ts: Date.parse(node.created_at), value: 2048 }] }] },
}
export const activityApi: HttpApi = {
  async request(path, options) {
    if (path === '/events') {
      await options?.onChunk?.('event: stack.state\ndata: {"stack_id":"stack-1","from":"Idle","to":"RunningPrimary"}\n\n')
      return
    }
    return data[path.split('?')[0]]
  },
}
export const activityProps = { api: activityApi, nodes: [node], stacks: [stack] }
