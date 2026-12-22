<template>
  <div v-if="visible" class="key-gate" role="dialog" aria-modal="true" aria-labelledby="key-gate-title">
    <form class="key-gate-card" @submit.prevent="submit">
      <h2 id="key-gate-title">Access key required</h2>
      <p class="key-gate-hint">
        Enter the key shown in the server's terminal output, or in Settings on a device that is already connected.
      </p>
      <input
        ref="input"
        v-model="key"
        class="key-gate-input"
        type="text"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        placeholder="word-word-word"
        :disabled="busy"
      />
      <div v-if="message" class="key-gate-error">{{ message }}</div>
      <button class="action-btn primary key-gate-btn" type="submit" :disabled="busy || !key.trim()">
        {{ busy ? 'Checking…' : 'Connect' }}
      </button>
    </form>
  </div>
</template>

<script setup>
import { ref, nextTick, onMounted, onUnmounted } from 'vue'
import { onAccessKeyRequired, verifyAccessKey, submitAccessKey } from '../api'

const visible = ref(false)
const key = ref('')
const busy = ref(false)
const message = ref('')
const input = ref(null)

let stopListening = null

onMounted(() => {
  stopListening = onAccessKeyRequired(async (show) => {
    visible.value = show
    if (show) {
      key.value = ''
      message.value = ''
      await nextTick()
      input.value?.focus()
    }
  })
})

onUnmounted(() => {
  if (stopListening) stopListening()
})

const messages = {
  wrong: 'That key is not valid.',
  blocked: 'Too many failed attempts. Try again in about 10 minutes.',
  unreachable: 'Cannot reach the server.',
}

async function submit() {
  if (busy.value || !key.value.trim()) return
  busy.value = true
  message.value = ''
  try {
    const result = await verifyAccessKey(key.value)
    if (result === 'ok') {
      submitAccessKey(key.value)
    } else {
      message.value = messages[result]
      key.value = ''
      await nextTick()
      input.value?.focus()
    }
  } finally {
    busy.value = false
  }
}
</script>

<style scoped>
.key-gate {
  position: fixed;
  inset: 0;
  z-index: 10000;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 16px;
  background: var(--bg);
}
.key-gate-card {
  width: 100%;
  max-width: 400px;
  display: flex;
  flex-direction: column;
  gap: 12px;
  padding: 24px;
  background: var(--surface);
  border: 1px solid var(--border, rgba(128, 128, 128, 0.25));
  border-top: 3px solid var(--accent);
  border-radius: 8px;
}
.key-gate-card h2 {
  margin: 0;
  font-size: 1.15rem;
}
.key-gate-hint {
  margin: 0;
  font-size: 0.85rem;
  color: var(--text-secondary);
}
.key-gate-input {
  height: 40px;
  padding: 0 12px;
  font-size: 1rem;
  font-family: inherit;
  color: inherit;
  background: var(--surface-alt);
  border: 1px solid var(--border, rgba(128, 128, 128, 0.35));
  border-radius: 6px;
}
.key-gate-error {
  font-size: 0.85rem;
  color: #ef4444;
}
.key-gate-btn {
  height: 40px;
}
</style>
