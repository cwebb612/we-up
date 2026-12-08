<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { RouterLink } from 'vue-router'
import { api, errorText, type Webhook, type WebhookInput } from '../api'
import { ask } from '../confirm'

const webhooks = ref<Webhook[]>([])
const loaded = ref(false)
const error = ref('')
const results = ref<Record<number, { ok: boolean; text: string }>>({})

const formOpen = ref(false)
const editing = ref<Webhook | null>(null)
const name = ref('')
const url = ref('')
const secret = ref('')
const removeSecret = ref(false)

async function load() {
  try {
    webhooks.value = await api.webhooks()
    loaded.value = true
  } catch (err) {
    error.value = errorText(err)
  }
}
onMounted(load)

function open(webhook: Webhook | null) {
  formOpen.value = true
  editing.value = webhook
  name.value = webhook?.name ?? ''
  url.value = webhook?.url ?? ''
  secret.value = ''
  removeSecret.value = false
}

function close() {
  formOpen.value = false
  editing.value = null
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
    const saved = await (webhook ? api.updateWebhook(webhook.id, input) : api.createWebhook(input))
    close()
    if (!webhook) await test(saved)
  })
}

async function test(webhook: Webhook) {
  results.value[webhook.id] = { ok: true, text: 'Sending a test webhook…' }
  try {
    await api.testWebhook(webhook.id)
    results.value[webhook.id] = { ok: true, text: 'Test webhook sent. Check that it arrived.' }
  } catch (err) {
    results.value[webhook.id] = { ok: false, text: `Test failed: ${errorText(err)}` }
  }
}

async function remove(webhook: Webhook) {
  const yes = await ask({
    title: `Delete "${webhook.name}"?`,
    text: 'We Up sends nothing more to this URL.',
    action: 'Delete webhook',
  })
  if (yes) await run(() => api.deleteWebhook(webhook.id))
}
</script>

<template>
  <div class="page-head">
    <h1>Webhooks</h1>
    <div class="actions">
      <RouterLink to="/webhooks/reference" class="btn">Documentation</RouterLink>
      <button v-if="webhooks.length > 0 && !formOpen" class="btn primary" @click="open(null)">Add webhook</button>
    </div>
  </div>
  <p v-if="error" class="error">{{ error }}</p>

  <ul v-if="webhooks.length > 0" class="hooks">
    <li v-for="webhook in webhooks" :key="webhook.id" :class="{ off: !webhook.active }">
      <div class="hook-main">
        <div class="who">
          <strong>{{ webhook.name }}</strong>
          <span v-if="!webhook.active" class="tag">Paused</span>
          <span v-if="webhook.has_secret" class="tag">Signed</span>
          <code>{{ webhook.url }}</code>
        </div>
        <div class="actions">
          <button class="btn" @click="test(webhook)">Send test</button>
          <button class="btn" @click="open(webhook)">Edit</button>
          <button class="btn" @click="run(() => api.updateWebhook(webhook.id, { active: !webhook.active }))">
            {{ webhook.active ? 'Pause' : 'Resume' }}
          </button>
          <button class="btn danger" @click="remove(webhook)">Delete</button>
        </div>
      </div>
      <p v-if="results[webhook.id]" class="result" :class="{ error: !results[webhook.id]!.ok }">
        {{ results[webhook.id]!.text }}
      </p>
    </li>
  </ul>

  <form v-if="formOpen || (loaded && webhooks.length === 0)" class="hook-form" @submit.prevent="save">
    <h2>{{ editing ? `Edit "${editing.name}"` : webhooks.length === 0 ? 'Add your first webhook' : 'Add a webhook' }}</h2>
    <div class="field">
      <label for="wh-url">URL</label>
      <input id="wh-url" v-model.trim="url" type="url" required placeholder="https://example.com/webhook" />
    </div>
    <div class="field">
      <label for="wh-name">Name</label>
      <input id="wh-name" v-model.trim="name" required maxlength="100" placeholder="Phone" />
    </div>
    <details class="more" :open="editing?.has_secret">
      <summary>Signature (optional)</summary>
      <div class="field">
        <label for="wh-secret">Secret</label>
        <input id="wh-secret" v-model="secret" type="password" autocomplete="off" maxlength="256" />
        <span class="hint">
          Each request gets the header <code>X-WeUp-Signature: sha256=&lt;hex&gt;</code>, an HMAC-SHA256 of the
          request body keyed with this secret.
          <template v-if="editing?.has_secret">Leave empty to keep the current secret.</template>
        </span>
      </div>
      <label v-if="editing?.has_secret" class="check">
        <input v-model="removeSecret" type="checkbox" :disabled="secret !== ''" />
        Remove the secret
      </label>
    </details>
    <div class="actions">
      <button class="btn primary">{{ editing ? 'Save changes' : 'Add and send a test' }}</button>
      <button v-if="formOpen && webhooks.length > 0" type="button" class="btn" @click="close">Cancel</button>
    </div>
  </form>
</template>

<style scoped>
.hooks {
  margin: 20px 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.hooks li {
  padding: 14px 16px;
}

.hooks li + li {
  border-top: 1px solid var(--border);
}

.hooks li.off .who {
  opacity: 0.6;
}

.hook-main {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.who {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
  min-width: 0;
}

.who code {
  flex-basis: 100%;
  color: var(--text-muted);
}

.tag {
  padding: 0 8px;
  border: 1px solid var(--border);
  border-radius: 999px;
  font-size: 0.8rem;
  color: var(--text-muted);
}

.result {
  margin: 8px 0 0;
}

.hook-form {
  max-width: 680px;
  margin-top: 24px;
  padding: 20px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.more {
  margin-bottom: 16px;
}

.more summary {
  margin-bottom: 10px;
  cursor: pointer;
  font-weight: 600;
}
</style>
