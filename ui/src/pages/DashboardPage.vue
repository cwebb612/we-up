<script setup lang="ts">
import { computed, ref } from 'vue'
import { RouterLink } from 'vue-router'
import type { Monitor } from '../api'
import HeartbeatBar from '../components/HeartbeatBar.vue'
import { condition, downSince, hintFor, typeNames } from '../diagnose'
import { date, daysLeft, duration, ms, percent } from '../format'
import { live } from '../live'

const filter = ref('')

const shown = computed(() => {
  const words = filter.value.trim().toLowerCase()
  const byName = [...live.monitors].sort((first, second) => first.name.localeCompare(second.name))
  if (!words) return byName
  return byName.filter((monitor) => `${monitor.name} ${monitor.target}`.toLowerCase().includes(words))
})

// A new monitor is "pending" until its first check. It is not a problem yet.
const isProblem = (monitor: Monitor) =>
  monitor.status === 'down' || (monitor.status === 'pending' && monitor.last_check_at !== null)

const problems = computed(() => shown.value.filter(isProblem))
const healthy = computed(() => shown.value.filter((monitor) => !isProblem(monitor) && monitor.status !== 'paused'))
const paused = computed(() => shown.value.filter((monitor) => monitor.status === 'paused'))

const overview = computed(() => {
  const all = live.monitors
  const count = (status: Monitor['status']) => all.filter((monitor) => monitor.status === status).length
  const active = all.filter((monitor) => monitor.status !== 'paused')

  const uptimes = active.map((monitor) => monitor.uptime_24h).filter((value): value is number => value !== null)
  const uptime = uptimes.length > 0 ? uptimes.reduce((sum, value) => sum + value, 0) / uptimes.length : null
  const lowest = active
    .filter((monitor) => monitor.uptime_24h !== null)
    .sort((first, second) => first.uptime_24h! - second.uptime_24h!)[0]

  const down = all
    .filter((monitor) => monitor.status === 'down')
    .map((monitor) => ({ monitor, since: downSince(live.beats[monitor.id] ?? []) }))
    .sort((first, second) => (first.since ?? '').localeCompare(second.since ?? ''))

  const nextCert = active
    .filter((monitor) => monitor.cert_expires_at !== null)
    .sort((first, second) => Date.parse(first.cert_expires_at!) - Date.parse(second.cert_expires_at!))[0]

  return {
    up: count('up'),
    down,
    failing: all.filter((monitor) => monitor.status === 'pending' && monitor.last_check_at !== null).length,
    paused: count('paused'),
    uptime,
    lowest,
    nextCert,
  }
})

const headline = computed(() => {
  const all = live.monitors
  const down = all.filter((monitor) => monitor.status === 'down').length
  const failing = all.filter((monitor) => monitor.status === 'pending' && monitor.last_check_at !== null).length
  if (down > 0) return { status: 'down', text: `${down} of ${all.length} ${all.length === 1 ? 'monitor is' : 'monitors are'} down` }
  if (failing > 0) return { status: 'pending', text: `${failing} ${failing === 1 ? 'monitor is' : 'monitors are'} failing checks` }
  const active = all.length - all.filter((monitor) => monitor.status === 'paused').length
  return { status: 'up', text: active === 1 ? 'Your monitor is up' : `All ${active} monitors are up` }
})

function beats(monitor: Monitor) {
  return live.beats[monitor.id] ?? []
}
</script>

<template>
  <p v-if="!live.loaded" class="muted">Loading…</p>

  <section v-else-if="live.monitors.length === 0" class="welcome">
    <h1>Watch your first service</h1>
    <p class="muted">
      We Up checks your services on a schedule, records each result, and sends a webhook when one goes down. Add a website,
      a port, or a device to start.
    </p>
    <RouterLink to="/monitors/new" class="btn primary">Add a monitor</RouterLink>
  </section>

  <template v-else>
    <div class="page-head">
      <h1 class="headline"><span class="dot big" :class="headline.status" /> {{ headline.text }}</h1>
      <RouterLink to="/monitors/new" class="btn primary">Add monitor</RouterLink>
    </div>

    <div class="overview">
      <div class="tile">
        <span class="label">Monitors</span>
        <strong>{{ overview.up }} up</strong>
        <span class="sub">{{ overview.failing }} failing · {{ overview.paused }} paused</span>
      </div>
      <div class="tile">
        <span class="label">Uptime, last 24 h</span>
        <strong>{{ percent(overview.uptime) }}</strong>
        <span class="sub">
          <template v-if="overview.lowest && overview.lowest.uptime_24h! < 1">
            Lowest: {{ overview.lowest.name }}, {{ percent(overview.lowest.uptime_24h) }}
          </template>
          <template v-else>Average of all monitors</template>
        </span>
      </div>
      <RouterLink
        v-if="overview.down.length > 0"
        :to="`/monitors/${overview.down[0]!.monitor.id}`"
        class="tile down-tile"
      >
        <span class="label">Down</span>
        <strong class="status-down">{{ overview.down.length }} down</strong>
        <span class="sub">
          {{ overview.down.map((entry) => entry.monitor.name).join(', ') }}
        </span>
        <span v-if="overview.down[0]!.since" class="sub">
          Longest: {{ overview.down[0]!.monitor.name }}, {{ duration((Date.now() - Date.parse(overview.down[0]!.since!)) / 1000) }}
        </span>
      </RouterLink>
      <div v-else class="tile">
        <span class="label">Down</span>
        <strong>0 down</strong>
        <span class="sub">Nothing is down</span>
      </div>
      <div class="tile">
        <span class="label">Next certificate expiry</span>
        <template v-if="overview.nextCert">
          <strong :class="{ 'status-down': daysLeft(overview.nextCert.cert_expires_at!) < 14 }">
            {{ daysLeft(overview.nextCert.cert_expires_at!) }} days
          </strong>
          <span class="sub">{{ overview.nextCert.name }}, {{ date(overview.nextCert.cert_expires_at) }}</span>
        </template>
        <template v-else>
          <strong>–</strong>
          <span class="sub">No HTTPS monitors</span>
        </template>
      </div>
    </div>

    <input
      v-if="live.monitors.length > 8"
      v-model="filter"
      class="filter"
      type="search"
      placeholder="Filter by name or address"
      aria-label="Filter monitors"
    />

    <section v-if="problems.length > 0" class="group">
      <h2>Needs attention</h2>
      <ul class="rows">
        <li v-for="monitor in problems" :key="monitor.id">
          <RouterLink :to="`/monitors/${monitor.id}`" class="row problem" :class="monitor.status">
            <span class="dot" :class="monitor.status" />
            <span class="who">
              <span class="name">{{ monitor.name }}</span>
              <span class="target">{{ monitor.target }}</span>
            </span>
            <span class="what">
              <strong>{{ condition(monitor, beats(monitor)).title }}</strong>
              <span v-if="monitor.message" class="message">{{ monitor.message }}</span>
              <span v-if="hintFor(monitor.message, monitor.type)" class="hint">
                {{ hintFor(monitor.message, monitor.type) }}
              </span>
            </span>
          </RouterLink>
        </li>
      </ul>
    </section>

    <section v-if="healthy.length > 0" class="group">
      <h2 v-if="problems.length > 0">Up</h2>
      <div class="columns muted" aria-hidden="true">
        <span />
        <span>Monitor</span>
        <span>Last 100 checks</span>
        <span class="num">24 h uptime</span>
        <span class="num">Response</span>
      </div>
      <ul class="rows">
        <li v-for="monitor in healthy" :key="monitor.id">
          <RouterLink :to="`/monitors/${monitor.id}`" class="row">
            <span class="dot" :class="monitor.status" />
            <span class="who">
              <span class="name">{{ monitor.name }}</span>
              <span class="target">{{ typeNames[monitor.type] }} · {{ monitor.target }}</span>
            </span>
            <HeartbeatBar class="bar" :beats="beats(monitor)" />
            <span class="num">{{ percent(monitor.uptime_24h) }}</span>
            <span class="num muted">{{ ms(monitor.latency_ms) }}</span>
          </RouterLink>
        </li>
      </ul>
    </section>

    <section v-if="paused.length > 0" class="group">
      <h2>Paused</h2>
      <ul class="rows">
        <li v-for="monitor in paused" :key="monitor.id">
          <RouterLink :to="`/monitors/${monitor.id}`" class="row quiet">
            <span class="dot paused" />
            <span class="who">
              <span class="name">{{ monitor.name }}</span>
              <span class="target">{{ typeNames[monitor.type] }} · {{ monitor.target }}</span>
            </span>
          </RouterLink>
        </li>
      </ul>
    </section>

    <p v-if="shown.length === 0" class="muted">No monitor matches "{{ filter }}".</p>
  </template>
</template>

<style scoped>
.welcome {
  max-width: 520px;
  margin: 60px auto;
  text-align: center;
}

.headline {
  display: flex;
  align-items: center;
  gap: 12px;
  margin: 0;
}

.overview {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
  gap: 12px;
  margin-bottom: 28px;
}

.tile {
  display: flex;
  flex-direction: column;
  min-width: 0;
  padding: 14px 16px;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
}

.down-tile {
  border-color: var(--down);
  color: var(--text);
  text-decoration: none;
}
.down-tile:hover { background: var(--bg); }

.tile .label,
.tile .sub {
  font-size: 0.85rem;
  color: var(--text-muted);
}

.tile .sub {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.tile strong {
  font-size: 1.5rem;
  font-variant-numeric: tabular-nums;
}

.filter {
  width: 100%;
  margin-bottom: 20px;
}

.group {
  margin-bottom: 28px;
}

.group h2 {
  font-size: 0.85rem;
  font-weight: 600;
  letter-spacing: 0.04em;
  text-transform: uppercase;
  color: var(--text-muted);
}

.rows {
  margin: 0;
  padding: 0;
  list-style: none;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
  overflow: hidden;
}

.rows li + li {
  border-top: 1px solid var(--border);
}

.columns,
.row {
  display: grid;
  grid-template-columns: 12px minmax(180px, 1.2fr) minmax(120px, 2fr) 90px 80px;
  align-items: center;
  gap: 16px;
  padding: 12px 16px;
}

.columns {
  padding-top: 0;
  padding-bottom: 6px;
  font-size: 0.8rem;
}

.row {
  color: var(--text);
  text-decoration: none;
}
.row:hover { background: var(--bg); }

.row.problem {
  grid-template-columns: 12px minmax(180px, 1fr) 2fr;
  align-items: start;
  border-left: 4px solid var(--pending);
}
.row.problem.down { border-left-color: var(--down); }
.row.problem .dot { margin-top: 6px; }

.row.quiet {
  grid-template-columns: 12px 1fr;
  color: var(--text-muted);
}

.who {
  display: flex;
  flex-direction: column;
  min-width: 0;
}

.name {
  font-weight: 600;
}

.target,
.name {
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.target {
  font-size: 0.85rem;
  color: var(--text-muted);
}

.what {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}

.message {
  font-family: var(--mono);
  font-size: 0.85rem;
  overflow-wrap: anywhere;
}

.hint {
  font-size: 0.85rem;
  color: var(--text-muted);
}

.num {
  text-align: right;
  font-variant-numeric: tabular-nums;
}

@media (max-width: 760px) {
  .columns { display: none; }
  .row { grid-template-columns: 12px 1fr 80px; }
  .row .bar,
  .row .num.muted { display: none; }
  .row.problem { grid-template-columns: 12px 1fr; }
  .row.problem .what { grid-column: 2; }
}
</style>
