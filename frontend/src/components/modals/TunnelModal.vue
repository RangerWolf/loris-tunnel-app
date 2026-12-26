<script setup>
import BootstrapSelect from '../common/BootstrapSelect.vue'
import SSHKeyPathField from '../common/SSHKeyPathField.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, onUpdated, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Tooltip } from 'bootstrap'
import AIDebugResultCard from '../common/AIDebugResultCard.vue'
import FRPTunnelForm from '../tunnel-forms/FRPTunnelForm.vue'
import DevTunnelForm from '../tunnel-forms/DevTunnelForm.vue'
import CloudflareTunnelForm from '../tunnel-forms/CloudflareTunnelForm.vue'
import AgentAccessFields from '../gateway/AgentAccessFields.vue'
import ServerKeyFields from '../gateway/ServerKeyFields.vue'
import { gatewayPolicyName, resourceAgentState } from '../../utils/gateway-resources'

const props = defineProps({
  show: {
    type: Boolean,
    required: true
  },
  editingTunnelId: {
    type: Number,
    default: null
  },
  tunnelForm: {
    type: Object,
    required: true
  },
  tunnels: {
    type: Array,
    default: () => []
  },
  groups: {
    type: Array,
    default: () => []
  },
  modeOptions: {
    type: Array,
    required: true
  },
  jumpers: {
    type: Array,
    required: true
  },
  inlineJumperForm: {
    type: Object,
    required: true
  },
  authOptions: {
    type: Array,
    required: true
  },
  inlineJumperNeedsKeyFile: {
    type: Boolean,
    required: true
  },
  inlineJumperNeedsPassword: {
    type: Boolean,
    required: true
  },
  inlineJumperShowsPassword: {
    type: Boolean,
    required: true
  },
  jumperLimits: {
    type: Object,
    required: true
  },
  inlineJumperValidationError: {
    type: String,
    default: ''
  },
  tunnelValidationError: {
    type: String,
    default: ''
  },
  tunnelTest: {
    type: Object,
    required: true
  },
  tunnelAiDebug: {
    type: Object,
    required: true
  },
  aiDebugEnabled: {
    type: Boolean,
    default: false
  },
  devTunnelResources: {
    type: Object,
    default: () => ({ state: 'idle', detail: '', items: [] })
  },
  devTunnelAccountState: {
    type: String,
    default: ''
  },
  devTunnelRegionProbe: {
    type: Object,
    default: () => ({ state: 'idle', regions: [], loading: false })
  },
  cloudflareResources: {
    type: Object,
    default: () => ({ state: 'idle', detail: '', items: [] })
  },
  cloudflareAccountState: {
    type: String,
    default: ''
  },
  cloudflareZones: {
    type: Object,
    default: () => ({ state: 'idle', detail: '', items: [] })
  },
  editingTunnelStatus: {
    type: String,
    default: ''
  },
  gatewayState: {
    type: Object,
    default: null
  },
  agentResources: {
    type: Array,
    default: () => []
  },
  agentTest: {
    type: Object,
    default: () => ({ status: 'idle', message: '' })
  },
  agentCli: {
    type: Object,
    default: () => ({ status: 'idle', version: '', message: '' })
  },
  agentSaveError: {
    type: String,
    default: ''
  },
  needsRestart: {
    type: Boolean,
    default: false
  },
  duplicateAgents: {
    type: Array,
    default: () => []
  },
  duplicateResolving: {
    type: Boolean,
    default: false
  },
  duplicateResolveError: {
    type: String,
    default: ''
  },
  revealedAgentPassword: {
    type: String,
    default: ''
  },
  revealingAgentPassword: {
    type: Boolean,
    default: false
  },
  revealAgentPasswordError: {
    type: String,
    default: ''
  },
  serverKeyCheck: {
    type: Object,
    default: null
  },
  serverKeyChecking: {
    type: Boolean,
    default: false
  },
  locked: {
    type: Boolean,
    default: false
  },
  saving: {
    type: Boolean,
    default: false
  }
})

const emit = defineEmits([
  'close',
  'submit',
  'add-jumper',
  'remove-jumper',
  'set-primary-jumper',
  'move-jumper',
  'trim-jumpers-to-primary',
  'test-connection',
  'ai-debug',
  'report-ai-content',
  'provider-change',
  'manage-frp',
  'manage-devtunnel-ids',
  'refresh-devtunnel-resources',
  'select-devtunnel-id',
  'test-devtunnel-regions',
  'manage-cloudflare-ids',
  'refresh-cloudflare-resources',
  'refresh-cloudflare-zones',
  'select-cloudflare-id',
  'open-url',
  'test-agent',
  'detect-agent-cli',
  'edit-resource',
  'retry-agent-config',
  'keep-tunnel-only',
  'check-server-key',
  'clear-server-key-check',
  'reveal-agent-password',
  'hide-agent-password',
  'resolve-duplicate-agents',
])

const { t } = useI18n()
const selectedJumpersHintRef = ref(null)
const providerContentRef = ref(null)
const showMoreJumpers = ref(false)
let selectedJumpersTooltip = null
const isDevTunnel = computed(() => props.tunnelForm?.provider === 'devtunnel')
const isFRP = computed(() => props.tunnelForm?.provider === 'frp')

function applyFRPNameValidity(input = document.getElementById('tunnel-name')) {
  if (!input) return
  const name = String(props.tunnelForm.frpProxyName || props.tunnelForm.name || '').trim()
  const invalid = isFRP.value && name && !/^[a-zA-Z0-9_-]{1,64}$/.test(name)
  input.setCustomValidity(invalid ? t('app.frp.nameAsProxyInvalid') : '')
}

function syncFRPNameValidity(event) {
  applyFRPNameValidity(event.target)
}
const isCloudflare = computed(() => props.tunnelForm?.provider === 'cloudflare')
const isSSH = computed(() => (props.tunnelForm?.provider || 'ssh') === 'ssh')
const isServerMode = computed(() => isSSH.value && props.tunnelForm?.mode === 'server')
const isLocalMode = computed(() => isSSH.value && props.tunnelForm?.mode === 'local')
const serverForm = computed(() => props.tunnelForm?.server || {})
const agentForm = computed(() => props.tunnelForm?.agent || {})
const gatewayPolicies = computed(() => props.gatewayState?.policies || [])
const serverPolicies = computed(() => gatewayPolicies.value.filter((policy) => policy?.type === 'ssh'))
const serverPolicyOptions = computed(() => serverPolicies.value.map((policy) => ({ value: policy.id, label: policy.name })))
const serverJumperOptions = computed(() => (Array.isArray(props.jumpers) ? props.jumpers : []).filter((jumper) => jumper && !jumper.needsCredentials).map((jumper) => ({
  value: jumper.id,
  label: jumper.name,
  description: `${jumper.user}@${jumper.host}:${jumper.port}`,
  searchText: `${jumper.name || ''} ${jumper.user || ''} ${jumper.host || ''} ${jumper.port || ''}`,
})))
const serverTargetModeOptions = computed(() => [
  { value: 'fixed', label: t('app.modals.tunnel.targetFixed') },
  { value: 'dynamic', label: t('app.modals.tunnel.targetDynamic') },
])
const serverScopeOptions = computed(() => [
  { value: 'whitelist', label: t('app.modals.tunnel.targetScopeWhitelist') },
  { value: 'any', label: t('app.modals.tunnel.targetScopeAny') },
])
const serverAuthOptions = computed(() => {
  const options = [
    { value: 'ssh_key', label: t('app.options.auth.sshKey') },
    { value: 'ssh_agent', label: t('app.options.auth.sshAgent') },
  ]
  if (serverForm.value?.targetMode !== 'dynamic') {
    options.unshift({ value: 'password', label: t('app.options.auth.password') })
  }
  return options
})
const serverDynamic = computed(() => serverForm.value?.targetMode === 'dynamic')

function existingResourcePolicy(resource) {
  return gatewayPolicyName(gatewayPolicies.value, resource?.policyId) || '—'
}

function existingResourceStateKey(resource) {
  const state = resourceAgentState(resource)
  return state === 'none' ? 'unverified' : state
}

function existingResourceState(resource) {
  return t(`app.tunnels.agent.${existingResourceStateKey(resource)}`)
}

function existingResourceDot(resource) {
  return {
    allowed: 'running',
    denied: 'stopped',
    unverified: 'busy',
    problem: 'error',
  }[existingResourceStateKey(resource)] || ''
}

const localPortConflictTunnels = computed(() => {
  if (isDevTunnel.value || isCloudflare.value || isFRP.value) return []
  const port = Number(props.tunnelForm?.localPort)
  if (!Number.isInteger(port) || port < 1) return []
  const editingId = Number(props.editingTunnelId)
  return (Array.isArray(props.tunnels) ? props.tunnels : []).filter((tunnel) => {
    const tunnelPort = Number(tunnel?.localPort)
    if (!Number.isInteger(tunnelPort) || tunnelPort !== port) return false
    if (Number.isInteger(editingId) && editingId > 0 && Number(tunnel?.id) === editingId) return false
    return true
  })
})

const localPortConflictWarning = computed(() => {
  const conflicts = localPortConflictTunnels.value
  if (conflicts.length === 0) return ''
  const names = conflicts
    .map((tunnel) => String(tunnel?.name || '').trim())
    .filter(Boolean)
    .join(', ')
  return t('app.modals.tunnel.localPortInUseWarning', {
    port: Number(props.tunnelForm.localPort),
    names: names || String(conflicts.length)
  })
})

const selectedJumperIds = computed(() => {
  const rawIds = Array.isArray(props.tunnelForm?.jumperIds) ? props.tunnelForm.jumperIds : []
  const ids = []
  for (const value of rawIds) {
    const id = Number(value)
    if (!Number.isInteger(id) || id <= 0 || ids.includes(id)) continue
    ids.push(id)
  }
  return ids
})

const primaryJumperId = computed(() => {
  return selectedJumperIds.value.length > 0 ? selectedJumperIds.value[0] : ''
})

const additionalSelectedJumperIds = computed(() => {
  return selectedJumperIds.value.slice(1)
})

const availableAdditionalJumpers = computed(() => {
  const selectedSet = new Set(selectedJumperIds.value)
  return (Array.isArray(props.jumpers) ? props.jumpers : []).filter((jumper) => !selectedSet.has(Number(jumper.id)))
})

const showJumperChainEditor = computed(() => showMoreJumpers.value)

watch(
  () => props.show,
  (visible) => {
    if (!visible) {
      showMoreJumpers.value = false
      return
    }
    showMoreJumpers.value = additionalSelectedJumperIds.value.length > 0
  }
)

watch(showMoreJumpers, (enabled) => {
  if (enabled) return
  if (!props.show) return
  if (selectedJumperIds.value.length <= 1) return
  emit('trim-jumpers-to-primary')
})

function syncSelectedJumpersTooltip() {
  if (!selectedJumpersHintRef.value) {
    if (selectedJumpersTooltip) {
      selectedJumpersTooltip.dispose()
      selectedJumpersTooltip = null
    }
    return
  }

  if (!selectedJumpersTooltip) {
    selectedJumpersTooltip = new Tooltip(selectedJumpersHintRef.value)
  }
  selectedJumpersTooltip.setContent({ '.tooltip-inner': selectedJumpersHintRef.value.getAttribute('data-bs-title') || '' })
}

function disposeTooltips() {
  if (selectedJumpersTooltip) {
    selectedJumpersTooltip.dispose()
    selectedJumpersTooltip = null
  }
}

onMounted(() => {
  syncSelectedJumpersTooltip()
})

onUpdated(() => {
  syncSelectedJumpersTooltip()
})

onBeforeUnmount(() => {
  disposeTooltips()
})

function getJumperById(jumperId) {
  const id = Number(jumperId)
  if (!Number.isInteger(id) || id <= 0) return null
  return (Array.isArray(props.jumpers) ? props.jumpers : []).find((item) => Number(item.id) === id) || null
}

function getJumperDisplayName(jumperId) {
  const jumper = getJumperById(jumperId)
  if (!jumper) return `#${jumperId}`
  return String(jumper.name || '').trim() || `#${jumperId}`
}

function getJumperConnectionLabel(jumperId) {
  const jumper = getJumperById(jumperId)
  if (!jumper) return ''
  return `${jumper.user}@${jumper.host}`
}

function getJumperTooltipLabel(jumperId) {
  const jumper = getJumperById(jumperId)
  if (!jumper) return `#${jumperId}`
  return `${jumper.name} (${jumper.user}@${jumper.host})`
}

function onPrimaryJumperChange(event) {
  const nextId = Number(event)
  if (!Number.isInteger(nextId) || nextId <= 0) return
  emit('set-primary-jumper', nextId)
}

function onProviderChange(event) {
  emit('provider-change', event || 'ssh')
}

const modeLocked = computed(() => Boolean(props.editingTunnelId) || routeDisabled.value)
const sshModeOptions = computed(() => {
  const list = Array.isArray(props.modeOptions) ? [...props.modeOptions] : []
  if (isSSH.value && !list.some((item) => item?.value === 'server')) {
    list.push({ value: 'server', label: t('app.options.mode.server') })
  }
  return list
})

function selectMode(mode) {
  if (modeLocked.value || !mode) return
  props.tunnelForm.mode = mode
}

function selectServerTargetMode(mode) {
  if (routeDisabled.value || !mode || !props.tunnelForm?.server) return
  props.tunnelForm.server.targetMode = mode
}

const showHeaderBetaBadge = computed(() => isServerMode.value)
const groupOptions = computed(() => [
  { value: 0, label: t('app.tunnels.groups.ungrouped') },
  ...props.groups.map((g) => ({ value: g.id, label: g.name })),
])
const primaryJumperOptions = computed(() => (Array.isArray(props.jumpers) ? props.jumpers : [])
  .filter((j) => j && !j.needsCredentials)
  .map((j) => ({
    value: j.id,
    label: j.name,
    description: `${j.user}@${j.host}:${j.port}`,
    searchText: `${j.name || ''} ${j.user || ''} ${j.host || ''} ${j.port || ''}`,
  })))

watch(
  () => [props.tunnelForm?.provider, props.tunnelForm?.frpProxyName],
  async () => {
    await nextTick()
    applyFRPNameValidity()
    if (providerContentRef.value) providerContentRef.value.scrollTop = 0
  },
)
const selectedDuplicateKeepId = ref('')
watch(() => props.duplicateAgents, (list) => {
  if (!Array.isArray(list) || list.length < 2) {
    selectedDuplicateKeepId.value = ''
  } else if (!list.some((item) => item.id === selectedDuplicateKeepId.value)) {
    selectedDuplicateKeepId.value = ''
  }
})
const routeDisabled = computed(() => props.saving || props.locked)
</script>

<template>
  <div v-if="show" class="overlay">
    <div class="dialog-card dialog-large compact-dialog tunnel-dialog">
      <div class="dialog-head tunnel-dialog-head">
        <div class="tunnel-dialog-title-row">
          <h3 class="dialog-title">{{ editingTunnelId ? $t('app.modals.tunnel.editTitle') : $t('app.modals.tunnel.newTitle') }}</h3>
          <span v-if="showHeaderBetaBadge" class="tunnel-beta-pill">
            <span class="tunnel-beta-dot" aria-hidden="true"></span>
            Beta
          </span>
        </div>
      </div>
      <form
        id="tunnel-editor-form"
        class="tunnel-dialog-form"
        :inert="saving ? '' : undefined"
        :aria-busy="saving"
        autocapitalize="none"
        autocorrect="off"
        spellcheck="false"
        @submit.prevent="$emit('submit')"
      >
        <div class="tunnel-dialog-common">
          <div class="row g-3">
            <div class="col-12 col-md-5">
              <label class="form-label" for="tunnel-name">{{ $t('app.modals.tunnel.name') }}</label>
              <input
                id="tunnel-name"
                v-model="tunnelForm.name"
                class="form-control"
                type="text"
                autocapitalize="none"
                autocorrect="off"
                spellcheck="false"
                maxlength="20"
                required
                :disabled="routeDisabled"
                @input="syncFRPNameValidity"
              />
            </div>
            <div class="col-6 col-md-4">
              <label class="form-label">{{ $t('app.modals.tunnel.group') }}</label>
              <BootstrapSelect
                v-model="tunnelForm.groupId"
                :disabled="routeDisabled"
                :options="groupOptions"
              />
            </div>
            <div class="col-6 col-md-3">
              <label class="form-label">{{ $t('app.modals.tunnel.provider') }}</label>
              <BootstrapSelect
                :model-value="tunnelForm.provider || 'ssh'"
                :disabled="!!editingTunnelId || routeDisabled"
                @change="onProviderChange"
                :options="['ssh','devtunnel','frp','cloudflare'].map(v=>({value:v,label:v==='frp'?'FRP':$t('app.providers.'+v)}))"
              />
            </div>
          </div>

          <div
            v-if="isSSH"
            class="tunnel-mode-segmented"
            :class="{ 'is-locked': modeLocked }"
            role="radiogroup"
            :aria-label="$t('app.modals.tunnel.mode')"
            :style="{ '--mode-count': sshModeOptions.length }"
          >
            <button
              v-for="option in sshModeOptions"
              :key="option.value"
              type="button"
              role="radio"
              class="tunnel-mode-option"
              :class="{ 'is-active': tunnelForm.mode === option.value }"
              :aria-checked="tunnelForm.mode === option.value"
              :disabled="modeLocked"
              @click="selectMode(option.value)"
            >
              <span class="tunnel-mode-option-label">{{ option.label }}</span>
            </button>
          </div>
        </div>

        <div ref="providerContentRef" class="tunnel-dialog-provider-content">
          <DevTunnelForm
            v-if="isDevTunnel"
            :tunnel-form="tunnelForm"
            :resources="devTunnelResources"
            :tunnels="tunnels"
            :editing-tunnel-id="editingTunnelId"
            :account-state="devTunnelAccountState"
            :region-probe="devTunnelRegionProbe"
            @manage="emit('manage-devtunnel-ids')"
            @refresh="emit('refresh-devtunnel-resources')"
            @select-id="emit('select-devtunnel-id', $event)"
            @open-url="emit('open-url', $event)"
            @test-regions="emit('test-devtunnel-regions')"
          />
          <FRPTunnelForm v-else-if="isFRP" :tunnel-form="tunnelForm" @manage="emit('manage-frp')" />
          <CloudflareTunnelForm
            v-else-if="isCloudflare"
            :tunnel-form="tunnelForm"
            :resources="cloudflareResources"
            :tunnels="tunnels"
            :editing-tunnel-id="editingTunnelId"
            :account-state="cloudflareAccountState"
            :zones="cloudflareZones"
            @manage="emit('manage-cloudflare-ids')"
            @refresh="emit('refresh-cloudflare-resources')"
            @refresh-zones="emit('refresh-cloudflare-zones')"
            @select-id="emit('select-cloudflare-id', $event)"
            @open-url="emit('open-url', $event)"
          />

          <div v-else class="tunnel-form-sections">
            <!-- Section 1: Jumper (fixed first slot across all SSH modes) -->
            <section class="tunnel-section-card tunnel-jumper-card">
              <div class="tunnel-section-head">
                <label class="form-label mb-0">
                  {{ isServerMode ? $t('app.modals.tunnel.serverJumper') : $t('app.modals.tunnel.jumpers') }}
                </label>
                <span v-if="isServerMode && !jumpers.length" class="tunnel-section-hint">{{ $t('app.modals.tunnel.noJumpersHint') }}</span>
                <span v-else-if="isServerMode" class="tunnel-section-hint">{{ $t('app.modals.tunnel.serverJumperHint') }}</span>
              </div>

              <template v-if="!isServerMode">
                <div class="jumper-primary-row">
                  <span v-if="showMoreJumpers" class="jumper-primary-index">#1</span>
                  <BootstrapSelect
                    class="jumper-primary-select"
                    searchable
                    :model-value="primaryJumperId"
                    :disabled="routeDisabled || jumpers.length === 0"
                    @change="onPrimaryJumperChange"
                    :placeholder="$t('app.modals.tunnel.selectPrimaryJumperPlaceholder')"
                    :search-placeholder="$t('app.modals.tunnel.jumpers')"
                    :options="primaryJumperOptions"
                  />
                </div>
                <div class="tunnel-jumper-switches">
                  <div class="tunnel-jumper-switch-group">
                    <div class="form-check form-switch mb-0">
                      <input
                        id="addMoreJumpersSwitch"
                        v-model="showMoreJumpers"
                        class="form-check-input"
                        type="checkbox"
                        :disabled="routeDisabled || jumpers.length === 0"
                        :aria-expanded="showJumperChainEditor"
                      />
                      <label for="addMoreJumpersSwitch" class="form-check-label">{{ $t('app.modals.tunnel.addMoreJumpers') }}</label>
                    </div>
                    <div v-if="showJumperChainEditor" class="jumper-chain-editor mt-2">
                      <div class="d-flex align-items-center gap-2">
                        <div class="form-label mb-2">{{ $t('app.modals.tunnel.selectedJumpers') }}</div>
                        <span
                          ref="selectedJumpersHintRef"
                          class="hint-dot mb-2"
                          data-bs-toggle="tooltip"
                          data-bs-placement="top"
                          :data-bs-title="$t('app.modals.tunnel.selectedJumpersOrderTooltip')"
                        >?</span>
                      </div>
                      <div class="input-group">
                        <BootstrapSelect
                          v-model="tunnelForm.nextJumperId"
                          :disabled="routeDisabled || availableAdditionalJumpers.length === 0"
                          :placeholder="$t('app.modals.tunnel.selectAdditionalJumperPlaceholder')"
                          :options="availableAdditionalJumpers.map(j=>({value:j.id,label:j.name,description:j.user+'@'+j.host+':'+j.port}))"
                        />
                        <button
                          type="button"
                          class="btn btn-outline-primary"
                          :disabled="routeDisabled || !tunnelForm.nextJumperId"
                          :aria-label="$t('app.modals.tunnel.addJumper')"
                          @click="$emit('add-jumper', tunnelForm.nextJumperId)"
                        >
                          <i class="bi bi-plus-lg" />
                        </button>
                      </div>
                      <div class="field-note mt-1">{{ $t('app.modals.tunnel.jumpersHint') }}</div>
                      <div v-if="selectedJumperIds.length === 0" class="text-muted selected-jumper-empty">
                        {{ $t('app.modals.tunnel.noSelectedJumpers') }}
                      </div>
                      <div v-else class="list-group selected-jumper-list mt-2">
                        <div
                          v-for="(jumperId, index) in selectedJumperIds"
                          :key="`selected-jumper-${index}-${jumperId}`"
                          class="list-group-item py-2 selected-jumper-item"
                        >
                          <div class="selected-jumper-main">
                            <span class="badge text-bg-light">{{ index + 1 }}</span>
                            <div class="selected-jumper-text-wrap" :title="getJumperTooltipLabel(jumperId)">
                              <div class="selected-jumper-name cell-ellipsis">
                                {{
                                  getJumperById(jumperId)
                                    ? getJumperDisplayName(jumperId)
                                    : `${$t('app.options.jumper.unknown')} (#${jumperId})`
                                }}
                              </div>
                              <div v-if="getJumperById(jumperId)" class="text-muted selected-jumper-conn cell-ellipsis">
                                {{ getJumperConnectionLabel(jumperId) }}
                              </div>
                            </div>
                          </div>
                          <div class="selected-jumper-actions">
                            <button
                              type="button"
                              class="btn btn-sm btn-outline-secondary selected-jumper-order-btn"
                              :disabled="routeDisabled || index === 0"
                              :aria-label="$t('app.modals.tunnel.moveJumperUp')"
                              @click="$emit('move-jumper', index, -1)"
                            >
                              <i class="bi bi-arrow-up" />
                            </button>
                            <button
                              type="button"
                              class="btn btn-sm btn-outline-secondary selected-jumper-order-btn"
                              :disabled="routeDisabled || index === selectedJumperIds.length - 1"
                              :aria-label="$t('app.modals.tunnel.moveJumperDown')"
                              @click="$emit('move-jumper', index, 1)"
                            >
                              <i class="bi bi-arrow-down" />
                            </button>
                            <button
                              type="button"
                              class="btn btn-sm btn-outline-danger selected-jumper-remove-btn"
                              :disabled="routeDisabled"
                              :aria-label="$t('app.modals.tunnel.removeJumper')"
                              @click="$emit('remove-jumper', index)"
                            >
                              <i class="bi bi-trash3" />
                            </button>
                          </div>
                        </div>
                      </div>
                    </div>
                  </div>

                  <div class="tunnel-jumper-switch-group">
                    <div class="form-check form-switch mb-0">
                      <input
                        id="appendNewJumperSwitch"
                        v-model="tunnelForm.appendNewJumper"
                        class="form-check-input"
                        type="checkbox"
                        :disabled="routeDisabled"
                      />
                      <label for="appendNewJumperSwitch" class="form-check-label">{{ $t('app.modals.tunnel.appendNewJumper') }}</label>
                    </div>
                    <div v-if="tunnelForm.appendNewJumper" class="inline-jumper-block mt-2">
                      <div class="block-title">{{ $t('app.modals.tunnel.quickCreateJumper') }}</div>
                      <div class="row g-2 mt-0 inline-jumper-form-grid">
                        <div class="col-md-6">
                          <label class="form-label">{{ $t('app.modals.jumper.name') }}</label>
                          <input
                            v-model="inlineJumperForm.name"
                            class="form-control"
                            type="text"
                            autocapitalize="none"
                            autocorrect="off"
                            spellcheck="false"
                            :maxlength="jumperLimits.name"
                            required
                          />
                        </div>
                        <div class="col-md-6">
                          <label class="form-label">{{ $t('app.modals.jumper.user') }}</label>
                          <input
                            v-model="inlineJumperForm.user"
                            class="form-control"
                            type="text"
                            autocapitalize="none"
                            autocorrect="off"
                            spellcheck="false"
                            :maxlength="jumperLimits.user"
                            required
                          />
                        </div>
                        <div class="col-md-8">
                          <label class="form-label">{{ $t('app.modals.jumper.host') }}</label>
                          <input
                            v-model="inlineJumperForm.host"
                            class="form-control"
                            type="text"
                            autocapitalize="none"
                            autocorrect="off"
                            spellcheck="false"
                            :maxlength="jumperLimits.host"
                            required
                          />
                        </div>
                        <div class="col-md-4">
                          <label class="form-label">{{ $t('app.modals.jumper.port') }}</label>
                          <input v-model.number="inlineJumperForm.port" class="form-control" type="number" min="1" max="65535" required />
                        </div>
                        <div class="col-md-6">
                          <label class="form-label">{{ $t('app.modals.jumper.authMethod') }}</label>
                          <BootstrapSelect v-model="inlineJumperForm.authType" :options="authOptions" />
                          <div v-if="inlineJumperForm.authType === 'ssh_agent'" class="field-note mt-1">
                            {{ $t('app.modals.jumper.sshAgentNote') }}
                          </div>
                        </div>
                        <div v-if="inlineJumperForm.authType === 'ssh_agent'" class="col-md-6">
                          <label class="form-label">{{ $t('app.modals.jumper.agentSocketPath') }}</label>
                          <input
                            v-model="inlineJumperForm.agentSocketPath"
                            class="form-control"
                            type="text"
                            autocapitalize="none"
                            autocorrect="off"
                            spellcheck="false"
                            :maxlength="jumperLimits.agentSocketPath"
                            :placeholder="$t('app.modals.jumper.agentSocketPlaceholder')"
                          />
                          <div class="field-note">{{ $t('app.modals.jumper.agentSocketNote') }}</div>
                        </div>
                        <template v-if="inlineJumperNeedsKeyFile">
                          <div class="col-md-7">
                            <label class="form-label" for="inline-jumper-key-path">{{ $t('app.modals.jumper.sshKeyFile') }}</label>
                            <SSHKeyPathField
                              id="inline-jumper-key-path"
                              :model-value="inlineJumperForm.keyPath"
                              :browse-label="$t('app.modals.jumper.browse')"
                              :maxlength="jumperLimits.keyPath"
                              :placeholder="$t('app.modals.jumper.keyPathPlaceholder')"
                              :required="inlineJumperNeedsKeyFile"
                              @update:model-value="inlineJumperForm.keyPath = $event"
                            />
                            <div class="field-note">{{ $t('app.modals.jumper.keyFileNote') }}</div>
                          </div>
                          <div class="col-md-5">
                            <label class="form-label">{{ $t('app.modals.jumper.password') }}</label>
                            <input
                              v-model="inlineJumperForm.password"
                              class="form-control"
                              type="password"
                              autocapitalize="none"
                              autocorrect="off"
                              spellcheck="false"
                              :maxlength="jumperLimits.password"
                              :placeholder="$t('app.modals.jumper.passwordOptionalPlaceholder')"
                              :required="inlineJumperNeedsPassword"
                            />
                          </div>
                        </template>
                        <div v-else-if="inlineJumperShowsPassword" class="col-md-12">
                          <label class="form-label">{{ $t('app.modals.jumper.password') }}</label>
                          <input
                            v-model="inlineJumperForm.password"
                            class="form-control"
                            type="password"
                            autocapitalize="none"
                            autocorrect="off"
                            spellcheck="false"
                            :maxlength="jumperLimits.password"
                            :placeholder="$t('app.modals.jumper.passwordPlaceholder')"
                            :required="inlineJumperNeedsPassword"
                          />
                        </div>
                      </div>
                      <p v-if="inlineJumperValidationError" class="form-error mb-0 mt-3">{{ inlineJumperValidationError }}</p>
                    </div>
                  </div>
                </div>
              </template>

              <template v-else>
                <BootstrapSelect
                  v-model="tunnelForm.server.jumperId"
                  searchable
                  :disabled="routeDisabled || !jumpers.length"
                  :placeholder="$t('app.modals.tunnel.selectServerJumperPlaceholder')"
                  :search-placeholder="$t('app.modals.tunnel.serverJumper')"
                  :options="serverJumperOptions"
                />
              </template>
            </section>

            <!-- Section 2: Route / Target (in-place swap inside stable card) -->
            <section class="tunnel-section-card tunnel-route-card">
              <template v-if="!isServerMode">
                <div class="tunnel-route-pair">
                  <div class="tunnel-endpoint-grid">
                    <div>
                      <label class="form-label">{{ $t('app.modals.tunnel.localHost') }}</label>
                      <input
                        v-model="tunnelForm.localHost"
                        class="form-control"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="routeDisabled"
                        required
                      />
                    </div>
                    <div class="tunnel-port-field">
                      <label class="form-label">{{ $t('app.modals.tunnel.localPort') }}</label>
                      <input
                        v-model.number="tunnelForm.localPort"
                        class="form-control"
                        :class="{ 'is-warning': !!localPortConflictWarning }"
                        type="number"
                        min="1"
                        :disabled="routeDisabled"
                        required
                      />
                    </div>
                  </div>

                  <div class="tunnel-route-arrow" aria-hidden="true">
                    <i class="bi" :class="tunnelForm.mode === 'remote' ? 'bi-arrow-left' : 'bi-arrow-right'" />
                  </div>

                  <div class="tunnel-endpoint-grid">
                    <div>
                      <label class="form-label">{{ $t('app.modals.tunnel.remoteHost') }}</label>
                      <input
                        v-model="tunnelForm.remoteHost"
                        class="form-control"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="routeDisabled || tunnelForm.mode === 'dynamic'"
                        :required="tunnelForm.mode !== 'dynamic'"
                      />
                    </div>
                    <div class="tunnel-port-field">
                      <label class="form-label">{{ $t('app.modals.tunnel.remotePort') }}</label>
                      <input
                        v-model.number="tunnelForm.remotePort"
                        class="form-control"
                        type="number"
                        min="1"
                        :disabled="routeDisabled || tunnelForm.mode === 'dynamic'"
                        :required="tunnelForm.mode !== 'dynamic'"
                      />
                    </div>
                  </div>
                </div>
                <div v-if="localPortConflictWarning" class="field-warning mt-2">{{ localPortConflictWarning }}</div>
              </template>

              <template v-else>
                <div class="tunnel-section-head">
                  <label class="form-label mb-0">{{ $t('app.modals.tunnel.targetMode') }}</label>
                  <div class="tunnel-target-segmented" role="radiogroup" :aria-label="$t('app.modals.tunnel.targetMode')">
                    <button
                      v-for="opt in serverTargetModeOptions"
                      :key="opt.value"
                      type="button"
                      role="radio"
                      class="tunnel-target-option"
                      :class="{ 'is-active': (tunnelForm.server.targetMode || 'fixed') === opt.value }"
                      :aria-checked="(tunnelForm.server.targetMode || 'fixed') === opt.value"
                      :disabled="routeDisabled"
                      @click="selectServerTargetMode(opt.value)"
                    >{{ opt.label }}</button>
                  </div>
                </div>

                <div v-if="!serverDynamic" class="tunnel-endpoint-grid">
                  <div>
                    <label class="form-label">{{ $t('app.modals.tunnel.serverHost') }}</label>
                    <input
                      v-model="tunnelForm.server.targetHost"
                      class="form-control"
                      type="text"
                      autocapitalize="none"
                      autocorrect="off"
                      spellcheck="false"
                      :disabled="routeDisabled"
                      required
                    />
                  </div>
                  <div class="tunnel-port-field">
                    <label class="form-label">{{ $t('app.modals.tunnel.serverPort') }}</label>
                    <input v-model.number="tunnelForm.server.targetPort" class="form-control" type="number" min="1" max="65535" :disabled="routeDisabled" required />
                  </div>
                </div>

                <div v-else class="row g-2">
                  <div class="col-md-5">
                    <label class="form-label">{{ $t('app.modals.tunnel.serverTarget') }}</label>
                    <BootstrapSelect v-model="tunnelForm.server.targetScope" :disabled="routeDisabled" :options="serverScopeOptions" />
                  </div>
                  <div class="col-md-3">
                    <label class="form-label">{{ $t('app.modals.tunnel.defaultPort') }}</label>
                    <input v-model.number="tunnelForm.server.targetPort" class="form-control" type="number" min="1" max="65535" :disabled="routeDisabled" required />
                  </div>
                  <div class="col-md-4">
                    <label class="form-label">{{ $t('app.modals.tunnel.testTarget') }}</label>
                    <input
                      v-model="tunnelForm.server.testTargetHost"
                      class="form-control"
                      type="text"
                      autocapitalize="none"
                      autocorrect="off"
                      spellcheck="false"
                      :disabled="routeDisabled"
                      :placeholder="$t('app.modals.tunnel.testTargetOptional')"
                    />
                  </div>
                  <div v-if="tunnelForm.server.targetScope === 'whitelist'" class="col-md-12">
                    <label class="form-label">{{ $t('app.modals.tunnel.targetWhitelist') }}</label>
                    <textarea
                      v-model="tunnelForm.server.targetCidrsText"
                      class="form-control"
                      rows="2"
                      autocapitalize="none"
                      autocorrect="off"
                      spellcheck="false"
                      :disabled="routeDisabled"
                      required
                    />
                    <div class="field-note">{{ $t('app.modals.tunnel.targetWhitelistHint') }}</div>
                  </div>
                  <div v-else class="col-md-12">
                    <div class="tunnel-any-warning">
                      <div class="field-note mt-0">{{ $t('app.modals.tunnel.targetAnyWarning') }}</div>
                      <div class="form-check mt-1 mb-0">
                        <input id="serverAnyTargetConfirm" v-model="tunnelForm.server.anyTargetConfirmed" class="form-check-input" type="checkbox" :disabled="routeDisabled" required />
                        <label for="serverAnyTargetConfirm" class="form-check-label">{{ $t('app.modals.tunnel.targetAnyConfirm') }}</label>
                      </div>
                    </div>
                  </div>
                </div>
              </template>
            </section>

            <!-- Section 3A: Local Tunnel -> Agent DB Exposure -->
            <section v-if="isLocalMode" class="tunnel-section-card agent-access-section">
              <template v-if="duplicateAgents.length > 1">
                <div class="tunnel-agent-header">
                  <span class="fw-semibold">{{ $t('app.modals.tunnel.duplicateAgentsTitle') }}</span>
                </div>
                <div class="field-note mb-2">{{ $t('app.modals.tunnel.duplicateAgentsHint') }}</div>
                <div class="agent-existing-list mb-2">
                  <label v-for="resource in duplicateAgents" :key="resource.id" class="agent-existing-item agent-duplicate-option">
                    <div class="agent-existing-main">
                      <input
                        v-model="selectedDuplicateKeepId"
                        type="radio"
                        name="duplicate-agent-keep"
                        class="form-check-input m-0"
                        :value="resource.id"
                        :disabled="duplicateResolving"
                      />
                      <span class="lt-status-dot" :class="existingResourceDot(resource)" aria-hidden="true" />
                      <span class="provider-name">{{ resource.name }}</span>
                      <span class="agent-existing-meta">{{ resource.username || '—' }} · {{ resource.database || '—' }} · {{ existingResourcePolicy(resource) }} · {{ existingResourceState(resource) }}</span>
                    </div>
                  </label>
                </div>
                <div v-if="duplicateResolveError" class="field-note text-danger mb-2" role="alert">{{ duplicateResolveError }}</div>
                <div class="d-flex align-items-center gap-2">
                  <button
                    type="button"
                    class="btn btn-sm btn-primary"
                    :disabled="!selectedDuplicateKeepId || duplicateResolving"
                    @click="$emit('resolve-duplicate-agents', selectedDuplicateKeepId)"
                  >
                    {{ duplicateResolving ? $t('app.loading') : $t('app.modals.tunnel.duplicateAgentsConfirm') }}
                  </button>
                  <span class="field-note">{{ $t('app.modals.tunnel.duplicateAgentsRemoveWarn') }}</span>
                </div>
              </template>
              <template v-else>
                <div class="tunnel-agent-header">
                  <div class="form-check form-switch mb-0">
                    <input id="agentAccessSwitch" v-model="tunnelForm.agent.enabled" class="form-check-input" type="checkbox" aria-describedby="agentAccessHint" :disabled="routeDisabled" />
                    <label for="agentAccessSwitch" class="form-check-label">{{ $t('app.modals.tunnel.agentSection') }}</label>
                  </div>
                  <span class="tunnel-beta-pill">
                    <span class="tunnel-beta-dot" aria-hidden="true"></span>
                    Beta
                  </span>
                </div>
                <div id="agentAccessHint" class="field-note">{{ $t('app.modals.tunnel.agentSectionHint') }}</div>
                <div v-if="tunnelForm.agent.enabled || tunnelForm.agent.id" class="agent-access-panel mt-2">
                  <AgentAccessFields
                    :form="tunnelForm.agent"
                    :policies="gatewayPolicies"
                    :disabled="saving"
                    :test-state="agentTest"
                    :cli-state="agentCli"
                    :revealed-password="revealedAgentPassword"
                    :revealing-password="revealingAgentPassword"
                    :reveal-password-error="revealAgentPasswordError"
                    :inline-jumper-pending="tunnelForm.appendNewJumper"
                    @test="$emit('test-agent')"
                    @detect-cli="$emit('detect-agent-cli')"
                    @reveal-password="$emit('reveal-agent-password')"
                    @hide-password="$emit('hide-agent-password')"
                  />
                </div>
              </template>
            </section>

            <!-- Section 3B: Remote Server -> Agent Auth & Policy (same visual slot) -->
            <section v-if="isServerMode" class="tunnel-section-card tunnel-server-auth-card">
              <div class="row g-2">
                <div class="col-md-4">
                  <label class="form-label">{{ $t('app.modals.tunnel.serverUser') }}</label>
                  <input
                    v-model="tunnelForm.server.username"
                    class="form-control"
                    type="text"
                    autocapitalize="none"
                    autocorrect="off"
                    spellcheck="false"
                    :disabled="routeDisabled"
                    required
                  />
                </div>
                <div class="col-md-4">
                  <label class="form-label">{{ $t('app.modals.tunnel.serverAuth') }}</label>
                  <BootstrapSelect v-model="tunnelForm.server.authType" :disabled="routeDisabled" :options="serverAuthOptions" />
                </div>
                <div class="col-md-4">
                  <label class="form-label">{{ $t('app.modals.tunnel.serverPolicy') }}</label>
                  <BootstrapSelect v-model="tunnelForm.server.policyId" :disabled="routeDisabled || !serverPolicies.length" :placeholder="$t('gateway.selectPolicy')" :options="serverPolicyOptions" required />
                  <div v-if="!serverPolicies.length" class="field-note mt-1">{{ $t('app.modals.tunnel.agentNoPolicies') }}</div>
                </div>
                <div v-if="tunnelForm.server.authType === 'password'" class="col-md-6">
                  <label class="form-label">{{ $t('app.modals.tunnel.agentPassword') }}</label>
                  <input
                    v-model="tunnelForm.server.password"
                    class="form-control"
                    type="password"
                    autocomplete="new-password"
                    autocapitalize="none"
                    autocorrect="off"
                    spellcheck="false"
                    :disabled="routeDisabled"
                    required
                  />
                </div>
                <div v-else-if="tunnelForm.server.authType === 'ssh_agent'" class="col-md-12">
                  <div class="field-note mt-0">{{ $t('app.modals.jumper.sshAgentNote') }}</div>
                </div>
                <div v-else class="col-md-12">
                  <ServerKeyFields
                    :form="tunnelForm.server"
                    :disabled="routeDisabled"
                    :checking="serverKeyChecking"
                    :key-check="serverKeyCheck"
                    id-prefix="tunnel-server"
                    :label="$t('app.modals.tunnel.serverKeyPath')"
                    @check-key="$emit('check-server-key')"
                    @clear-key-check="$emit('clear-server-key-check')"
                  />
                </div>
              </div>
            </section>

            <!-- Section 4: Extra options (tunnel modes only, always at bottom) -->
            <div v-if="!isServerMode" class="tunnel-extra-section">
              <div class="tunnel-extra-desc">
                <label class="form-label">{{ $t('app.modals.tunnel.description') }}</label>
                <textarea
                  v-model="tunnelForm.description"
                  class="form-control"
                  rows="2"
                  autocapitalize="none"
                  autocorrect="off"
                  spellcheck="false"
                />
              </div>
              <div class="tunnel-extra-autostart">
                <div class="form-check form-switch mb-0">
                  <input id="autoStartSwitch" v-model="tunnelForm.autoStart" class="form-check-input" type="checkbox" aria-describedby="autoStartHint" />
                  <label for="autoStartSwitch" class="form-check-label">{{ $t('app.modals.tunnel.autoStart') }}</label>
                </div>
                <div id="autoStartHint" class="field-note">{{ $t('app.modals.tunnel.autoStartHint') }}</div>
              </div>
            </div>
          </div>

          <div v-if="!isSSH" class="tunnel-extra-section mt-3">
            <div class="tunnel-extra-desc">
              <label class="form-label">{{ $t('app.modals.tunnel.description') }}</label>
              <textarea
                v-model="tunnelForm.description"
                class="form-control"
                rows="2"
                autocapitalize="none"
                autocorrect="off"
                spellcheck="false"
              />
            </div>
            <div class="tunnel-extra-autostart">
              <div class="form-check form-switch mb-0">
                <input id="autoStartSwitch" v-model="tunnelForm.autoStart" class="form-check-input" type="checkbox" aria-describedby="autoStartHint" />
                <label for="autoStartSwitch" class="form-check-label">{{ $t('app.modals.tunnel.autoStart') }}</label>
              </div>
              <div id="autoStartHint" class="field-note">{{ $t('app.modals.tunnel.autoStartHint') }}</div>
            </div>
          </div>

          <p v-if="tunnelValidationError" class="form-error mb-0 mt-3">{{ tunnelValidationError }}</p>

          <div v-if="agentSaveError" class="gateway-error-banner agent-save-error mt-3" role="alert">
            <i class="bi bi-exclamation-triangle gateway-error-banner-icon" aria-hidden="true"></i>
            <div class="gateway-error-banner-body">
              <div class="agent-saved-state">{{ $t('app.modals.tunnel.agentTunnelSaved') }}</div>
              <div>{{ $t('app.modals.tunnel.agentPendingVerification', { reason: agentSaveError }) }}</div>
            </div>
            <div class="d-flex flex-wrap gap-2">
              <button type="button" class="btn btn-sm btn-primary" @click="$emit('retry-agent-config')">{{ $t('app.modals.tunnel.agentSaveRetry') }}</button>
              <button type="button" class="btn btn-sm btn-outline-secondary" @click="$emit('keep-tunnel-only')">{{ $t('app.modals.tunnel.agentKeepTunnelOnly') }}</button>
            </div>
          </div>

          <div v-if="aiDebugEnabled && tunnelTest.message && tunnelTest.status === 'error'" class="ai-debug-inline-panel mt-3">
            <div class="ai-debug-inline-head">
              <div>
                <div class="ai-debug-inline-title">{{ $t('app.aiDebug.connectionFailed') }}</div>
                <div class="ai-debug-inline-error">{{ tunnelTest.message }}</div>
                <div v-if="tunnelTest.debuggable" class="ai-debug-inline-hint">{{ $t('app.aiDebug.inlineHint') }}</div>
              </div>
              <button
                v-if="tunnelTest.debuggable"
                type="button"
                class="btn btn-sm btn-outline-primary ai-debug-action-btn"
                :disabled="tunnelAiDebug.status === 'analyzing'"
                @click="$emit('ai-debug')"
              >
                <i class="bi" :class="tunnelAiDebug.status === 'analyzing' ? 'bi-hourglass-split' : 'bi-magic'" />
                <span>{{ tunnelAiDebug.status === 'analyzing' ? $t('app.aiDebug.analyzing') : $t('app.aiDebug.action') }}</span>
              </button>
            </div>
            <AIDebugResultCard
              v-if="tunnelAiDebug.status !== 'idle'"
              :state="tunnelAiDebug"
              show-actions
              @retry-debug="$emit('ai-debug')"
              @test-again="$emit('test-connection')"
              @report-content="$emit('report-ai-content')"
            />
          </div>
        </div>
      </form>
      <div class="tunnel-dialog-footer">
        <div class="dialog-left-actions">
          <button
            type="button"
            class="btn btn-outline-primary"
            :disabled="saving || tunnelTest.status === 'testing' || agentTest?.status === 'testing'"
            @click="$emit('test-connection')"
          >
            {{ tunnelTest.status === 'testing' ? $t('app.modals.tunnel.testing') : (isSSH && !isServerMode ? $t('app.modals.tunnel.testSshTunnel') : $t('app.modals.tunnel.testConnection')) }}
          </button>
        </div>
        <div
          v-if="tunnelTest.message && (!aiDebugEnabled || tunnelTest.status !== 'error')"
          class="test-result tunnel-footer-result"
          :class="{ success: tunnelTest.status === 'success', error: tunnelTest.status === 'error' }"
          :title="tunnelTest.message"
          role="status"
          aria-live="polite"
        >
          {{ tunnelTest.message }}
        </div>
        <div v-else-if="needsRestart" class="field-note tunnel-footer-result">
          {{ $t('app.modals.tunnel.restartNotice') }}
        </div>
        <div class="dialog-right-actions">
          <button type="button" class="btn btn-outline-secondary" :disabled="saving" @click="$emit('close')">{{ $t('app.common.cancel') }}</button>
          <button v-if="!locked" type="submit" class="btn btn-primary" form="tunnel-editor-form" :disabled="saving || tunnelTest.status === 'testing' || agentTest?.status === 'testing'">{{ needsRestart ? $t('app.modals.tunnel.saveAndRestart') : $t('app.common.save') }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.tunnel-dialog-title-row {
  display: inline-flex;
  align-items: center;
  gap: 0.5rem;
}

.tunnel-beta-pill {
  display: inline-flex;
  align-items: center;
  gap: 0.3rem;
  padding: 0.08rem 0.45rem;
  border-radius: 999px;
  border: 1px solid var(--lt-warning-border);
  background: var(--lt-warning-bg);
  color: var(--lt-warning-ink);
  font-size: 0.7rem;
  font-weight: 500;
  line-height: 1.35;
  white-space: nowrap;
  user-select: none;
}

.tunnel-beta-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  background: #f59e0b;
  flex-shrink: 0;
}

.tunnel-mode-segmented {
  display: grid;
  grid-template-columns: repeat(var(--mode-count, 4), minmax(0, 1fr));
  gap: 3px;
  margin-top: 0.65rem;
  padding: 3px;
  border: 1px solid var(--lt-border);
  border-radius: var(--lt-radius-md);
  background: var(--lt-surface-soft);
}

.tunnel-mode-option {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 0.35rem;
  min-width: 0;
  height: 30px;
  padding: 0 0.5rem;
  border: 1px solid transparent;
  border-radius: 5px;
  background: transparent;
  color: var(--lt-muted);
  font-size: 0.78rem;
  font-weight: 500;
  line-height: 1.2;
  white-space: nowrap;
  cursor: pointer;
  transition: background-color 120ms ease, color 120ms ease, border-color 120ms ease;
}

.tunnel-mode-option:hover:not(:disabled):not(.is-active) {
  color: var(--lt-ink);
}

.tunnel-mode-option.is-active {
  background: var(--lt-surface);
  border-color: var(--lt-border);
  color: var(--lt-ink);
  font-weight: 600;
}

.tunnel-mode-option:focus-visible {
  outline: 2px solid var(--lt-accent-ink);
  outline-offset: -2px;
}

.tunnel-mode-option:disabled {
  opacity: 0.45;
  cursor: not-allowed;
}

.tunnel-mode-option.is-active:disabled {
  opacity: 1;
  color: var(--lt-muted);
  cursor: default;
}

.tunnel-mode-option-label {
  overflow: hidden;
  text-overflow: ellipsis;
}

.tunnel-section-head {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  margin-bottom: 0.45rem;
  min-height: 24px;
}

.tunnel-section-hint {
  font-size: 0.74rem;
  color: var(--lt-muted);
  text-align: right;
}

.tunnel-jumper-switches {
  display: flex;
  flex-direction: column;
  gap: 0.45rem;
  margin-top: 0.55rem;
}

.tunnel-jumper-switch-group {
  min-width: 0;
}

.tunnel-jumper-switches .form-check-label {
  font-size: 0.78rem;
}

.tunnel-route-pair {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);
  align-items: end;
  gap: 0.55rem;
}

.tunnel-route-arrow {
  display: flex;
  align-items: center;
  justify-content: center;
  height: 34px;
  color: var(--lt-muted);
  font-size: 0.88rem;
}

.tunnel-target-segmented {
  display: inline-grid;
  grid-template-columns: repeat(2, minmax(0, auto));
  gap: 2px;
  padding: 2px;
  border: 1px solid var(--lt-border);
  border-radius: 6px;
  background: var(--lt-surface-soft);
}

.tunnel-target-option {
  height: 24px;
  padding: 0 0.65rem;
  border: 1px solid transparent;
  border-radius: 4px;
  background: transparent;
  color: var(--lt-muted);
  font-size: 0.74rem;
  font-weight: 500;
  line-height: 1;
  white-space: nowrap;
  cursor: pointer;
}

.tunnel-target-option.is-active {
  background: var(--lt-surface);
  border-color: var(--lt-border);
  color: var(--lt-ink);
  font-weight: 600;
}

.tunnel-target-option:disabled {
  opacity: 0.55;
  cursor: not-allowed;
}

.tunnel-any-warning {
  padding: 0.55rem 0.7rem;
  border: 1px solid var(--lt-warning-border);
  border-radius: 6px;
  background: var(--lt-warning-bg);
  color: var(--lt-warning-ink);
}

.tunnel-any-warning .field-note {
  color: var(--lt-warning-ink);
}

.agent-access-section.tunnel-section-card {
  padding-top: 0.7rem;
  border-top: 1px solid var(--lt-border);
}

.tunnel-agent-header {
  display: flex;
  align-items: center;
  justify-content: flex-start;
  flex-wrap: wrap;
  gap: 0.5rem;
}

.tunnel-agent-header .form-check-label {
  font-weight: 600;
}

.tunnel-extra-section {
  display: flex;
  flex-direction: column;
  gap: 0.75rem;
  padding-top: 0.1rem;
}

.tunnel-extra-desc,
.tunnel-extra-autostart {
  min-width: 0;
}

@media (max-width: 680px) {
  .tunnel-mode-segmented {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .tunnel-route-pair {
    grid-template-columns: minmax(0, 1fr);
  }
  .tunnel-route-arrow {
    display: none;
  }
}
</style>
