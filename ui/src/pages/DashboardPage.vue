<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { getHealth } from '../api'

// Placeholder until milestone 4. It proves the UI is served by the Go
// binary and can reach the server.
const healthy = ref<boolean | null>(null)
const controller = new AbortController()

onMounted(async () => {
  healthy.value = await getHealth(controller.signal)
})
onBeforeUnmount(() => controller.abort())
</script>

<template>
  <section class="card">
    <h1>Dashboard</h1>
    <p class="status">
      <span class="dot" :class="healthy === null ? 'pending' : healthy ? 'up' : 'down'" />
      <span v-if="healthy === null">Checking server…</span>
      <span v-else-if="healthy">Server is up</span>
      <span v-else>Server is not reachable</span>
    </p>
    <p class="muted">Monitors appear here in a later milestone.</p>
  </section>
</template>

<style scoped>
.status {
  display: flex;
  align-items: center;
  gap: 8px;
}
</style>
