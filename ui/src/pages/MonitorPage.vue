<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { api, ApiError, errorText, type LatencyPoint, type Monitor, type Outage, type Stats, type Window } from '../api'
import HeartbeatBar from '../components/HeartbeatBar.vue'
import LatencyChart from '../components/LatencyChart.vue'
import { condition, failedChecks as countFailed, hintFor, typeNames } from '../diagnose'
import { ago, date, dateTime, daysLeft, duration, ms, percent } from '../format'
import { findMonitor, live, refresh } from '../live'

const props = defineProps<{ id: number }>()

const day = 86_400_000
const windows: { name: Window; label: string; ms: number }[] = [
  { name: '24h', label: '24 hours', ms: day },
  { name: '7d', label: '7 days', ms: 7 * day },
  { name: '30d', label: '30 days', ms: 30 * day },
  { name: '90d', label: '90 days', ms: 90 * day },
]

const fetched = ref<Monitor>()
const stats = ref<Stats>()
const outages = ref<Outage[]>([])
const points = ref<LatencyPoint[]>([])
const chartWindow = ref(windows[0]!)
const chartTo = ref(Date.now())
const error = ref('')
const notFound = ref(false)
const now = ref(Date.now())

const monitor = computed(() => findMonitor(props.id) ?? fetched.value)
const beats = computed(() => live.beats[props.id] ?? [])
const state = computed(() => (monitor.value ? condition(monitor.value, beats.value, now.value) : null))
const failedChecks = computed(() => (monitor.value ? countFailed(monitor.value, beats.value) : 0))
const hint = computed(() =>
  monitor.value && monitor.value.status !== 'up' ? hintFor(monitor.value.message, monitor.value.type) : null,
)
const certDays = computed(() => (monitor.value?.cert_expires_at ? daysLeft(monitor.value.cert_expires_at, now.value) : null))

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

// A new monitor checks at once. Ask for the result sooner than the normal
// 10 s poll, so the user sees it right after "Start watching".
let tick = 0
const timer = setInterval(() => {
  now.value = Date.now()
  tick++
  if (tick % 2 === 0 && monitor.value?.active && monitor.value.last_check_at === null) void refresh()
  if (tick % 60 === 0) void load()
}, 1000)
onBeforeUnmount(() => clearInterval(timer))

async function setActive(active: boolean) {
  try {
    fetched.value = await api.updateMonitor(props.id, { active })
    await refresh()
  } catch (err) {
    error.value = errorText(err)
  }
}
</script>

<template>
  <RouterLink to="/" class="back">← Monitors</RouterLink>

  <section v-if="notFound">
    <h1>Monitor not found</h1>
    <p class="muted">It was deleted, or the link is wrong.</p>
  </section>

  <template v-else-if="monitor && state">
    <div class="page-head">
      <h1>{{ monitor.name }}</h1>
      <div class="actions">
        <button v-if="monitor.active" class="btn" @click="setActive(false)">Pause</button>
        <button v-else class="btn primary" @click="setActive(true)">Resume</button>
        <RouterLink :to="`/monitors/${monitor.id}/edit`" class="btn">Edit</RouterLink>
      </div>
    </div>

    <dl class="facts">
      <div class="fact">
        <dt>Type</dt>
        <dd>{{ typeNames[monitor.type] }}</dd>
      </div>
      <div class="fact">
        <dt>Checked every</dt>
        <dd>{{ duration(monitor.interval_s) }}</dd>
      </div>
      <div class="fact target">
        <dt>{{ monitor.type === 'http' ? 'URL' : monitor.type === 'tcp' ? 'Host and port' : 'Host' }}</dt>
        <dd>
          <a v-if="monitor.type === 'http'" :href="monitor.target" target="_blank" rel="noopener">{{ monitor.target }} ↗</a>
          <code v-else>{{ monitor.target }}</code>
        </dd>
      </div>
    </dl>

    <section class="status" :class="state.status">
      <div class="status-row">
        <div class="headline">
          <span class="dot big" :class="state.status" />
          <strong>{{ monitor.status === 'pending' && monitor.last_check_at ? 'Failing' : state.title }}</strong>
        </div>
        <dl v-if="monitor.active && monitor.last_check_at" class="figures">
          <div v-if="monitor.status === 'pending'">
            <dt>Failed</dt>
            <dd>{{ failedChecks }} / {{ monitor.retries + 1 }}</dd>
          </div>
          <div>
            <dt>Response</dt>
            <dd>{{ ms(monitor.latency_ms) }}</dd>
          </div>
          <div>
            <dt>Last check</dt>
            <dd>{{ ago(monitor.last_check_at, now) }}</dd>
          </div>
          <div>
            <dt>Uptime 24h</dt>
            <dd>{{ percent(monitor.uptime_24h) }}</dd>
          </div>
        </dl>
      </div>
      <div v-if="monitor.status !== 'up' && monitor.message && monitor.active" class="diagnosis">
        <code>{{ monitor.message }}</code>
        <p v-if="hint" class="muted">{{ hint }}</p>
      </div>
      <div class="recent">
        <HeartbeatBar :beats="beats" />
        <div class="recent-axis muted">
          <span>{{ beats.length }} checks</span>
          <span>now</span>
        </div>
      </div>
    </section>

    <p v-if="error" class="error">{{ error }}</p>

    <section class="block">
      <div class="tiles">
        <div v-for="period in windows" :key="period.name" class="tile">
          <span class="label">Uptime {{ period.name }}</span>
          <strong>{{ percent(stats?.uptime[period.name] ?? null) }}</strong>
          <span class="label">{{ ms(stats?.latency_ms[period.name] ?? null) }} avg</span>
        </div>
        <div
          v-if="monitor.cert_expires_at && certDays !== null"
          class="tile"
          :class="{ warn: certDays < 14 }"
          title="A cert.expiring webhook is sent at 14, 7, and 1 days left."
        >
          <span class="label">Certificate</span>
          <strong>{{ certDays < 0 ? 'Expired' : `${certDays} days` }}</strong>
          <span class="label">{{ date(monitor.cert_expires_at) }}</span>
        </div>
      </div>
    </section>

    <section class="block">
      <div class="page-head">
        <h2>Response time</h2>
        <div class="segmented" role="group" aria-label="Period">
          <button
            v-for="period in windows"
            :key="period.name"
            :aria-pressed="chartWindow.name === period.name"
            @click="chartWindow = period"
          >
            {{ period.name }}
          </button>
        </div>
      </div>
      <LatencyChart :points="points" :from="chartTo - chartWindow.ms" :to="chartTo" />
    </section>

    <section class="block">
      <h2>Outages</h2>
      <p v-if="outages.length === 0" class="muted">No outages.</p>
      <table v-else>
        <thead>
          <tr><th>Started</th><th>Lasted</th><th>Reason</th></tr>
        </thead>
        <tbody>
          <tr v-for="outage in outages" :key="outage.start">
            <td>{{ dateTime(outage.start) }}</td>
            <td>
              <span v-if="outage.end === null" class="error">Ongoing, {{ duration(outage.duration_s) }}</span>
              <template v-else>{{ duration(outage.duration_s) }}</template>
            </td>
            <td><code>{{ outage.message }}</code></td>
          </tr>
        </tbody>
      </table>
    </section>
  </template>

  <p v-else-if="error" class="error">{{ error }}</p>
  <p v-else class="muted">Loading…</p>
</template>

<style scoped>
.facts {
  display: grid;
  grid-template-columns: minmax(120px, auto) minmax(120px, auto) minmax(0, 1fr);
  gap: 12px;
  margin: 0;
}

.fact {
  min-width: 0;
  padding: 10px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.fact dt {
  font-size: 0.8rem;
  color: var(--text-muted);
}

.fact dd {
  margin: 0;
  overflow: hidden;
  font-weight: 600;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.fact.target dd {
  font-family: var(--mono);
  font-weight: 400;
}

@media (max-width: 640px) {
  .facts { grid-template-columns: 1fr 1fr; }
  .fact.target { grid-column: 1 / -1; }
}

.status {
  margin: 20px 0 24px;
  padding: 18px 20px;
  border: 1px solid var(--border);
  border-left: 4px solid var(--paused);
  border-radius: var(--radius);
  background: var(--bg-raised);
}
.status.up { border-left-color: var(--up); }
.status.down { border-left-color: var(--down); }
.status.pending { border-left-color: var(--pending); }

.status-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 16px 32px;
}

.headline {
  display: flex;
  align-items: center;
  gap: 12px;
  font-size: 1.4rem;
}

.figures {
  display: flex;
  flex-wrap: wrap;
  gap: 8px 32px;
  margin: 0;
}

.figures dt,
.tile .label {
  font-size: 0.8rem;
  color: var(--text-muted);
}

.figures dd {
  margin: 0;
  font-size: 1.1rem;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
}

.diagnosis {
  margin-top: 14px;
  padding: 12px;
  border-radius: 8px;
  background: var(--bg);
}

.diagnosis p {
  margin: 6px 0 0;
  font-size: 0.9rem;
}

.recent {
  margin-top: 18px;
}

.recent-axis {
  display: flex;
  justify-content: space-between;
  font-size: 0.8rem;
}

.block {
  margin-bottom: 32px;
}

.tiles {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
  gap: 12px;
}

.tile {
  display: flex;
  flex-direction: column;
  padding: 12px 14px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}
.tile.warn { border-color: var(--down); }
.tile.warn strong { color: var(--down); }

.tile strong {
  font-size: 1.4rem;
  font-variant-numeric: tabular-nums;
}
</style>
