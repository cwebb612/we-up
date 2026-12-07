<script setup lang="ts">
import { computed, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api, errorText } from '../api'
import { loadSession } from '../auth'

const route = useRoute()
const router = useRouter()
const isSetup = computed(() => route.name === 'setup')

const username = ref('')
const password = ref('')
const error = ref('')
const busy = ref(false)

async function submit() {
  busy.value = true
  error.value = ''
  try {
    if (isSetup.value) {
      await api.setup(username.value, password.value)
    } else {
      await api.login(username.value, password.value)
    }
    await loadSession()
    const next = typeof route.query.next === 'string' && route.query.next.startsWith('/') ? route.query.next : '/'
    await router.push(next)
  } catch (err) {
    error.value = errorText(err)
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <form class="card login" @submit.prevent="submit">
    <h1>
      <img src="/favicon.svg" alt="" width="28" height="28" />
      We Up
    </h1>
    <p v-if="isSetup" class="muted">Welcome. Create the admin account to start.</p>

    <div class="field">
      <label for="username">Username</label>
      <input id="username" v-model="username" autocomplete="username" required maxlength="64" />
    </div>
    <div class="field">
      <label for="password">Password</label>
      <input
        id="password"
        v-model="password"
        type="password"
        :autocomplete="isSetup ? 'new-password' : 'current-password'"
        required
        :minlength="isSetup ? 8 : undefined"
      />
      <span v-if="isSetup" class="hint">At least 8 characters.</span>
    </div>

    <p v-if="error" class="error">{{ error }}</p>
    <button class="btn primary" :disabled="busy">{{ isSetup ? 'Create account' : 'Log in' }}</button>
  </form>
</template>

<style scoped>
.login {
  width: min(380px, 100%);
}

h1 {
  display: flex;
  align-items: center;
  gap: 10px;
}

button {
  width: 100%;
}
</style>
