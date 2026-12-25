<script setup lang="ts">
import type { Session } from '~/utils/types'

const me = useMe()
const notify = useNotify()
const sessions = ref<Session[]>([])
const everyone = ref(false)
const loading = ref(true)
const revoking = ref('')
const isAdmin = computed(() => me.value?.serverRole === 'admin')

async function loadSessions() {
  loading.value = true
  try {
    sessions.value = await api<Session[]>('/auth/sessions', { query: everyone.value ? { all: 'true' } : {} })
  } catch (e) {
    notify.error('Loading the sessions failed', e)
  } finally {
    loading.value = false
  }
}

async function revoke(s: Session) {
  revoking.value = s.id
  try {
    await api(`/auth/sessions/${s.id}`, { method: 'DELETE' })
    notify.ok('Session revoked', `${s.username}, ${sessionClient(s)}`)
  } catch (e) {
    notify.error('Revoking the session failed', e)
  } finally {
    revoking.value = ''
  }
  await loadSessions()
}

// What a session was opened from, from its User-Agent.
function sessionClient(s: Session) {
  const ua = s.userAgent || ''
  if (s.via === 'cli') return ua.startsWith('gitopsify/') ? `command line (${ua.replace('/', ' ')})` : 'command line'
  const browser = /Edg\//.test(ua) ? 'Edge' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : 'browser'
  const os = /Windows/.test(ua) ? 'Windows' : /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : ''
  return os ? `${browser} on ${os}` : browser
}

onMounted(loadSessions)
watch(everyone, loadSessions)

const roles = computed(() => [
  ...Object.entries(me.value?.clusters || {}).map(([n, r]) => ['cluster ' + n, r]),
  ...Object.entries(me.value?.tools || {}).map(([n, r]) => ['tool ' + n, r])
].sort(([a], [b]) => a!.localeCompare(b!)) as [string, string][])
const roleText: Record<string, string> = {
  viewer: 'See clusters, runs and their files',
  operator: 'Also scan, generate and push migrations',
  admin: 'Also delete anyone\'s runs; without cluster limits, the audit log'
}
</script>

<template>
  <UDashboardPanel id="profile">
    <template #header>
      <UDashboardNavbar title="Profile">
        <template #leading>
          <UDashboardSidebarCollapse />
        </template>
      </UDashboardNavbar>
    </template>
    <template #body>
      <div v-if="me" class="grid gap-4 lg:grid-cols-2">
        <UCard>
          <template #header><h2 class="font-semibold">You</h2></template>
          <div class="flex items-center gap-4">
            <UAvatar :alt="me.user.name || me.user.username" size="xl" />
            <div class="min-w-0">
              <p class="font-semibold truncate">{{ me.user.name || me.user.username }}</p>
              <p class="text-sm text-(--ui-text-muted) truncate">{{ me.user.email || me.user.username }}</p>
              <p class="text-xs text-(--ui-text-dimmed)">Signed in with {{ me.user.via === 'oidc' ? 'single sign-on' : me.user.via }}<template v-if="me.expires"> until {{ formatTime(me.expires) }}</template></p>
            </div>
          </div>
          <div v-if="me.user.groups?.length" class="mt-4">
            <p class="text-sm font-medium mb-2">Groups</p>
            <div class="flex flex-wrap gap-1">
              <UBadge v-for="g in me.user.groups" :key="g" variant="outline" color="neutral">{{ g }}</UBadge>
            </div>
          </div>
        </UCard>
        <UCard>
          <template #header><h2 class="font-semibold">Your roles</h2></template>
          <p v-if="!roles.length" class="text-sm text-(--ui-text-muted)">No roles yet. An administrator binds roles to people and groups in spec.rbac.bindings.</p>
          <ul v-else class="divide-y divide-(--ui-border)">
            <li v-for="[cluster, role] in roles" :key="cluster" class="py-2 flex items-center justify-between gap-3">
              <span class="font-medium">{{ cluster }}</span>
              <span class="text-right">
                <UBadge variant="subtle" class="capitalize">{{ role }}</UBadge>
                <span class="block text-xs text-(--ui-text-muted)">{{ roleText[role] }}</span>
              </span>
            </li>
          </ul>
        </UCard>
        <UCard class="lg:col-span-2">
          <template #header>
            <div class="flex flex-wrap items-center justify-between gap-3">
              <h2 class="font-semibold">Sessions</h2>
              <USwitch v-if="isAdmin && me.authMode === 'oidc'" v-model="everyone" label="Everyone's" />
            </div>
          </template>
          <p class="text-sm text-(--ui-text-muted)">Where {{ everyone ? 'people are' : 'you are' }} signed in. A revoked session stops working at once.</p>
          <ul class="divide-y divide-(--ui-border) mt-2" :aria-busy="loading">
            <li v-for="s in sessions" :key="s.id" class="py-2 flex items-center justify-between gap-3">
              <div class="min-w-0">
                <p class="font-medium truncate"><template v-if="everyone">{{ s.username }}: </template>{{ sessionClient(s) }}</p>
                <p class="text-xs text-(--ui-text-muted)">
                  <template v-if="s.ip">{{ s.ip }}, </template>since {{ formatTime(s.createdAt) }}, until {{ formatTime(s.expiresAt) }}
                </p>
              </div>
              <UBadge v-if="s.current" variant="subtle">This session</UBadge>
              <UButton
                v-else color="error" variant="outline" size="sm" label="Revoke" :loading="revoking === s.id"
                :aria-label="`Revoke the session of ${s.username}, ${sessionClient(s)}`" @click="revoke(s)"
              />
            </li>
          </ul>
          <p v-if="!loading && !sessions.length" class="text-sm text-(--ui-text-muted) mt-2">No sessions.</p>
        </UCard>
        <UCard class="lg:col-span-2">
          <template #header><h2 class="font-semibold">Automation</h2></template>
          <p class="text-sm text-(--ui-text-muted)">
            CI jobs call the same API with an API token: an administrator makes one with
            <code>gitopsify server token --name ci --role operator</code> and adds its hash to spec.auth.tokens.
            Send it as <code>Authorization: Bearer &lt;token&gt;</code> to <code>/api/v1</code>.
          </p>
          <p class="text-xs text-(--ui-text-dimmed) mt-2">gitopsify {{ me.version }}</p>
        </UCard>
      </div>
    </template>
  </UDashboardPanel>
</template>
