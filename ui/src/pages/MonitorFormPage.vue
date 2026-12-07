<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { api, errorText, type MonitorInput, type MonitorType } from '../api'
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
const error = ref('')
const busy = ref(false)

const targetHelp: Record<MonitorType, { label: string; placeholder: string }> = {
  http: { label: 'URL', placeholder: 'https://nas.lan' },
  tcp: { label: 'Host and port', placeholder: 'nas.lan:22' },
  ping: { label: 'Host name or IP address', placeholder: 'nas.lan' },
}
const target = computed(() => targetHelp[form.value.type])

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
  try {
    const monitor =
      props.id === undefined ? await api.createMonitor(form.value) : await api.updateMonitor(props.id, form.value)
    await refresh()
    await router.push(`/monitors/${monitor.id}`)
  } catch (err) {
    error.value = errorText(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <form class="card" @submit.prevent="submit">
    <h1>{{ id === undefined ? 'Add monitor' : 'Edit monitor' }}</h1>

    <div class="field">
      <label for="name">Name</label>
      <input id="name" v-model.trim="form.name" required maxlength="100" placeholder="NAS" />
    </div>

    <div class="field">
      <label for="type">Type</label>
      <select id="type" v-model="form.type">
        <option value="http">HTTP(S): the page answers with status 200–399</option>
        <option value="tcp">TCP: the port accepts a connection</option>
        <option value="ping">Ping: the host answers ICMP echo</option>
      </select>
    </div>

    <div class="field">
      <label for="target">{{ target.label }}</label>
      <input id="target" v-model.trim="form.target" required :placeholder="target.placeholder" />
    </div>

    <template v-if="form.type === 'http'">
      <div class="field">
        <label for="keyword">Keyword (optional)</label>
        <input id="keyword" v-model="form.keyword" placeholder="OK" />
        <span class="hint">If set, the page must contain this text. Case-sensitive.</span>
      </div>
      <label class="check">
        <input v-model="form.ignore_tls" type="checkbox" />
        Ignore TLS errors (for self-signed certificates)
      </label>
    </template>

    <div class="grid">
      <div class="field">
        <label for="interval">Check every (seconds)</label>
        <input id="interval" v-model.number="form.interval_s" type="number" min="10" max="86400" required />
      </div>
      <div class="field">
        <label for="timeout">Timeout (seconds)</label>
        <input id="timeout" v-model.number="form.timeout_s" type="number" min="1" required />
        <span class="hint">Less than the interval.</span>
      </div>
      <div class="field">
        <label for="retries">Retries</label>
        <input id="retries" v-model.number="form.retries" type="number" min="0" max="10" required />
        <span class="hint">DOWN after {{ form.retries + 1 }} failed checks in a row.</span>
      </div>
    </div>

    <label class="check">
      <input v-model="form.active" type="checkbox" />
      Active (clear to pause checks)
    </label>

    <p v-if="error" class="error">{{ error }}</p>
    <div class="actions">
      <button class="btn primary" :disabled="busy">{{ id === undefined ? 'Add monitor' : 'Save' }}</button>
      <RouterLink :to="id === undefined ? '/' : `/monitors/${id}`" class="btn">Cancel</RouterLink>
    </div>
  </form>
</template>

<style scoped>
form {
  max-width: 640px;
}

.grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
  gap: 0 12px;
}
</style>
