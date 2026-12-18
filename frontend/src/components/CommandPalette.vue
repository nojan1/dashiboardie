<script setup lang="ts">
import { nextTick, onMounted, onUnmounted, ref } from 'vue'
import { fetchCommands, runCommand, type HostCommand } from '../api'

// Host-wide commands (reboot, ...) in a collapsed <details>; whether it is
// open is remembered per browser. Hidden when no commands are offered.
// Commands marked `confirm` need a second click on an inline prompt.
const props = defineProps<{ hostname: string; rebootRequired: boolean }>()
const emit = defineEmits<{ ran: [id: string] }>()

const STORAGE_KEY = 'dashiboardie.commands.open'

const commands = ref<HostCommand[]>([])
const open = ref(false)
const confirming = ref('')
const state = ref<Record<string, { kind: 'running' | 'done' | 'error'; text: string }>>({})
const timers = new Map<string, number>()
const list = ref<HTMLUListElement>()

onMounted(async () => {
  try {
    open.value = localStorage.getItem(STORAGE_KEY) === '1'
  } catch {
    /* storage unavailable: start collapsed */
  }
  try {
    commands.value = (await fetchCommands()).commands
  } catch {
    commands.value = []
  }
})
onUnmounted(() => timers.forEach((t) => clearTimeout(t)))

function onToggle(e: Event) {
  open.value = (e.target as HTMLDetailsElement).open
  if (!open.value) confirming.value = ''
  try {
    localStorage.setItem(STORAGE_KEY, open.value ? '1' : '0')
  } catch {
    /* ignore */
  }
}

// The clicked button is replaced by the prompt, so move focus to its Cancel.
async function request(c: HostCommand) {
  if (!c.confirm) return run(c)
  confirming.value = c.id
  await nextTick()
  list.value?.querySelector<HTMLButtonElement>('.confirm .cancel')?.focus()
}

async function run(c: HostCommand) {
  confirming.value = ''
  clearTimeout(timers.get(c.id))
  state.value[c.id] = { kind: 'running', text: 'Running…' }
  try {
    await runCommand(c.id)
    state.value[c.id] = { kind: 'done', text: 'Done' }
    timers.set(c.id, window.setTimeout(() => delete state.value[c.id], 6000))
    emit('ran', c.id)
  } catch (e) {
    state.value[c.id] = { kind: 'error', text: `Failed: ${(e as Error).message}` }
  }
}

const suggested = (c: HostCommand) => c.id === 'reboot' && props.rebootRequired
</script>

<template>
  <details v-if="commands.length" class="palette" :open="open" @toggle="onToggle">
    <summary>
      <h2>Commands</h2>
      <span v-if="rebootRequired" class="hint">reboot pending</span>
    </summary>
    <ul ref="list">
      <li v-for="c in commands" :key="c.id" :class="{ suggested: suggested(c) }">
        <div class="what">
          <span class="label">{{ c.label }}</span>
          <span class="desc">{{ c.description }}</span>
        </div>
        <span class="state" :class="state[c.id]?.kind" aria-live="polite">{{ state[c.id]?.text }}</span>
        <span v-if="confirming === c.id" class="confirm" role="group" :aria-label="`Confirm ${c.label}`">
          <span class="question">{{ c.label }} {{ hostname }}?</span>
          <button class="danger" @click="run(c)">Yes, {{ c.label.toLowerCase() }}</button>
          <button class="cancel" @click="confirming = ''">Cancel</button>
        </span>
        <button v-else :disabled="state[c.id]?.kind === 'running'" @click="request(c)">
          {{ c.label }}<span v-if="c.confirm" aria-hidden="true">…</span>
        </button>
      </li>
    </ul>
  </details>
</template>

<style scoped>
.palette {
  margin-bottom: 1.5rem;
  border: 1px solid var(--border);
  border-radius: 8px;
  background: var(--surface);
}
summary {
  display: flex;
  align-items: baseline;
  gap: 0.6rem;
  padding: 0.6rem 0.75rem;
  cursor: pointer;
  list-style: none;
  border-radius: 8px;
}
summary::-webkit-details-marker { display: none; }
summary::before {
  content: '▸';
  color: var(--muted);
  transition: transform 0.15s;
}
.palette[open] summary::before { transform: rotate(90deg); }
summary:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
h2 { margin: 0; font-size: 1rem; }
.hint {
  padding: 0 0.45rem;
  border: 1px solid var(--warn);
  border-radius: 999px;
  font-size: 0.75rem;
}
ul { list-style: none; margin: 0; padding: 0; border-top: 1px solid var(--border); }
li {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 0.25rem 0.9rem;
  padding: 0.5rem 0.75rem;
  border-bottom: 1px solid var(--border);
}
li:last-child { border-bottom: none; }
li.suggested { background: color-mix(in srgb, var(--warn) 8%, transparent); }
.what { display: flex; flex-direction: column; flex: 1 1 16rem; min-width: 0; }
.desc { color: var(--muted); font-size: 0.85rem; }
.state { font-size: 0.85rem; color: var(--muted); }
.state.done { color: var(--text); }
.state.done::before { content: '✓ '; color: var(--ok); }
.state.error { color: var(--bad); }
.confirm { display: flex; flex-wrap: wrap; align-items: center; gap: 0.3rem 0.5rem; }
.question { font-size: 0.85rem; font-weight: 600; }
button {
  padding: 0.2rem 0.7rem;
  font-size: 0.85rem;
  border: 1px solid var(--border);
  border-radius: 6px;
  background: var(--surface);
  cursor: pointer;
}
button:disabled { opacity: 0.45; cursor: default; }
button.danger {
  border-color: var(--bad);
  background: var(--bad);
  color: #fff;
}
</style>
