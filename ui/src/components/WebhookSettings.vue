<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { api, errorText, type Webhook, type WebhookInput } from '../api'

const webhooks = ref<Webhook[]>([])
const error = ref('')
const results = ref<Record<number, string>>({})

const editing = ref<Webhook | null>(null)
const name = ref('')
const url = ref('')
const secret = ref('')
const removeSecret = ref(false)

async function load() {
  try {
    webhooks.value = await api.webhooks()
  } catch (err) {
    error.value = errorText(err)
  }
}
onMounted(load)

function edit(webhook: Webhook | null) {
  editing.value = webhook
  name.value = webhook?.name ?? ''
  url.value = webhook?.url ?? ''
  secret.value = ''
  removeSecret.value = false
}

async function run(change: () => Promise<unknown>) {
  error.value = ''
  try {
    await change()
    await load()
  } catch (err) {
    error.value = errorText(err)
  }
}

function save() {
  const input: WebhookInput = { name: name.value, url: url.value }
  if (secret.value) input.secret = secret.value
  else if (removeSecret.value) input.secret = ''
  const webhook = editing.value
  return run(async () => {
    await (webhook ? api.updateWebhook(webhook.id, input) : api.createWebhook(input))
    edit(null)
  })
}

async function test(webhook: Webhook) {
  results.value[webhook.id] = 'Sending…'
  try {
    await api.testWebhook(webhook.id)
    results.value[webhook.id] = 'Sent.'
  } catch (err) {
    results.value[webhook.id] = errorText(err)
  }
}

function remove(webhook: Webhook) {
  if (confirm(`Delete the webhook "${webhook.name}"?`)) return run(() => api.deleteWebhook(webhook.id))
}
</script>

<template>
  <section class="card">
    <h2>Webhooks</h2>
    <p class="muted">
      We Up sends a JSON POST to every active webhook when a monitor goes down or comes back up, and when a certificate
      is about to expire.
    </p>
    <p v-if="error" class="error">{{ error }}</p>

    <table v-if="webhooks.length > 0">
      <thead>
        <tr><th>Name</th><th>URL</th><th>Secret</th><th></th></tr>
      </thead>
      <tbody>
        <tr v-for="webhook in webhooks" :key="webhook.id">
          <td>
            {{ webhook.name }}
            <span v-if="!webhook.active" class="muted">(paused)</span>
          </td>
          <td><code>{{ webhook.url }}</code></td>
          <td>{{ webhook.has_secret ? 'yes' : 'no' }}</td>
          <td>
            <div class="actions">
              <button class="btn" @click="test(webhook)">Test</button>
              <button class="btn" @click="edit(webhook)">Edit</button>
              <button class="btn" @click="run(() => api.updateWebhook(webhook.id, { active: !webhook.active }))">
                {{ webhook.active ? 'Pause' : 'Resume' }}
              </button>
              <button class="btn danger" @click="remove(webhook)">Delete</button>
            </div>
            <span v-if="results[webhook.id]" class="muted">{{ results[webhook.id] }}</span>
          </td>
        </tr>
      </tbody>
    </table>

    <form class="add" @submit.prevent="save">
      <h3>{{ editing ? `Edit "${editing.name}"` : 'Add a webhook' }}</h3>
      <div class="field">
        <label for="wh-name">Name</label>
        <input id="wh-name" v-model.trim="name" required maxlength="100" placeholder="ntfy" />
      </div>
      <div class="field">
        <label for="wh-url">URL</label>
        <input id="wh-url" v-model.trim="url" type="url" required placeholder="https://ntfy.sh/my-topic" />
      </div>
      <div class="field">
        <label for="wh-secret">Secret (optional)</label>
        <input id="wh-secret" v-model="secret" type="password" autocomplete="off" maxlength="256" />
        <span class="hint">
          If set, each request has an <code>X-WeUp-Signature</code> header to check.
          <template v-if="editing?.has_secret">Leave empty to keep the current secret.</template>
        </span>
      </div>
      <label v-if="editing?.has_secret" class="check">
        <input v-model="removeSecret" type="checkbox" :disabled="secret !== ''" />
        Remove the secret
      </label>
      <div class="actions">
        <button class="btn primary">{{ editing ? 'Save' : 'Add webhook' }}</button>
        <button v-if="editing" type="button" class="btn" @click="edit(null)">Cancel</button>
      </div>
    </form>
  </section>
</template>

<style scoped>
.add {
  max-width: 520px;
  margin-top: 20px;
}

h3 {
  margin: 0 0 12px;
  font-size: 1rem;
}
</style>
