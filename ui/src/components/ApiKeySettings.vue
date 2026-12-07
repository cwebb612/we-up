<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorText, type APIKey } from '../api'
import { ago, date } from '../format'

const keys = ref<APIKey[]>([])
const error = ref('')
const name = ref('')
const readOnly = ref(true)
const created = ref<APIKey | null>(null)

async function load() {
  try {
    keys.value = await api.apiKeys()
  } catch (err) {
    error.value = errorText(err)
  }
}
onMounted(load)

async function create() {
  error.value = ''
  try {
    created.value = await api.createAPIKey(name.value, readOnly.value)
    name.value = ''
    readOnly.value = true
    await load()
  } catch (err) {
    error.value = errorText(err)
  }
}

async function revoke(key: APIKey) {
  if (!confirm(`Revoke the key "${key.name}"? Scripts that use it stop working.`)) return
  error.value = ''
  try {
    await api.deleteAPIKey(key.id)
    await load()
  } catch (err) {
    error.value = errorText(err)
  }
}
</script>

<template>
  <section class="card">
    <h2>API keys</h2>
    <p class="muted">
      Scripts send a key as <code>Authorization: Bearer &lt;key&gt;</code>. See API.md in the repository for the
      endpoints.
    </p>
    <p v-if="error" class="error">{{ error }}</p>

    <div v-if="created" class="new-key">
      <p><strong>Copy the key "{{ created.name }}" now.</strong> It is not shown again.</p>
      <code>{{ created.key }}</code>
      <div class="actions">
        <button class="btn" @click="created = null">Done</button>
      </div>
    </div>

    <table v-if="keys.length > 0">
      <thead>
        <tr><th>Name</th><th>Key</th><th>Access</th><th>Created</th><th>Last used</th><th></th></tr>
      </thead>
      <tbody>
        <tr v-for="key in keys" :key="key.id">
          <td>{{ key.name }}</td>
          <td><code>wu_{{ key.prefix }}_…</code></td>
          <td>{{ key.read_only ? 'read-only' : 'full' }}</td>
          <td>{{ date(key.created_at) }}</td>
          <td>{{ ago(key.last_used_at) }}</td>
          <td><button class="btn danger" @click="revoke(key)">Revoke</button></td>
        </tr>
      </tbody>
    </table>

    <form class="add" @submit.prevent="create">
      <div class="field">
        <label for="key-name">New key name</label>
        <input id="key-name" v-model.trim="name" required maxlength="100" placeholder="grafana" />
      </div>
      <label class="check">
        <input v-model="readOnly" type="checkbox" />
        Read-only (can read data, cannot change monitors or webhooks)
      </label>
      <button class="btn primary">Create key</button>
    </form>
  </section>
</template>

<style scoped>
.add {
  max-width: 520px;
  margin-top: 20px;
}

.new-key {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 16px;
  padding: 12px;
  border: 1px solid var(--link);
  border-radius: 8px;
}

.new-key p {
  margin: 0;
}
</style>
