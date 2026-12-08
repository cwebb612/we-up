<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { api, errorText, type MonitorInput, type MonitorType } from '../api'
import { duration } from '../format'
import { ask } from '../confirm'
import { refresh } from '../live'

const props = defineProps<{ id?: number }>()
const router = useRouter()

const defaults: MonitorInput = {
  name: '',
  type: 'http',
  target: '',
  interval_s: 60,
  timeout_s: 10,
  retries: 2,
  keyword: '',
  ignore_tls: false,
  active: true,
}

const form = ref<MonitorInput>({ ...defaults })
const originalName = ref('')
const error = ref('')
const busy = ref(false)

const kinds: { type: MonitorType; title: string; text: string; label: string; placeholder: string; help: string }[] = [
  {
    type: 'http',
    title: 'Website or web app',
    text: 'Anything you open in a browser: a dashboard, an API, Home Assistant, Jellyfin.',
    label: 'URL',
    placeholder: 'https://nas.lan',
    help: 'Up when the page answers with a status from 200 to 399.',
  },
  {
    type: 'tcp',
    title: 'Service on a port',
    text: 'A service without a web page: SSH, a database, MQTT, a game server.',
    label: 'Host and port',
    placeholder: 'nas.lan:22',
    help: 'Up when the port accepts a connection.',
  },
  {
    type: 'ping',
    title: 'Device on the network',
    text: 'A machine that must be on: a router, a switch, a NAS, a printer.',
    label: 'Host name or IP address',
    placeholder: '192.168.1.10',
    help: 'Up when the device answers ping.',
  },
]
const kind = computed(() => kinds.find((entry) => entry.type === form.value.type)!)

const intervals = [30, 60, 120, 300, 600, 1800, 3600]
const intervalChoices = computed(() =>
  intervals.includes(form.value.interval_s) ? intervals : [...intervals, form.value.interval_s].sort((a, b) => a - b),
)

// The form asks for "failed checks before down" because that is what the
// user decides; the API stores it as retries, which is one less.
const failuresBeforeDown = computed({
  get: () => form.value.retries + 1,
  set: (value: number) => (form.value.retries = value - 1),
})

const timingSummary = computed(
  () =>
    `Every ${duration(form.value.interval_s)}. Down after ${failuresBeforeDown.value} failed ` +
    `${failuresBeforeDown.value === 1 ? 'check' : 'checks in a row'}.`,
)

const timeoutChoices = computed(() =>
  [...new Set([2, 5, 10, 20, 30, form.value.timeout_s])]
    .filter((seconds) => seconds < form.value.interval_s)
    .sort((a, b) => a - b),
)

watch(
  () => form.value.interval_s,
  (interval) => {
    if (form.value.timeout_s >= interval) form.value.timeout_s = Math.max(1, Math.min(10, interval - 1))
  },
)

// Points out an address that does not fit the selected kind, because that is
// the most common reason a new monitor fails at once.
const targetWarning = computed(() => {
  const target = form.value.target.trim()
  if (!target) return null
  const isUrl = /^https?:\/\//i.test(target)
  const hasPort = /:\d+$/.test(target)
  if (form.value.type === 'http' && !isUrl) {
    return { text: 'A URL starts with http:// or https://.', fix: () => (form.value.target = `http://${target}`), action: `Use http://${target}` }
  }
  if (form.value.type !== 'http' && isUrl) {
    return { text: 'This is a web address.', fix: () => (form.value.type = 'http'), action: 'Watch it as a website' }
  }
  if (form.value.type === 'tcp' && !hasPort) {
    return { text: 'Add the port after a colon, for example nas.lan:22.', fix: null, action: '' }
  }
  if (form.value.type === 'ping' && hasPort) {
    return { text: 'Ping does not use a port.', fix: () => (form.value.type = 'tcp'), action: 'Check the port instead' }
  }
  return null
})

const suggestedName = computed(() => {
  const target = form.value.target.trim()
  if (!target) return ''
  try {
    return new URL(/^https?:\/\//i.test(target) ? target : `http://${target}`).hostname
  } catch {
    return target
  }
})

watch(
  () => props.id,
  async (id) => {
    error.value = ''
    if (id === undefined) {
      form.value = { ...defaults }
      return
    }
    try {
      const monitor = await api.monitor(id)
      originalName.value = monitor.name
      form.value = {
        name: monitor.name,
        type: monitor.type,
        target: monitor.target,
        interval_s: monitor.interval_s,
        timeout_s: monitor.timeout_s,
        retries: monitor.retries,
        keyword: monitor.keyword,
        ignore_tls: monitor.ignore_tls,
        active: monitor.active,
      }
    } catch (err) {
      error.value = errorText(err)
    }
  },
  { immediate: true },
)

async function submit() {
  busy.value = true
  error.value = ''
  const input = { ...form.value, name: form.value.name || suggestedName.value }
  try {
    const monitor = props.id === undefined ? await api.createMonitor(input) : await api.updateMonitor(props.id, input)
    await refresh()
    await router.push(`/monitors/${monitor.id}`)
  } catch (err) {
    error.value = errorText(err)
  } finally {
    busy.value = false
  }
}

async function remove() {
  if (props.id === undefined) return
  const yes = await ask({
    title: `Delete "${originalName.value}"?`,
    text: 'This deletes the monitor and all its check history. You cannot undo this.',
    action: 'Delete monitor',
  })
  if (!yes) return
  try {
    await api.deleteMonitor(props.id)
    await refresh()
    await router.push('/')
  } catch (err) {
    error.value = errorText(err)
  }
}
</script>

<template>
  <RouterLink :to="id === undefined ? '/' : `/monitors/${id}`" class="back">
    ← {{ id === undefined ? 'Monitors' : originalName || 'Monitor' }}
  </RouterLink>
  <h1>{{ id === undefined ? 'Add a monitor' : 'Edit monitor' }}</h1>

  <form class="monitor-form" @submit.prevent="submit">
    <fieldset>
      <legend>What do you want to watch?</legend>
      <div class="choices">
        <label v-for="entry in kinds" :key="entry.type" class="choice" :class="{ selected: form.type === entry.type }">
          <input v-model="form.type" type="radio" name="type" :value="entry.type" />
          <strong>{{ entry.title }}</strong>
          <span>{{ entry.text }}</span>
        </label>
      </div>
    </fieldset>

    <div class="field">
      <label for="target">{{ kind.label }}</label>
      <input
        id="target"
        v-model.trim="form.target"
        required
        :placeholder="kind.placeholder"
        autocomplete="off"
        spellcheck="false"
      />
      <span v-if="targetWarning" class="hint warn">
        {{ targetWarning.text }}
        <button v-if="targetWarning.fix" type="button" class="link-button" @click="targetWarning.fix">
          {{ targetWarning.action }}
        </button>
      </span>
      <span v-else class="hint">
        {{ kind.help }} We Up checks from the machine it runs on, so a local name must resolve there too. If it does
        not, use the IP address.
      </span>
    </div>

    <div class="field">
      <label for="name">Name</label>
      <input id="name" v-model.trim="form.name" maxlength="100" :placeholder="suggestedName || 'NAS'" />
      <span class="hint">Shown in the list and in webhooks. Leave empty to use the host name.</span>
    </div>

    <details v-if="form.type === 'http'" class="more" :open="!!form.keyword || form.ignore_tls">
      <summary>Website options</summary>
      <div class="field">
        <label for="keyword">The page must contain</label>
        <input id="keyword" v-model="form.keyword" placeholder="Leave empty to skip" />
        <span class="hint">
          Use this when the page can answer "200 OK" but still be broken, for example a login page instead of the
          app. Case-sensitive.
        </span>
      </div>
      <label class="check">
        <input v-model="form.ignore_tls" type="checkbox" />
        <span>
          Accept any certificate
          <span class="hint">Turn this on for a self-signed certificate.</span>
        </span>
      </label>
    </details>

    <details class="more">
      <summary>
        Timing <span class="muted">· {{ timingSummary }}</span>
      </summary>
      <div class="grid">
        <div class="field">
          <label for="interval">Check every</label>
          <select id="interval" v-model.number="form.interval_s">
            <option v-for="seconds in intervalChoices" :key="seconds" :value="seconds">{{ duration(seconds) }}</option>
          </select>
        </div>
        <div class="field">
          <label for="failures">Mark down after</label>
          <select id="failures" v-model.number="failuresBeforeDown">
            <option v-for="count in 11" :key="count" :value="count">
              {{ count }} failed {{ count === 1 ? 'check' : 'checks in a row' }}
            </option>
          </select>
        </div>
        <div class="field">
          <label for="timeout">Wait for an answer</label>
          <select id="timeout" v-model.number="form.timeout_s">
            <option
              v-for="seconds in timeoutChoices"
              :key="seconds"
              :value="seconds"
            >
              {{ seconds }} seconds
            </option>
          </select>
        </div>
      </div>
      <p v-if="form.retries === 0" class="hint">
        The monitor goes down and We Up sends a webhook after the first failed check. A single failed check is often a dropped packet.
      </p>
      <p v-else class="hint">
        A single failed check is often a dropped packet. With these settings, an outage must last about
        {{ duration(form.interval_s * form.retries) }} before the monitor goes down and We Up sends a webhook.
      </p>
    </details>

    <p v-if="error" class="error">{{ error }}</p>
    <div class="actions">
      <button class="btn primary" :disabled="busy">{{ id === undefined ? 'Start watching' : 'Save changes' }}</button>
      <RouterLink :to="id === undefined ? '/' : `/monitors/${id}`" class="btn">Cancel</RouterLink>
    </div>
  </form>

  <section v-if="id !== undefined" class="danger-zone">
    <h2>Delete this monitor</h2>
    <p class="muted">This deletes the monitor and all its check history. To stop checks for a time, pause it instead.</p>
    <button class="btn danger" @click="remove">Delete monitor</button>
  </section>
</template>

<style scoped>
.monitor-form,
.danger-zone {
  max-width: 680px;
}

fieldset {
  margin: 0 0 20px;
  padding: 0;
  border: 0;
}

legend {
  margin-bottom: 8px;
  font-weight: 600;
}

.choices {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(190px, 1fr));
  gap: 10px;
}

.choice {
  position: relative;
  display: flex;
  flex-direction: column;
  gap: 4px;
  padding: 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
  cursor: pointer;
}
.choice:hover { border-color: var(--text-muted); }
.choice.selected { border-color: var(--link); box-shadow: inset 0 0 0 1px var(--link); }
.choice:has(input:focus-visible) { outline: 2px solid var(--link); outline-offset: 2px; }
.choice span { font-size: 0.85rem; color: var(--text-muted); }

.choice input {
  position: absolute;
  opacity: 0;
  pointer-events: none;
}

.warn {
  color: var(--pending);
}

.more {
  margin-bottom: 16px;
  padding: 12px 16px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.more summary {
  font-weight: 600;
  cursor: pointer;
}

.more[open] summary {
  margin-bottom: 14px;
}

.more summary .muted {
  font-weight: 400;
}

.more > .hint {
  margin: 0;
}

.grid {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(170px, 1fr));
  gap: 0 12px;
}

.danger-zone {
  margin-top: 48px;
  padding-top: 20px;
  border-top: 1px solid var(--border);
}
</style>
