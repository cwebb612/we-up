<script setup lang="ts">
import { nextTick, ref, watch } from 'vue'
import { question, reply } from '../confirm'

const dialog = ref<HTMLDialogElement>()
const cancel = ref<HTMLButtonElement>()

watch(
  () => question.open,
  async (open) => {
    if (open) {
      dialog.value?.showModal()
      await nextTick()
      cancel.value?.focus()
    } else {
      dialog.value?.close()
    }
  },
)
</script>

<template>
  <dialog ref="dialog" class="confirm" @cancel.prevent="reply(false)" @click.self="reply(false)">
    <div class="body">
      <h2>{{ question.title }}</h2>
      <p class="muted">{{ question.text }}</p>
      <div class="actions">
        <button ref="cancel" class="btn" @click="reply(false)">Cancel</button>
        <button class="btn danger" @click="reply(true)">{{ question.action }}</button>
      </div>
    </div>
  </dialog>
</template>

<style scoped>
.confirm {
  width: min(420px, calc(100% - 32px));
  padding: 0;
  border: 1px solid var(--border);
  border-radius: var(--radius);
  background: var(--bg-raised);
  color: var(--text);
  box-shadow: 0 12px 40px rgb(0 0 0 / 0.25);
}

.confirm::backdrop {
  background: rgb(0 0 0 / 0.45);
}

.body {
  padding: 20px;
}

h2 {
  margin: 0 0 8px;
}

p {
  margin: 0 0 20px;
}

.actions {
  justify-content: flex-end;
}
</style>
