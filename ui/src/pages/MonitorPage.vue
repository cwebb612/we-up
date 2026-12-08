<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { api, ApiError, errorText, type LatencyPoint, type Monitor, type Outage, type Stats, type Window } from '../api'
import HeartbeatBar from '../components/HeartbeatBar.vue'
import LatencyChart from '../components/LatencyChart.vue'
import { ago, date, dateTime, daysLeft, duration, ms, percent } from '../format'
import { findMonitor, live, refresh } from '../live'

const props = defineProps<{ id: number }>()
const router = useRouter()

const day = 86_400_000
const windows: { name: Window; ms: number }[] = [
  { name: '24h', ms: day },
  { name: '7d', ms: 7 * day },
  { name: '30d', ms: 30 * day },
  { name: '90d', ms: 90 * day },
]

const fetched = ref<Monitor>()
const stats = ref<Stats>()
const outages = ref<Outage[]>([])
const points = ref<LatencyPoint[]>([])
const chartWindow = ref(windows[0]!)
const chartTo = ref(Date.now())
const error = ref('')
const notFound = ref(false)

const monitor = computed(() => findMonitor(props.id) ?? fetched.value)

const certDays = computed(() => (monitor.value?.cert_expires_at ? daysLeft(monitor.value.cert_expires_at) : null))

async function load() {
  try {
    const [loadedMonitor, loadedStats, loadedOutages, loadedPoints] = await Promise.all([
      api.monitor(props.id),
      api.stats(props.id),
      api.outages(props.id, 10),
      api.latency(props.id, chartWindow.value.name),
    ])
    fetched.value = loadedMonitor
    stats.value = loadedStats
    outages.value = loadedOutages
    points.value = loadedPoints
    chartTo.value = Date.now()
    error.value = ''
  } catch (err) {
    notFound.value = err instanceof ApiError && err.status === 404
    error.value = errorText(err)
  }
}

watch(
  () => [props.id, chartWindow.value],
  () => {
    notFound.value = false
    void load()
  },
  { immediate: true },
)
const timer = setInterval(load, 60_000)
onBeforeUnmount(() => clearInterval(timer))

async function setActive(active: boolean) {
  try {
    fetched.value = await api.updateMonitor(props.id, { active })
    await refresh()
  } catch (err) {
    error.value = errorText(err)
  }
}

async function remove() {
  if (!monitor.value || !confirm(`Delete "${monitor.value.name}" and all its history?`)) return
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
  <section v-if="notFound" class="card">
    <h1>Monitor not found</h1>
    <p><RouterLink to="/">Go to the dashboard</RouterLink></p>
  </section>

  <div v-else-if="monitor" class="stack">
    <section class="card">
      <div class="title">
        <div>
          <h1><span class="dot" :class="monitor.status" /> {{ monitor.name }}</h1>
          <p class="muted">
            {{ monitor.type.toUpperCase() }} · <code>{{ monitor.target }}</code> · every {{ duration(monitor.interval_s) }}
          </p>
        </div>
        <div class="actions">
          <RouterLink :to="`/monitors/${monitor.id}/edit`" class="btn">Edit</RouterLink>
          <button v-if="monitor.active" class="btn" @click="setActive(false)">Pause</button>
          <button v-else class="btn" @click="setActive(true)">Resume</button>
          <button class="btn danger" @click="remove">Delete</button>
        </div>
      </div>

      <p class="now">
        <strong :class="`status-${monitor.status}`">{{ monitor.status }}</strong>
        <span class="muted"> · checked {{ ago(monitor.last_check_at) }} · {{ ms(monitor.latency_ms) }}</span>
        <span v-if="monitor.message" class="muted"> · {{ monitor.message }}</span>
      </p>
      <HeartbeatBar :beats="live.beats[monitor.id] ?? []" />
      <p v-if="error" class="error">{{ error }}</p>
    </section>

    <section class="card">
      <h2>Uptime</h2>
      <div class="tiles">
        <div v-for="period in windows" :key="period.name" class="tile">
          <span class="muted">{{ period.name }}</span>
          <strong>{{ percent(stats?.uptime[period.name] ?? null) }}</strong>
          <span class="muted">{{ ms(stats?.latency_ms[period.name] ?? null) }} avg</span>
        </div>
        <div v-if="monitor.cert_expires_at && certDays !== null" class="tile">
          <span class="muted">Certificate</span>
          <strong :class="{ error: certDays < 14 }">{{ certDays }} days</strong>
          <span class="muted">until {{ date(monitor.cert_expires_at) }}</span>
        </div>
      </div>
    </section>

    <section class="card">
      <div class="title">
        <h2>Latency</h2>
        <div class="actions">
          <button
            v-for="period in windows"
            :key="period.name"
            class="btn"
            :class="{ primary: chartWindow.name === period.name }"
            @click="chartWindow = period"
          >
            {{ period.name }}
          </button>
        </div>
      </div>
      <LatencyChart :points="points" :from="chartTo - chartWindow.ms" :to="chartTo" />
    </section>

    <section class="card">
      <h2>Recent outages</h2>
      <p v-if="outages.length === 0" class="muted">No outages.</p>
      <table v-else>
        <thead>
          <tr><th>Started</th><th>Lasted</th><th>Error</th></tr>
        </thead>
        <tbody>
          <tr v-for="outage in outages" :key="outage.start">
            <td>{{ dateTime(outage.start) }}</td>
            <td>
              {{ duration(outage.duration_s) }}
              <span v-if="outage.end === null" class="error">(ongoing)</span>
            </td>
            <td class="muted">{{ outage.message }}</td>
          </tr>
        </tbody>
      </table>
    </section>
  </div>

  <p v-else-if="error" class="card error">{{ error }}</p>
  <p v-else class="card muted">Loading…</p>
</template>

<style scoped>
.title {
  display: flex;
  flex-wrap: wrap;
  align-items: flex-start;
  justify-content: space-between;
  gap: 12px;
}

h1 {
  display: flex;
  align-items: center;
  gap: 10px;
  margin-bottom: 4px;
}

.now {
  margin: 16px 0 8px;
}

.tiles {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(130px, 1fr));
  gap: 12px;
}

.tile {
  display: flex;
  flex-direction: column;
  padding: 12px;
  border: 1px solid var(--border);
  border-radius: 8px;
}

.tile strong {
  font-size: 1.4rem;
}
</style>
