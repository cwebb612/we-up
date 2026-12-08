<script setup lang="ts">
import { computed, watch } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { logout, session } from './auth'
import MonitorList from './components/MonitorList.vue'
import { live, startPolling, stopPolling } from './live'

const route = useRoute()
const router = useRouter()

const loggedInLayout = computed(() => !route.meta.public && session.username !== '')

watch(loggedInLayout, (loggedIn) => (loggedIn ? startPolling() : stopPolling()), { immediate: true })

watch(
  () => live.monitors.filter((monitor) => monitor.status === 'down').length,
  (downCount) => (document.title = downCount > 0 ? `(${downCount} down) We Up` : 'We Up'),
)

async function onLogout() {
  await logout()
  await router.push({ name: 'login' })
}
</script>

<template>
  <div v-if="session.error" class="center">
    <section class="card narrow">
      <h1>We Up</h1>
      <p class="error">{{ session.error }}</p>
      <p class="muted">Check that the server is running, then reload this page.</p>
    </section>
  </div>

  <div v-else-if="!loggedInLayout" class="center">
    <RouterView />
  </div>

  <template v-else>
    <header class="topbar">
      <RouterLink to="/" class="brand">
        <img src="/favicon.svg" alt="" width="24" height="24" />
        <span>We Up</span>
      </RouterLink>
      <nav class="links">
        <RouterLink to="/settings">Settings</RouterLink>
        <span class="muted">{{ session.username }}</span>
        <button class="btn" @click="onLogout">Log out</button>
      </nav>
    </header>
    <div class="layout">
      <MonitorList class="side" />
      <main>
        <RouterView />
      </main>
    </div>
  </template>
</template>

<style scoped>
.topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  height: 56px;
  padding: 0 20px;
  border-bottom: 1px solid var(--border);
  background: var(--bg-raised);
}

.brand {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  font-size: 1.15rem;
  font-weight: 700;
  color: var(--text);
  text-decoration: none;
}

.links {
  display: flex;
  align-items: center;
  gap: 16px;
}

.layout {
  display: grid;
  grid-template-columns: minmax(280px, 380px) 1fr;
  gap: 20px;
  max-width: 1300px;
  margin: 0 auto;
  padding: 20px;
}

.side {
  align-self: start;
}

main {
  min-width: 0; /* lets wide content scroll instead of widening the grid */
}

@media (max-width: 800px) {
  .layout {
    grid-template-columns: 1fr;
  }
}

.center {
  display: grid;
  place-items: center;
  min-height: 100vh;
  padding: 20px;
}

.narrow {
  width: min(400px, 100%);
}
</style>
