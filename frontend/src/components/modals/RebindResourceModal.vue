<script setup>
import BootstrapSelect from '../common/BootstrapSelect.vue'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as backend from '../../../wailsjs/go/main/App'
import { boundTunnelRoute, draftSignature } from '../../utils/gateway-agent-draft'
import { formatGatewayDiagnostic } from '../../utils/gateway-error'
import { gatewayPolicyName } from '../../utils/gateway-resources'
import { buildDatabaseTunnelOptions } from '../../utils/gateway-tunnel'

const props = defineProps({
  show: { type: Boolean, default: false },
  resource: { type: Object, default: null },
  tunnels: { type: Array, default: () => [] },
  resources: { type: Array, default: () => [] },
  policies: { type: Array, default: () => [] },
  jumpers: { type: Array, default: () => [] },
})

const emit = defineEmits(['close', 'changed'])
const { t } = useI18n()

const tunnelId = ref(0)
const password = ref('')
const test = reactive({ status: 'idle', message: '' })
const token = ref('')
const tokenSignature = ref('')
const error = ref('')
const busy = ref(false)
let testVersion = 0

const ERROR_KEYS = {
  TARGET_HOST_REQUIRED: 'errTargetHostRequired',
  TARGET_HOST_NOT_ALLOWED: 'errTargetHostNotAllowed',
  INVALID_TARGET_HOST: 'errInvalidTargetHost',
  TARGET_NOT_ALLOWED: 'errTargetNotAllowed',
  ANY_TARGET_CONFIRMATION_REQUIRED: 'errAnyTargetConfirmation',
  DYNAMIC_PASSWORD_UNSUPPORTED: 'errDynamicPasswordUnsupported',
  INVALID_TARGET_SCOPE: 'errInvalidTargetScope',
  INVALID_TARGET_MODE: 'errInvalidTargetMode',
  CLI_NOT_INSTALLED: 'cliNotInstalled',
  CLI_CONNECTION_FAILED: 'cliConnectionFailed',
  CLI_INVALID_OUTPUT: 'cliInvalidOutput',
}

function formatError(err) {
  const raw = String(err?.message ?? err ?? '')
  const key = ERROR_KEYS[raw]
  if (key) return t('gateway.' + key)
  if (raw === 'PASSWORD_REQUIRED') return t('app.modals.tunnel.agentPasswordRequired')
  if (raw === 'RESOURCE_CHANGED') return t('app.batchAdd.errResourceChanged')
  if (raw === 'connection verification required') return t('app.modals.tunnel.agentTestUnavailable')
  const diagnostic = formatGatewayDiagnostic(raw, t)
  if (diagnostic) return diagnostic.summary
  return raw
}

const localTunnels = computed(() =>
  buildDatabaseTunnelOptions(props.tunnels, props.resources)
    .filter((tunnel) => (tunnel.provider || 'ssh') === 'ssh' && (tunnel.mode || 'local') === 'local'))

function routeFor(tunnel) {
  const names = []
  for (const id of Array.isArray(tunnel.jumperIds) ? tunnel.jumperIds : []) {
    const jumper = (props.jumpers || []).find((item) => Number(item?.id) === Number(id))
    names.push(jumper?.name || `#${id}`)
  }
  const target = tunnel.remoteHost ? `${tunnel.remoteHost}:${tunnel.remotePort || ''}` : ''
  return [...names, target].filter(Boolean).join(' → ')
}

const tunnelOptions = computed(() => localTunnels.value.map((tunnel) => ({
  value: tunnel.id,
  label: tunnel.name,
  description: routeFor(tunnel),
  searchText: `${tunnel.name || ''} ${tunnel.remoteHost || ''} ${routeFor(tunnel)}`,
})))

const selectedTunnel = computed(() =>
  localTunnels.value.find((tunnel) => Number(tunnel.id) === Number(tunnelId.value)) || null)

const targetHost = computed(() => String(props.resource?.targetHost ?? props.resource?.resolvedHost ?? ''))
const targetPort = computed(() => Number(props.resource?.targetPort ?? props.resource?.resolvedPort ?? 0))

function buildInput() {
  const r = props.resource || {}
  return {
    id: String(r.id || ''),
    name: String(r.name || ''),
    type: String(r.type || ''),
    targetMode: '',
    targetHost: '',
    targetPort: 0,
    sshTargetMode: '',
    sshTargetScope: '',
    sshTargetCidrs: [],
    jumperRefs: [],
    jumperIds: [],
    tunnelId: Number(tunnelId.value) || 0,
    expectedTunnelRoute: boundTunnelRoute(selectedTunnel.value),
    policyId: String(r.policyId || ''),
    enabled: false,
    username: String(r.username || ''),
    authType: String(r.authType || ''),
    keyPath: '',
    keySource: '',
    bypassHostVerification: r.bypassHostVerification === true,
    database: String(r.database || ''),
    cliPath: String(r.cliPath || ''),
    tls: !!r.tls,
    timeoutSeconds: Number(r.timeoutSeconds) || 120,
    maxRows: Number(r.maxRows) || 1000,
    password: String(password.value || ''),
    verificationToken: '',
    anyTargetConfirmed: false,
    testTargetHost: '',
  }
}

const signature = computed(() => draftSignature(buildInput()))
const tokenValid = computed(() => !!token.value && tokenSignature.value === signature.value)

function resetVerification() {
  testVersion += 1
  token.value = ''
  tokenSignature.value = ''
  test.status = 'idle'
  test.message = ''
  error.value = ''
}

watch(
  () => [props.show, props.resource?.id],
  () => {
    tunnelId.value = 0
    password.value = ''
    resetVerification()
  },
  { immediate: true },
)

watch(
  () => JSON.stringify([tunnelId.value, boundTunnelRoute(selectedTunnel.value), props.resource?.type, props.resource?.username, targetHost.value, targetPort.value]),
  () => { password.value = '' },
  { flush: 'sync' },
)

watch(signature, resetVerification, { flush: 'sync' })

function validateSelection() {
  if (!Number.isInteger(Number(tunnelId.value)) || Number(tunnelId.value) <= 0 || !selectedTunnel.value) {
    error.value = t('app.batchAdd.rebindTunnelRequired')
    return false
  }
  return true
}

async function runTest() {
  if (busy.value || test.status === 'testing') return
  error.value = ''
  if (!validateSelection()) {
    test.status = 'error'
    test.message = error.value
    return
  }
  const input = buildInput()
  const sig = draftSignature(input)
  const version = ++testVersion
  token.value = ''
  tokenSignature.value = ''
  test.status = 'testing'
  test.message = t('gateway.checking')
  try {
    const result = await backend.TestGatewayConnectionDraft(input)
    if (version !== testVersion || !props.show) return
    token.value = result?.verificationToken || ''
    tokenSignature.value = sig
    test.status = token.value ? 'success' : 'error'
    test.message = token.value ? t('gateway.tested') : t('gateway.cliConnectionFailed')
    if (!token.value) error.value = test.message
  } catch (err) {
    if (version !== testVersion || !props.show) return
    token.value = ''
    tokenSignature.value = ''
    const message = formatError(err)
    error.value = message
    test.status = 'error'
    test.message = message
  }
}

async function submit() {
  if (busy.value) return
  error.value = ''
  if (!validateSelection()) return
  if (!tokenValid.value) {
    error.value = t('app.batchAdd.rebindTestRequired')
    return
  }
  busy.value = true
  const verificationToken = token.value
  // Draft tokens are single use: drop the local copy before the request so a
  // failed save can never resend an already consumed token.
  token.value = ''
  tokenSignature.value = ''
  try {
    const state = await backend.RebindGatewayResource({
      id: String(props.resource?.id || ''),
      tunnelId: Number(tunnelId.value),
      expectedTargetHost: targetHost.value,
      expectedTargetPort: targetPort.value,
      password: String(password.value || ''),
      verificationToken,
    })
    password.value = ''
    emit('changed', state)
    emit('close')
  } catch (err) {
    token.value = ''
    tokenSignature.value = ''
    test.status = 'error'
    const message = formatError(err)
    error.value = message
    test.message = message
  } finally {
    busy.value = false
  }
}

function requestClose() {
  if (busy.value) return
  emit('close')
}

const policyLabel = computed(() => gatewayPolicyName(props.policies, props.resource?.policyId) || '—')
</script>

<template>
  <div v-if="show && resource" class="overlay" @keydown.esc.stop="requestClose">
    <div class="dialog-card compact-dialog rebind-dialog" role="dialog" aria-modal="true" aria-labelledby="rebind-title">
      <div class="dialog-head">
        <h3 id="rebind-title" class="dialog-title">{{ $t('app.batchAdd.rebindTitle') }}</h3>
      </div>
      <form class="rebind-body" autocapitalize="none" autocorrect="off" spellcheck="false" @submit.prevent="submit">
        <dl class="rebind-summary">
          <div>
            <dt>{{ $t('app.batchAdd.colName') }}</dt>
            <dd>{{ resource.name }}</dd>
          </div>
          <div>
            <dt>{{ $t('app.batchAdd.colType') }}</dt>
            <dd>{{ resource.type }}</dd>
          </div>
          <div>
            <dt>{{ $t('app.batchAdd.colTarget') }}</dt>
            <dd>{{ targetHost }}:{{ targetPort }}</dd>
          </div>
          <div>
            <dt>{{ $t('app.tunnels.agent.account') }}</dt>
            <dd>{{ resource.username || '—' }}</dd>
          </div>
          <div>
            <dt>{{ $t('app.tunnels.agent.policy') }}</dt>
            <dd>{{ policyLabel }}</dd>
          </div>
        </dl>
        <p class="field-note rebind-note">{{ $t('app.batchAdd.rebindHint') }}</p>
        <div class="rebind-field">
          <span>{{ $t('app.batchAdd.rebindTunnel') }}</span>
          <BootstrapSelect
            v-model="tunnelId"
            searchable
            required
            :disabled="busy"
            :placeholder="$t('app.batchAdd.rebindTunnelPlaceholder')"
            :search-placeholder="$t('gateway.searchTunnels')"
            :empty-text="$t('gateway.noMatches')"
            :options="tunnelOptions"
          />
          <small v-if="selectedTunnel" class="field-note">{{ $t('app.batchAdd.colChain') }}：{{ routeFor(selectedTunnel) }}</small>
          <small v-else-if="!localTunnels.length" class="field-note">{{ $t('app.batchAdd.rebindNoTunnels') }}</small>
        </div>
        <label class="rebind-field">
          <span>{{ $t('app.modals.tunnel.agentPassword') }}</span>
          <input
            v-model="password"
            type="password"
            autocomplete="new-password"
            autocapitalize="none"
            autocorrect="off"
            spellcheck="false"
            :disabled="busy"
          />
        </label>
        <div class="rebind-test-row">
          <button type="button" class="btn btn-sm btn-outline-primary" :disabled="busy || test.status === 'testing'" @click="runTest">
            {{ test.status === 'testing' ? $t('gateway.checking') : $t('gateway.test') }}
          </button>
          <span v-if="test.message" class="test-result rebind-result" :class="{ success: test.status === 'success', error: test.status === 'error' }" role="status" aria-live="polite">
            {{ test.message }}
          </span>
        </div>
        <div v-if="error" class="form-error" role="alert">{{ error }}</div>
      </form>
      <div class="rebind-footer">
        <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="requestClose">{{ $t('app.common.cancel') }}</button>
        <button type="button" class="btn btn-primary btn-sm" :disabled="busy || !tokenValid" @click="submit">
          {{ busy ? $t('app.batchAdd.saving') : $t('app.batchAdd.rebindConfirm') }}
        </button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.rebind-dialog { width: min(540px, calc(100vw - 32px)); max-height: min(680px, calc(100vh - 32px)); display: flex; flex-direction: column; overflow: hidden; padding: 0; }
.rebind-dialog .dialog-head { flex: none; padding: 14px 18px 10px; border-bottom: 1px solid var(--lt-border); }
.rebind-dialog .dialog-title { margin: 0; font-size: 15px; font-weight: 700; }
.rebind-body { flex: 1 1 auto; min-height: 0; overflow-y: auto; padding: 12px 18px; display: grid; gap: 10px; }
.rebind-summary { display: grid; grid-template-columns: repeat(auto-fit, minmax(140px, 1fr)); gap: 6px 12px; margin: 0; padding: 8px 10px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface-soft); font-size: 12px; }
.rebind-summary > div { display: grid; gap: 2px; min-width: 0; }
.rebind-summary dt { color: var(--lt-muted); font-weight: 400; }
.rebind-summary dd { margin: 0; color: var(--lt-ink); overflow-wrap: anywhere; }
.rebind-note { margin: 0; }
.rebind-field { display: grid; gap: 4px; font-size: 13px; font-weight: 600; color: var(--lt-ink); min-width: 0; }
.rebind-field input { width: 100%; min-width: 0; height: 32px; padding: 4px 10px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface); color: var(--lt-ink); font-size: 13px; font-weight: 400; }
.rebind-test-row { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.rebind-result { font-size: 12px; min-width: 0; overflow-wrap: anywhere; }
.rebind-footer { flex: none; display: flex; justify-content: flex-end; gap: 8px; padding: 10px 18px; border-top: 1px solid var(--lt-border); background: var(--lt-surface); }
</style>
