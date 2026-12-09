<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from '../api/client'
import { useAuthStore } from '../stores/auth'
import { bytesToMb, formatGB, formatHours, mbToBytes } from '../utils/format'

type Tunnel = { id: string; subdomain: string; localAddress: string; status: 'open' | 'closed'; activeThresholdBytes: number }
type Day = { day: string; requestsTotal: number; requestBytes: number; responseBytes: number; activeSeconds: number }
type Stats = { tunnelId: string; activeThresholdBytes: number; days: Day[] }

const route = useRoute()
const auth = useAuthStore()
const id = String(route.params.id)
const tunnel = ref<Tunnel | null>(null)
const days = ref<Day[]>([])
const thresholdMb = ref(1)
const loading = ref(true)
const error = ref('')
const saveError = ref('')
const saved = ref(false)

const dayBytes = (day: Day) => day.requestBytes + day.responseBytes
const rows = computed(() => [...days.value].reverse())
const maxBytes = computed(() => Math.max(0, ...days.value.map(dayBytes)))
const totalActive = computed(() => days.value.reduce((sum, day) => sum + day.activeSeconds, 0))
const totalBytes = computed(() => days.value.reduce((sum, day) => sum + dayBytes(day), 0))
const barWidth = (day: Day) => (maxBytes.value ? (dayBytes(day) / maxBytes.value) * 100 : 0)

function headers() { return { Authorization: `Bearer ${auth.accessToken}` } }

async function load() {
  loading.value = true; error.value = ''
  try {
    const [list, stats] = await Promise.all([
      api<Tunnel[]>('/api/v1/tunnels', { headers: headers() }),
      api<Stats>(`/api/v1/tunnels/${id}/stats`, { headers: headers() }),
    ])
    tunnel.value = list.find((item) => item.id === id) ?? null
    days.value = stats.days
    thresholdMb.value = bytesToMb(stats.activeThresholdBytes)
  } catch (e: any) { error.value = e.message ?? 'Unable to load tunnel stats' }
  finally { loading.value = false }
}

async function save() {
  saveError.value = ''; saved.value = false
  const bytes = mbToBytes(Number(thresholdMb.value))
  if (!Number.isFinite(bytes) || bytes < 1) { saveError.value = 'Threshold must be greater than 0'; return }
  try {
    const updated = await api<Tunnel>(`/api/v1/tunnels/${id}`, { method: 'PATCH', headers: headers(), body: JSON.stringify({ activeThresholdBytes: bytes }) })
    thresholdMb.value = bytesToMb(updated.activeThresholdBytes)
    saved.value = true
  } catch (e: any) { saveError.value = e.message ?? 'Unable to save threshold' }
}

onMounted(load)
</script>

<template>
  <section class="tunnel-stats-page" aria-labelledby="tunnel-stats-heading">
    <header>
      <p class="eyebrow">Tunnel activity / last 30 days (UTC)</p>
      <h1 id="tunnel-stats-heading"><code>{{ tunnel?.subdomain ?? id }}</code></h1>
      <p v-if="tunnel"><span class="badge" :class="tunnel.status">{{ tunnel.status }}</span> <code>{{ tunnel.localAddress }}</code></p>
      <RouterLink to="/app/tunnels">All tunnels</RouterLink>
    </header>
    <p v-if="loading" aria-live="polite">Loading stats…</p>
    <p v-else-if="error" role="alert">{{ error }}</p>
    <template v-else>
      <p>Active <strong data-test="total-active">{{ formatHours(totalActive) }}</strong> h · Traffic <strong data-test="total-traffic">{{ formatGB(totalBytes) }}</strong> GB</p>
      <div class="panel">
        <form @submit.prevent="save">
          <label>Active when traffic in a minute exceeds (MB)
            <input v-model.number="thresholdMb" type="number" min="0" max="32768" step="any" required />
          </label>
          <button>Save</button>
        </form>
        <p v-if="saveError" class="alert" role="alert">{{ saveError }}</p>
        <p v-else-if="saved" role="status">Saved. Applies from the next minute.</p>
      </div>
      <div class="table-wrap">
        <table>
          <thead><tr><th>Date</th><th>Active (h:mm)</th><th>Traffic (GB)</th><th>Requests</th></tr></thead>
          <tbody>
            <tr v-for="day in rows" :key="day.day">
              <td><code>{{ day.day }}</code></td>
              <td>{{ formatHours(day.activeSeconds) }}</td>
              <td>{{ formatGB(dayBytes(day)) }} <span class="bar" :style="{ width: barWidth(day) + '%' }"></span></td>
              <td>{{ day.requestsTotal }}</td>
            </tr>
          </tbody>
        </table>
      </div>
    </template>
  </section>
</template>

<style scoped>
.bar { display: block; height: 6px; margin-top: 4px; border-radius: 3px; background: var(--accent); }
</style>
