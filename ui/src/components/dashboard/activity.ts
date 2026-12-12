import { onBeforeUnmount } from 'vue'
import type { HttpApi, Node, Stack } from '@floatlab/client'
import { mutate, useManagementRequest } from './management'

export type ActivityProps = { api: HttpApi; nodes: Node[]; stacks: Stack[] }
export type ActivityEvents = { changed: []; unauthorized: [] }
export const choices = (values: string[]) => values.map(value => ({ value, label: value }))
export const severities = choices(['info', 'warning', 'critical'])
export const resources = (items: (Node | Stack)[]) => items.map(({ id, name }) => ({ label: name, value: id }))
export const resourceName = (items: (Node | Stack)[], id?: string | null) => items.find(item => item.id === id)?.name ?? id
export const timestamp = (value: string) => value ? new Date(value).toISOString() : ''
export function filtered(path: string, fields: Record<string, string>) {
  const params = new URLSearchParams()
  for (const [key, value] of Object.entries(fields)) if (value) params.set(key, value)
  return params.size ? path + '?' + params : path
}

export function useActivity(api: HttpApi, unauthorized: () => void) {
  const controller = new AbortController()
  onBeforeUnmount(() => controller.abort())
  const state = useManagementRequest(() => { if (!controller.signal.aborted) unauthorized() })
  async function read<T>(path: string): Promise<T> {
    return await api.request(path, { signal: controller.signal }) as T
  }
  async function change(path: string, method: 'POST' | 'PUT' | 'DELETE', body?: unknown) {
    await mutate(api, path, method, body)
  }
  return { ...state, read, change, signal: controller.signal }
}

// Lifecycle records can contain either plain text or structured before/after data.
export function detailFields(detail?: unknown): [string, string][] {
  if (detail == null || detail === '') return []
  function fields(value: unknown, label: string): [string, string][] {
    if (value && typeof value === 'object') {
      return Object.entries(value).flatMap(([key, child]) => fields(child, label ? label + ' · ' + key : key))
    }
    return [[label || 'Details', String(value ?? '—')]]
  }
  if (typeof detail !== 'string') return fields(detail, '')
  try { return fields(JSON.parse(detail), '') }
  catch { return [['Details', detail]] }
}
