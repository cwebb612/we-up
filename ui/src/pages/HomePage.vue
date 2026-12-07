<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import { live } from '../live'

const problems = computed(() => live.monitors.filter((monitor) => monitor.status === 'down' || monitor.status === 'pending'))
</script>

<template>
  <section class="card">
    <template v-if="!live.loaded">
      <p class="muted">Loading…</p>
    </template>

    <template v-else-if="live.monitors.length === 0">
      <h1>No monitors yet</h1>
      <p>Add a website, a TCP port, or a host to ping.</p>
      <RouterLink to="/monitors/new" class="btn primary">Add monitor</RouterLink>
    </template>

    <template v-else-if="problems.length === 0">
      <h1><span class="dot up" /> All monitors are up</h1>
      <p class="muted">Select a monitor to see its uptime, latency, and outages.</p>
    </template>

    <template v-else>
      <h1>{{ problems.length }} {{ problems.length === 1 ? 'monitor needs' : 'monitors need' }} attention</h1>
      <ul>
        <li v-for="monitor in problems" :key="monitor.id">
          <span class="dot" :class="monitor.status" />
          <RouterLink :to="`/monitors/${monitor.id}`">{{ monitor.name }}</RouterLink>
          <span class="muted"> · {{ monitor.status }} · {{ monitor.message }}</span>
        </li>
      </ul>
    </template>
  </section>
</template>

<style scoped>
h1 {
  display: flex;
  align-items: center;
  gap: 10px;
}

ul {
  margin: 0;
  padding: 0;
  list-style: none;
}

li {
  display: flex;
  align-items: center;
  gap: 8px;
  padding: 6px 0;
}
</style>
