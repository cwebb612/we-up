import { reactive } from 'vue'
import { api, errorText } from './api'

export const session = reactive({
  loaded: false,
  error: '',
  setupRequired: false,
  username: '',
})

export async function loadSession() {
  let status
  try {
    status = await api.authStatus()
  } catch (err) {
    session.error = errorText(err)
    return
  }
  session.error = ''
  session.setupRequired = status.setup_required
  session.username = status.logged_in ? (status.username ?? '') : ''
  session.loaded = true
}

export async function logout() {
  await api.logout()
  session.username = ''
}
