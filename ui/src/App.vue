<script setup lang="ts">
import { onBeforeUnmount, ref, shallowRef } from 'vue'
import { ApiError, type LoginRequest } from '@floatlab/client'
import { browserApi } from './api/client'
import LoginForm from './components/LoginForm.vue'
import LiveDashboard from './components/dashboard/LiveDashboard.vue'
const session = shallowRef<ReturnType<typeof browserApi>>()
const busy = ref(false)
const error = ref('')
const sessionKey = 'floatlab.session'
let expiry: ReturnType<typeof setTimeout> | undefined
let generation = 0

function cancelPendingSessionWork() {
  generation++
  clearTimeout(expiry)
}

function logout() {
  cancelPendingSessionWork()
  session.value = undefined
  busy.value = false
  try { window.sessionStorage.removeItem(sessionKey) } catch { /* Storage may be unavailable. */ }
}

function activateSession(token: string, expiresAt: number) {
  clearTimeout(expiry)
  session.value = browserApi(token)
  expiry = setTimeout(logout, expiresAt - Date.now())
}

function restoreSession() {
  try {
    const saved = window.sessionStorage.getItem(sessionKey)
    if (saved === null) return
    const { token, expiresAt } = JSON.parse(saved)
    if (typeof token === 'string' && token && Number.isFinite(expiresAt) && expiresAt > Date.now()) {
      activateSession(token, expiresAt)
      return
    }
  } catch { /* Ignore unreadable session storage. */ }
  logout()
}

async function login(credentials: LoginRequest) {
  busy.value = true; error.value = ''
  const request = ++generation
  try {
    const token = await browserApi().createAuthToken(credentials)
    if (request !== generation) return
    const expiresAt = Date.now() + token.expires_in * 1000
    activateSession(token.access_token, expiresAt)
    try {
      window.sessionStorage.setItem(sessionKey, JSON.stringify({ token: token.access_token, expiresAt }))
    } catch { /* Keep the active session when storage is unavailable. */ }
  } catch (cause) {
    if (request === generation) error.value = cause instanceof ApiError ? cause.message : 'Could not sign in'
  } finally { if (request === generation) busy.value = false }
}
restoreSession()
onBeforeUnmount(cancelPendingSessionWork)
</script>
<template>
  <LiveDashboard v-if="session" :api="session" @logout="logout" />
  <LoginForm v-else :busy="busy" :error="error" @submit="login" />
</template>
