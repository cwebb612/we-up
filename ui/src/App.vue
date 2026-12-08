<script setup lang="ts">
import { computed, watch } from 'vue'
import { RouterLink, RouterView, useRoute, useRouter } from 'vue-router'
import { logout, session } from './auth'
import ConfirmDialog from './components/ConfirmDialog.vue'
import { live, startPolling, stopPolling } from './live'

const route = useRoute()
const router = useRouter()

const loggedInLayout = computed(() => !route.meta.public && session.username !== '')

watch(loggedInLayout, (loggedIn) => (loggedIn ? startPolling() : stopPolling()), { immediate: true })

const downCount = computed(() => live.monitors.filter((monitor) => monitor.status === 'down').length)

watch(downCount, (count) => (document.title = count > 0 ? `(${count} down) We Up` : 'We Up'))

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
      <div class="inner">
        <RouterLink to="/" class="brand">
          <img src="/favicon.svg" alt="" width="22" height="22" />
          <span>We Up</span>
        </RouterLink>
        <nav class="links">
          <RouterLink to="/" :class="{ current: route.path === '/' || route.path.startsWith('/monitors') }">
            Monitors
            <span v-if="downCount > 0" class="badge">{{ downCount }} down</span>
          </RouterLink>
          <RouterLink to="/webhooks" :class="{ current: route.path.startsWith('/webhooks') }">Webhooks</RouterLink>
          <RouterLink to="/api-keys" :class="{ current: route.name === 'api-keys' }">API keys</RouterLink>
        </nav>
        <div class="account">
          <span class="muted">{{ session.username }}</span>
          <button class="link-button" @click="onLogout">Log out</button>
        </div>
      </div>
    </header>
    <p v-if="live.error" class="offline">Cannot reach the server: {{ live.error }} The data below can be old.</p>
    <main>
      <RouterView />
    </main>
    <ConfirmDialog />
  </template>
</template>

<style scoped>
.topbar {
  border-bottom: 1px solid var(--border);
  background: var(--bg-raised);
}

.inner {
  display: flex;
  align-items: center;
  gap: 28px;
  max-width: var(--page-width);
  height: 56px;
  margin: 0 auto;
  padding: 0 20px;
}

.brand {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  font-weight: 700;
  color: var(--text);
  text-decoration: none;
}

.links {
  display: flex;
  flex: 1;
  gap: 4px;
}

.links a {
  display: inline-flex;
  align-items: center;
  gap: 8px;
  padding: 6px 12px;
  border-radius: 8px;
  color: var(--text-muted);
  text-decoration: none;
}
.links a:hover { color: var(--text); }
.links a.current { background: var(--bg); color: var(--text); font-weight: 600; }

.badge {
  padding: 0 7px;
  border-radius: 999px;
  background: var(--down);
  color: #fff;
  font-size: 0.8rem;
  font-weight: 600;
}

.account {
  display: flex;
  align-items: center;
  gap: 12px;
}

.offline {
  margin: 0;
  padding: 8px 20px;
  background: var(--down);
  color: #fff;
  text-align: center;
}

main {
  max-width: var(--page-width);
  margin: 0 auto;
  padding: 28px 20px 60px;
}

@media (max-width: 700px) {
  .inner { gap: 12px; }
  .account .muted { display: none; }
  .brand span { display: none; }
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
