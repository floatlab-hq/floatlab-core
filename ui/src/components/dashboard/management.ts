import { ref } from 'vue'
import { ApiError, idempotencyKey, type HttpApi } from '@floatlab/client'

export function useManagementRequest(unauthorized: () => void) {
  const busy = ref(false)
  const error = ref('')
  const notice = ref('')
  async function run(action: () => Promise<void>) {
    if (busy.value) return
    busy.value = true
    error.value = notice.value = ''
    try {
      await action()
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 401) unauthorized()
      else error.value = cause instanceof Error ? cause.message : 'Request failed'
    } finally {
      busy.value = false
    }
  }
  return { busy, error, notice, run }
}

export function mutate(api: HttpApi, path: string, method: 'POST' | 'PUT' | 'DELETE', body?: unknown) {
  return api.request(path, { method, headers: { 'idempotency-key': idempotencyKey() }, body: JSON.stringify(body) })
}
