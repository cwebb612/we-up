<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, apiDocsUrl, errorText, type APIKey } from '../api'
import { ask } from '../confirm'
import { ago, date } from '../format'

const keys = ref<APIKey[]>([])
const loaded = ref(false)
const formOpen = ref(false)
const error = ref('')
const name = ref('')
const fullAccess = ref(false)
const created = ref<APIKey | null>(null)
const copied = ref(false)

async function load() {
  try {
    keys.value = await api.apiKeys()
    loaded.value = true
  } catch (err) {
    error.value = errorText(err)
  }
}
onMounted(load)

async function create() {
  error.value = ''
  copied.value = false
  try {
    created.value = await api.createAPIKey(name.value, !fullAccess.value)
    name.value = ''
    fullAccess.value = false
    formOpen.value = false
    await load()
  } catch (err) {
    error.value = errorText(err)
  }
}

// navigator.clipboard exists only on https or localhost. On a plain-http LAN
// address the user selects the key and copies it by hand.
const canCopy = typeof navigator.clipboard?.writeText === 'function'

async function copy() {
  if (!created.value?.key) return
  await navigator.clipboard.writeText(created.value.key)
  copied.value = true
}

async function revoke(key: APIKey) {
  const yes = await ask({
    title: `Revoke "${key.name}"?`,
    text: 'Anything that uses this key stops working at once.',
    action: 'Revoke key',
  })
  if (!yes) return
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
  <div class="page-head">
    <h1>API keys</h1>
    <div class="actions">
      <a :href="apiDocsUrl" target="_blank" rel="noopener" class="btn">API docs ↗</a>
      <button v-if="keys.length > 0 && !formOpen" class="btn primary" @click="formOpen = true">Create key</button>
    </div>
  </div>
  <p v-if="error" class="error">{{ error }}</p>

  <div v-if="created" class="new-key">
    <p><strong>Copy this key now.</strong> It is shown only once.</p>
    <code class="key">{{ created.key }}</code>
    <div class="actions">
      <button v-if="canCopy" class="btn primary" @click="copy">{{ copied ? 'Copied' : 'Copy key' }}</button>
      <button class="btn" @click="created = null">Done</button>
    </div>
  </div>

  <ul v-if="keys.length > 0" class="keys">
    <li v-for="key in keys" :key="key.id">
      <div class="who">
        <strong>{{ key.name }}</strong>
        <span class="tag">{{ key.read_only ? 'Read only' : 'Read and change' }}</span>
        <span class="muted meta">
          <code>wu_{{ key.prefix }}_…</code> · created {{ date(key.created_at) }} · last used {{ ago(key.last_used_at) }}
        </span>
      </div>
      <button class="btn danger" @click="revoke(key)">Revoke</button>
    </li>
  </ul>

  <form v-if="formOpen || (loaded && keys.length === 0)" class="key-form" @submit.prevent="create">
    <h2>{{ keys.length === 0 ? 'Create your first key' : 'Create a key' }}</h2>
    <div class="field">
      <label for="key-name">Name</label>
      <input id="key-name" v-model.trim="name" required maxlength="100" placeholder="grafana" />
    </div>
    <label class="check">
      <input v-model="fullAccess" type="checkbox" />
      Allow changes to monitors and webhooks
    </label>
    <div class="actions">
      <button class="btn primary">Create key</button>
      <button v-if="formOpen && keys.length > 0" type="button" class="btn" @click="formOpen = false">Cancel</button>
    </div>
  </form>
</template>

<style scoped>
.new-key {
  display: flex;
  flex-direction: column;
  gap: 10px;
  max-width: 680px;
  margin-bottom: 20px;
  padding: 16px;
  border: 1px solid var(--link);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.new-key p {
  margin: 0;
}

.key {
  padding: 10px;
  border-radius: 8px;
  background: var(--bg);
  user-select: all;
}

.keys {
  margin: 20px 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.keys li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 14px 16px;
}

.keys li + li {
  border-top: 1px solid var(--border);
}

.who {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  min-width: 0;
}

.meta {
  flex-basis: 100%;
  font-size: 0.9rem;
}

.tag {
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 999px;
  font-size: 0.8rem;
  color: var(--text-muted);
}

.key-form {
  max-width: 680px;
  margin-top: 24px;
  padding: 20px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}
</style>
