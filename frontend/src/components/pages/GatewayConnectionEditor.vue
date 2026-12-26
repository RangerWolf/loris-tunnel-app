<script setup>
import BootstrapSelect from '../common/BootstrapSelect.vue'
import SSHKeyPathField from '../common/SSHKeyPathField.vue'
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as backend from '../../../wailsjs/go/main/App'
import { formatGatewayDiagnostic, formatKeyCheck, initialKeySource, payloadKeySource } from '../../utils/gateway-error'
import { buildDatabaseTunnelOptions, inferDatabaseEngine, suggestGatewayResourceName } from '../../utils/gateway-tunnel'

const props = defineProps({
  row: Object, clone: Boolean, state: Object, policyName: Function,
  formatError: Function, busy: Boolean, error: String, hidden: Boolean,
  groups: { type: Array, default: () => [] },
})
const emit = defineEmits(['close', 'save', 'jumper', 'policy', 'clearError'])
const { t } = useI18n()
const tr = key => t('gateway.' + key)
const engines = { mysql: 'MySQL', postgres: 'PostgreSQL', clickhouse: 'ClickHouse', doris: 'Doris', redis: 'Redis', elasticsearch: 'Elasticsearch', mongodb: 'MongoDB' }
const ports = { mysql: 3306, postgres: 5432, clickhouse: 9000, doris: 9030, redis: 6379, elasticsearch: 9200, mongodb: 27017 }
const dialog = ref(null)
const scroller = ref(null)
const body = ref(null)
const opener = document.activeElement
onMounted(() => dialog.value.querySelector('.choice[aria-pressed=true]')?.focus())
onBeforeUnmount(() => opener?.focus())
const row = props.row
const editing = !!row && !props.clone
const kind = ref(!row ? '' : row.type === 'ssh' ? 'server' : 'database')
const db = computed(() => kind.value === 'database')
const allTunnels = computed(() => props.state.tunnels ?? [])
const dbTunnels = computed(() => buildDatabaseTunnelOptions(allTunnels.value, props.state.resources ?? []))
const hasDbTunnels = computed(() => dbTunnels.value.length > 0)
const clonedBoundTunnel = !editing && props.clone && row?.type !== 'ssh' && row?.targetMode !== 'direct' && Number(row?.tunnelId) > 0
  ? allTunnels.value.find(t => t.id === row.tunnelId) ?? null
  : null
const direct = ref(editing ? row.targetMode === 'direct' : !clonedBoundTunnel)
const selectedTunnelId = ref(editing ? (Number(row?.tunnelId) || 0) : (clonedBoundTunnel ? clonedBoundTunnel.id : 0))
const nameEditedByUser = ref(editing)
const usernameInput = ref(null)
const engineField = ref(null)
const cliPathInput = ref(null)
const creatingDb = computed(() => !editing && db.value)
const showTunnelPicker = computed(() => creatingDb.value && !direct.value)
const selectedTunnel = computed(() => {
  const id = Number(selectedTunnelId.value) || 0
  if (!id) return null
  return dbTunnels.value.find(t => t.id === id) ?? allTunnels.value.find(t => t.id === id) ?? null
})
function tunnelRoute(tunnel) {
  return [...(tunnel.jumperNames ?? []), tunnel.address].filter(Boolean).join(' → ')
}
const tunnelSelectOptions = computed(() => {
  const list = [...dbTunnels.value]
  if (selectedTunnel.value && !list.some(t => t.id === selectedTunnel.value.id)) {
    const linkedCount = (props.state.resources ?? [])
      .filter(r => r && r.targetMode !== 'direct' && Number(r.tunnelId) === selectedTunnel.value.id).length
    list.unshift({ ...selectedTunnel.value, linkedCount })
  }
  return list.map(item => ({
    value: item.id,
    label: item.linkedCount > 0 ? `${item.name} (${tr('tunnelLinked')})` : item.name,
    description: tunnelRoute(item),
    searchText: [item.name, item.address, ...(item.jumperNames ?? [])].join(' '),
  }))
})
const jumpers = computed(() => props.state.jumpers ?? [])
const policies = computed(() => props.state.policies.filter(p => p.type === (db.value ? 'sql' : 'ssh')))
const defaultPolicy = () => (policies.value.find(p => p.mode === 'readonly') ??
  policies.value.find(p => p.mode === 'allowlist'))?.id ?? ''
const hops = ref(row?.jumperIds?.length ? [...row.jumperIds] : [''])
const initialPath = row?.keyPath ?? ''
const keyPaths = ref({ local: initialPath, jumper: initialPath })
const initialName = editing ? row.name : (clonedBoundTunnel ? suggestGatewayResourceName(row.name || clonedBoundTunnel.name, props.state.resources ?? []) : '')
const form = ref({
  id: editing ? row.id : '', name: initialName, groupId: Math.max(0, Number(row?.groupId) || 0), type: row?.type ?? '',
  targetHost: row?.resolvedHost || row?.targetHost || '', targetPort: row?.resolvedPort || row?.targetPort || 22,
  sshTargetMode: row?.sshTargetMode === 'dynamic' ? 'dynamic' : 'fixed',
  sshTargetScope: row?.sshTargetScope === 'any' ? 'any' : 'whitelist',
  sshTargetCidrsText: (row?.sshTargetCidrs ?? []).join('\n'),
  anyTargetConfirmed: editing && row?.sshTargetScope === 'any',
  policyId: row?.policyId ?? '', username: row?.username ?? '', authType: row?.authType || 'ssh_key',
  password: '', keyPath: initialPath, keySource: initialKeySource(editing ? row : null),
  database: row?.database ?? '', tls: !!row?.tls,
  bypassHostVerification: row ? row.bypassHostVerification === true : false,
  cliPath: row?.cliPath ?? '', timeoutSeconds: row?.timeoutSeconds ?? 30, maxRows: row?.maxRows ?? 1000,
})
const serverGroupSelectOptions = computed(() => [
  { value: 0, label: t('app.tunnels.groups.ungrouped') },
  ...(props.groups ?? []).map(g => ({ value: Number(g.id), label: g.name })),
])
const dynamicTarget = computed(() => !db.value && direct.value && form.value.sshTargetMode === 'dynamic')
const targetScopeOptions = computed(() => [
  { value: 'whitelist', label: tr('targetScopeWhitelist') },
  { value: 'any', label: tr('targetScopeAny') },
])
const authOptions = computed(() => {
  const options = [
    { value: 'ssh_key', label: t('app.options.auth.sshKey') },
    { value: 'ssh_agent', label: t('app.options.auth.sshAgent') },
  ]
  if (!dynamicTarget.value) options.unshift({ value: 'password', label: t('app.options.auth.password') })
  return options
})
watch(policies, () => {
  if (!form.value.policyId && kind.value) form.value.policyId = defaultPolicy()
})
const policy = computed(() => policies.value.find(p => p.id === form.value.policyId))
const manualPort = ref(!!row && row.resolvedPort !== ports[row.type])
function changeEngine() {
  const f = form.value
  if (!manualPort.value || !f.targetPort) f.targetPort = ports[f.type]
  f.password = f.cliPath = ''
}
function move(i, delta) {
  const next = [...hops.value]
  next.splice(i + delta, 0, ...next.splice(i, 1))
  hops.value = next
}
const selection = computed(() => ({
  jumperIds: hops.value,
  jumperRefs: hops.value.map(id => jumpers.value.find(j => j.id === id)?.syncId ?? ''),
}))
// A password typed for one destination must never follow changes to the route.
watch(() => JSON.stringify([direct.value, selectedTunnelId.value, selection.value, form.value.targetHost, form.value.targetPort,
  form.value.username, form.value.cliPath, form.value.keyPath]), () => { form.value.password = '' })
function setConnectionSource(nextDirect) {
  if (editing || !db.value || direct.value === nextDirect) return
  if (!nextDirect && !hasDbTunnels.value) return
  direct.value = nextDirect
  selectedTunnelId.value = 0
  showPath.value = false
  detail.value = ''
  manualPort.value = false
  form.value.password = ''
  form.value.cliPath = ''
  if (nextDirect) {
    if (!nameEditedByUser.value) form.value.name = ''
    form.value.targetHost = ''
    form.value.targetPort = form.value.type ? ports[form.value.type] : null
  } else {
    form.value.targetHost = ''
    form.value.targetPort = null
  }
}
async function applyTunnelSelection(tunnelId) {
  const id = Number(tunnelId) || 0
  selectedTunnelId.value = id
  form.value.password = ''
  if (!id) return
  const tunnel = selectedTunnel.value
  if (!tunnel) return
  if (!nameEditedByUser.value) {
    form.value.name = suggestGatewayResourceName(tunnel.name, props.state.resources ?? [])
  }
  const inferred = inferDatabaseEngine(tunnel)
  if (inferred) {
    form.value.type = inferred
    form.value.cliPath = ''
  }
  await nextTick()
  if (form.value.type) {
    usernameInput.value?.focus()
  } else {
    engineField.value?.querySelector('.bootstrap-select-trigger')?.focus()
  }
}
const activeKeySlot = computed(() => form.value.keySource === 'jumper' ? 'jumper' : 'local')
watch(() => form.value.keyPath, value => { keyPaths.value[activeKeySlot.value] = value })
function setKeySource(next) {
  if (next !== 'local' && next !== 'jumper') return
  if (form.value.keySource === next) return
  keyPaths.value[activeKeySlot.value] = form.value.keyPath
  form.value.keySource = next
  form.value.keyPath = keyPaths.value[next]
  form.value.password = ''
  clearKeyCheck()
}
function resetKeyFields() {
  form.value.password = ''
  form.value.keyPath = ''
  keyPaths.value = { local: '', jumper: '' }
  form.value.keySource = 'local'
  clearKeyCheck()
}
function changeKind(next) {
  if (editing || kind.value === next) return
  showPath.value = false
  detail.value = ''
  if (scroller.value) scroller.value.scrollTop = 0
  kind.value = next
  manualPort.value = false
  selectedTunnelId.value = 0
  direct.value = !(next === 'database' && hasDbTunnels.value)
  if (!nameEditedByUser.value) form.value.name = ''
  Object.assign(form.value, {
    type: db.value ? '' : 'ssh', targetHost: '', targetPort: db.value ? null : 22,
    sshTargetMode: 'fixed', sshTargetScope: 'whitelist', sshTargetCidrsText: '', anyTargetConfirmed: false,
    username: '', password: '', keyPath: '', keySource: 'local', authType: 'ssh_key', database: '', tls: false,
    bypassHostVerification: !db.value, policyId: defaultPolicy(), timeoutSeconds: db.value ? 120 : 30, cliPath: '', maxRows: 1000,
  })
  keyPaths.value = { local: '', jumper: '' }
  clearKeyCheck()
}
function setTargetMode(mode) {
  if (mode !== 'fixed' && mode !== 'dynamic') return
  if (form.value.sshTargetMode === mode) return
  form.value.sshTargetMode = mode
  if (mode !== 'dynamic') return
  if (form.value.authType === 'password') {
    form.value.authType = 'ssh_key'
    form.value.password = ''
  }
  if (form.value.keySource === 'auto') {
    form.value.keySource = 'local'
    form.value.password = ''
    clearKeyCheck()
  }
  if (form.value.sshTargetScope !== 'any') form.value.sshTargetScope = 'whitelist'
}
const serverKey = computed(() => !db.value && form.value.authType === 'ssh_key')
const legacyAuto = computed(() => serverKey.value && form.value.keySource === 'auto')
const lastHopName = computed(() => jumpers.value.find(j => j.id === hops.value[hops.value.length - 1])?.name ?? '')
const keyJumperHint = computed(() => lastHopName.value ? t('gateway.keyJumperHint', { name: lastHopName.value }) : tr('keyJumperHintGeneric'))
const payload = computed(() => {
  const { sshTargetCidrsText, ...resource } = form.value
  return {
    ...resource,
    authType: db.value ? (editing ? row.authType : '') : form.value.authType,
    bypassHostVerification: !db.value && form.value.bypassHostVerification,
    keySource: payloadKeySource(db.value, form.value.authType, form.value.keySource),
    password: !serverKey.value || form.value.keySource === 'jumper' ? (db.value || form.value.authType === 'password' ? form.value.password : '') : form.value.password,
    ...(direct.value ? { ...selection.value, targetMode: 'direct', tunnelId: 0 } :
      { tunnelId: editing ? row.tunnelId : (Number(selectedTunnelId.value) || 0), jumperIds: [], jumperRefs: [], targetMode: '', targetHost: '', targetPort: 0 }),
    ...(dynamicTarget.value ? {
      targetHost: '',
      sshTargetMode: 'dynamic',
      sshTargetScope: form.value.sshTargetScope === 'any' ? 'any' : 'whitelist',
      sshTargetCidrs: form.value.sshTargetScope === 'whitelist'
        ? sshTargetCidrsText.split(/[\n,]/).map(item => item.trim()).filter(Boolean)
        : [],
      anyTargetConfirmed: form.value.sshTargetScope === 'any' && !!form.value.anyTargetConfirmed,
    } : {
      sshTargetMode: '',
      sshTargetScope: '',
      sshTargetCidrs: [],
      anyTargetConfirmed: false,
    }),
  }
})
const detection = ref('')
const detectionTone = ref('')
const showPath = ref(!!row?.cliPath)
const blocked = ref(false)
const detail = ref('')
const detailText = computed(() => detail.value === 'cli' ? detection.value : errorText.value)
const errorText = computed(() => props.error ? props.formatError(props.error) : result.value)
const canDetectCli = computed(() => db.value && !!form.value.type && (direct.value ? !hops.value.some(id => !id) : !!selectedTunnelId.value))
const effectiveDbPort = computed(() => direct.value ? (Number(form.value.targetPort) || 0) : (Number(selectedTunnel.value?.remotePort) || 0))
const defaultCliPlaceholder = computed(() => ({
  mysql: '/usr/bin/mysql',
  doris: '/usr/bin/mysql',
  postgres: '/usr/bin/psql',
  clickhouse: [8123, 8443].includes(effectiveDbPort.value) ? '/usr/bin/curl' : '/usr/bin/clickhouse-client',
  redis: '/usr/bin/redis-cli',
  elasticsearch: '/usr/bin/curl',
  mongodb: '/usr/bin/mongosh',
})[form.value.type] ?? '')
async function openDetail(source) {
  detail.value = source
  await nextTick()
  body.value?.querySelector('.message-detail')?.focus()
}
async function toggleCliPath() {
  showPath.value = !showPath.value
  if (showPath.value) {
    await nextTick()
    cliPathInput.value?.focus()
  }
}
let seq = 0, timer, checkingTimer
function detect(delay = 0, force = false) {
  const ticket = ++seq
  clearTimeout(timer)
  clearTimeout(checkingTimer)
  blocked.value = false
  if (!db.value || !form.value.type) {
    detection.value = ''
    detectionTone.value = ''
    return
  }
  if (direct.value ? hops.value.some(id => !id) : !selectedTunnelId.value) {
    detection.value = ''
    detectionTone.value = ''
    return
  }
  const runDetect = async () => {
    if (force) {
      detection.value = tr('checking')
      detectionTone.value = 'pending'
    } else {
      checkingTimer = setTimeout(() => {
        if (ticket === seq) {
          detection.value = tr('checking')
          detectionTone.value = 'pending'
        }
      }, 80)
    }
    try {
      const cliQuery = direct.value
        ? { ...selection.value, type: form.value.type, cliPath: form.value.cliPath, targetPort: Number(form.value.targetPort) || 0, force }
        : { tunnelId: Number(selectedTunnelId.value) || 0, type: form.value.type, cliPath: form.value.cliPath, force }
      const reply = await backend.DetectGatewayCLI(cliQuery)
      if (ticket !== seq) return
      clearTimeout(checkingTimer)
      blocked.value = ['cliNotInstalled', 'cliIncompatible'].includes(reply.status)
      detectionTone.value = reply.status === 'cliFound' ? 'ok' : blocked.value ? 'error' : 'warning'
      detection.value = tr(reply.status) + (reply.version ? ' · ' + reply.version : '')
    } catch (e) {
      if (ticket === seq) {
        clearTimeout(checkingTimer)
        detectionTone.value = 'error'
        detection.value = props.formatError(String(e?.message ?? e))
      }
    }
  }
  if (delay > 0) {
    detection.value = tr('checking')
    detectionTone.value = 'pending'
    timer = setTimeout(runDetect, delay)
  } else {
    runDetect()
  }
}
watch(() => [kind.value, direct.value, selectedTunnelId.value, form.value.type, effectiveDbPort.value, JSON.stringify(selection.value)], () => detect(0, false), { immediate: true })
const testing = ref(false)
const checking = ref(false)
const result = ref('')
const rawResult = ref('')
const keyCheck = ref(null)
const proof = ref('')
let revision = 0, checkSeq = 0
const testSucceeded = computed(() => !props.error && !!proof.value && !!result.value)
const testFailed = computed(() => !!props.error || (!!result.value && !proof.value))
function clearKeyCheck() {
  checkSeq++
  keyCheck.value = null
  checking.value = false
}
watch(payload, () => {
  revision++
  proof.value = result.value = rawResult.value = ''
  emit('clearError')
}, { deep: true, flush: 'sync' })
watch(() => [form.value.keySource, form.value.keyPath, form.value.password, form.value.authType, JSON.stringify(selection.value)], () => {
  if (checking.value || keyCheck.value) clearKeyCheck()
})
onBeforeUnmount(() => { seq++; revision++; checkSeq++; clearTimeout(timer); clearTimeout(checkingTimer) })
const keyIcons = { ok: '✓', warning: '⚠', error: '✕' }
const keyLine = computed(() => {
  const line = formatKeyCheck(keyCheck.value, t)
  return line ? { ...line, icon: keyIcons[line.tone] ?? '' } : null
})
function validJumperSelection() {
  const invalid = dialog.value?.querySelector('.hop .bootstrap-select-trigger[aria-required=true][aria-invalid=true], .hop .bootstrap-select-trigger[aria-required=true][data-missing=true]')
  if (invalid) { invalid.focus(); return false }
  return true
}
function validKeyPath() {
  if (!serverKey.value || form.value.keyPath?.trim()) return true
  keyCheck.value = { status: 'KEY_EMPTY' }
  dialog.value?.querySelector('#gateway-key-path')?.focus()
  return false
}
async function checkKey() {
  if (checking.value || testing.value || props.busy || !serverKey.value) return
  if (!validKeyPath()) return
  if (form.value.keySource === 'jumper' && !validJumperSelection()) return
  const ticket = ++checkSeq
  checking.value = true
  keyCheck.value = { pending: true }
  try {
    const reply = await backend.CheckGatewaySSHKey(payload.value)
    if (ticket !== checkSeq) return
    keyCheck.value = reply ?? { status: 'CONNECTION_FAILED' }
  } catch (e) {
    if (ticket !== checkSeq) return
    keyCheck.value = { status: 'CONNECTION_FAILED' }
  } finally { if (ticket === checkSeq) checking.value = false }
}
const testDialogOpen = ref(false)
const testTargetHost = ref('')
const testTargetError = ref('')
const testTargetInput = ref(null)
const testJumpers = computed(() => hops.value.map(id => jumpers.value.find(j => j.id === id)?.name).filter(Boolean).join(' → ') || '—')
const testAuthLabel = computed(() => {
  if (form.value.authType === 'ssh_agent') return t('app.options.auth.sshAgent')
  return `${t('app.options.auth.sshKey')} · ${tr(form.value.keySource === 'jumper' ? 'keyJumper' : 'keyLocal')}`
})
function openTestDialog() {
  testTargetHost.value = ''
  testTargetError.value = ''
  testDialogOpen.value = true
  nextTick(() => testTargetInput.value?.focus())
}
function closeTestDialog() {
  if (testing.value) return
  testDialogOpen.value = false
  testTargetError.value = ''
}
function editorEscape() {
  if (testDialogOpen.value) { closeTestDialog(); return }
  if (!props.busy) emit('close')
}
function validTargetSettings() {
  if (!dynamicTarget.value) return true
  if (form.value.sshTargetScope === 'any') {
    if (!form.value.anyTargetConfirmed) {
      dialog.value?.querySelector('#gateway-any-target-confirm')?.focus()
      return false
    }
    return true
  }
  if (!form.value.sshTargetCidrsText.trim()) {
    dialog.value?.querySelector('#gateway-target-cidrs')?.focus()
    return false
  }
  return true
}
async function test() {
  if (testing.value || checking.value || props.busy) return
  if (!validTargetSettings()) return
  if (dynamicTarget.value) {
    openTestDialog()
    return
  }
  await runDraftTest()
}
async function startDynamicTest() {
  if (testing.value || checking.value || props.busy) return
  const host = testTargetHost.value.trim()
  if (!host) {
    testTargetError.value = tr('testTargetRequired')
    testTargetInput.value?.focus()
    return
  }
  testTargetError.value = ''
  await runDraftTest({ testTargetHost: host })
}
async function runDraftTest(extra = {}) {
  const current = revision
  proof.value = result.value = rawResult.value = ''
  emit('clearError')
  testing.value = true
  try {
    const reply = await backend.TestGatewayConnectionDraft({ ...payload.value, ...extra })
    if (current !== revision) return
    proof.value = reply.verificationToken
    result.value = tr(proof.value ? 'tested' : 'cliConnectionFailed')
    testDialogOpen.value = false
    testTargetError.value = ''
  } catch (e) {
    if (current === revision) {
      rawResult.value = String(e?.message ?? e)
      const message = props.formatError(rawResult.value)
      if (testDialogOpen.value) {
        testTargetError.value = message
      } else {
        result.value = message
        if (db.value && ['CLI_NOT_INSTALLED', 'JUMPER_FAILED'].includes(rawResult.value)) {
          detect(0, true)
        }
      }
    }
  } finally { testing.value = false }
}
function validSelections() {
  const invalid = dialog.value?.querySelector('.bootstrap-select-trigger[aria-required=true][aria-invalid=true], .bootstrap-select-trigger[aria-required=true][data-missing=true]')
  if (invalid) { invalid.focus(); return false }
  return true
}
function save() {
  if (legacyAuto.value) return
  if (!validKeyPath()) return
  if (!validSelections()) return
  if (!validTargetSettings()) return
  if (!kind.value || props.busy || testing.value || checking.value) return
  emit('save', { ...payload.value, verificationToken: proof.value })
  proof.value = result.value = ''
}
if (!row) changeKind('server')
</script>

<template>
  <div v-show="!hidden" class="overlay remote-dialog" role="dialog" aria-modal="true" aria-labelledby="connection-title"
    @keydown.esc="editorEscape">
    <form ref="dialog" class="dialog-card compact-dialog connection" @submit.prevent="save" :inert="testDialogOpen || undefined">
      <div ref="scroller" class="connection-scroll">
        <div class="dialog-head connection-head">
          <h3 id="connection-title" class="dialog-title">{{ tr(editing ? 'editConnection' : 'newConnection') }}</h3>
          <span v-if="editing" class="connection-kind-tag"><i :class="['bi', kind === 'server' ? 'bi-hdd-stack' : 'bi-database']" aria-hidden="true"></i>{{ tr(kind) }}</span>
        </div>
        <div v-if="!editing" class="connection-kinds">
          <button v-for="key in ['server','database']" :key="key" type="button" class="choice"
            :aria-describedby="'kind-info-' + key" :aria-pressed="kind === key" :disabled="busy" @click="changeKind(key)">
            <i :class="['bi me-2', key === 'server' ? 'bi-hdd-stack' : 'bi-database']" aria-hidden="true"></i>{{ tr(key) }}
            <small :id="'kind-info-' + key">{{ tr(key + 'Info') }}</small>
          </button>
        </div>
        <div ref="body" class="body" :class="{ 'new-db': creatingDb, 'manual-db': creatingDb && direct }" :inert="busy || undefined">
          <template v-if="kind">
            <div v-if="creatingDb && hasDbTunnels" class="source-head">
              <span class="source-label">{{ tr('connectionSource') }}</span>
              <div class="key-source-segment" role="group" :aria-label="tr('connectionSource')">
                <button type="button" class="seg-btn" :aria-pressed="!direct" :disabled="busy" @click="setConnectionSource(false)">{{ tr('fromTunnel') }}</button>
                <button type="button" class="seg-btn" :aria-pressed="direct" :disabled="busy" @click="setConnectionSource(true)">{{ tr('manualConfig') }}</button>
              </div>
            </div>
            <div class="pair common-fields" :class="{ 'align-items-end': creatingDb }">
              <label v-if="!creatingDb">{{ tr('connectionName') }}<input v-model="form.name" required maxlength="100" type="text" autocapitalize="none" autocorrect="off" spellcheck="false" @input="nameEditedByUser = true"></label>
              <div v-if="!db && direct && groups.length" class="select-field">
                <span>{{ t('app.modals.tunnel.group') }}</span>
                <BootstrapSelect v-model="form.groupId" :disabled="busy" :options="serverGroupSelectOptions" />
              </div>
              <div v-if="showTunnelPicker" class="select-field">
                <span>{{ tr('databaseTunnel') }}</span>
                <BootstrapSelect data-testid="gateway-tunnel" v-model="selectedTunnelId" required searchable
                  :placeholder="tr('pickTunnel')" :search-placeholder="tr('searchTunnels')" :empty-text="tr('noMatches')"
                  :options="tunnelSelectOptions" @change="applyTunnelSelection" />
              </div>
              <template v-else-if="direct">
                <div v-for="(id,i) in hops" :key="i" class="hop" :class="{ 'extra-hop': i > 0 }">
                  <div class="select-field">
                    <span>{{ tr('jumper') }} {{ hops.length > 1 ? i+1 : '' }}</span>
                    <BootstrapSelect v-model="hops[i]" required searchable :placeholder="tr('pickJumper')" :search-placeholder="tr('search')" :empty-text="tr('noMatches')" :options="jumpers.map(j=>({value:j.id,label:j.name,description:j.address,disabled:j.id!==id&&hops.includes(j.id)}))"/>
                  </div>
                  <template v-if="hops.length > 1">
                    <button type="button" class="hop-icon-btn" :disabled="!i" :aria-label="tr('up')" @click="move(i,-1)">↑</button>
                    <button type="button" class="hop-icon-btn" :disabled="i === hops.length-1" :aria-label="tr('down')" @click="move(i,1)">↓</button>
                    <button type="button" class="hop-icon-btn" :aria-label="tr('delete')" @click="hops.splice(i,1)">×</button>
                  </template>
                </div>
              </template>
              <div v-else class="tunnel-binding">
                <span class="tunnel-binding-label">{{ tr('tunnel') }}</span>
                <div class="tunnel-binding-value" :title="`${row.tunnelName || '—'} · ${row.address}`">{{ row.tunnelName || '—' }} · {{ row.address }}</div>
              </div>
              <label v-if="creatingDb">
                <span>{{ tr('connectionName') }}<small v-if="showTunnelPicker && selectedTunnel && !nameEditedByUser" class="name-hint">{{ tr('autoNameHint') }}</small></span>
                <input v-model="form.name" required maxlength="100" type="text" autocapitalize="none" autocorrect="off" spellcheck="false"
                  :placeholder="showTunnelPicker && !selectedTunnel && !nameEditedByUser ? tr('autoNamePlaceholder') : undefined"
                  @input="nameEditedByUser = true">
              </label>
            </div>
            <div v-if="showTunnelPicker && selectedTunnel" class="tunnel-route-summary" role="status">
              <i class="bi bi-signpost-split" aria-hidden="true"></i>
              <span class="route-summary-label">{{ tr('routeSummary') }}</span>
              <span class="route-summary-value">{{ tunnelRoute(selectedTunnel) || '—' }}</span>
            </div>
            <template v-if="db">
              <div class="pair align-items-end">
                <div ref="engineField" class="select-field"><span>{{ tr('engine') }}</span><BootstrapSelect data-testid="gateway-engine" v-model="form.type" required :disabled="editing" @change="changeEngine" :options="Object.entries(engines).map(([value,label])=>({value,label}))"/></div>
                <div class="detection-col">
                  <div class="detection-head">
                    <span class="detection-label">{{ tr('jumperClient') }}</span>
                    <button type="button" class="link detection-toggle" :disabled="busy" @click="toggleCliPath">{{ tr(showPath ? 'collapse' : 'customCliPath') }}</button>
                  </div>
                  <div class="detection-bar" :class="detection ? 'is-' + detectionTone : 'is-empty'">
                    <template v-if="detection">
                      <span v-if="detectionTone === 'pending'" class="spinner-border spinner-border-sm detection-spinner" aria-hidden="true"></span>
                      <i v-else class="bi detection-icon" :class="detectionTone === 'ok' ? 'bi-check-circle-fill' : detectionTone === 'error' ? 'bi-x-circle-fill' : 'bi-exclamation-circle-fill'" aria-hidden="true"></i>
                      <button type="button" role="status" class="detection-text" :title="detection" @click="openDetail('cli')">{{ detection }}</button>
                      <button type="button" class="detection-retry" :disabled="detectionTone === 'pending'" :title="tr('retryDefaults')" @click="detect(0, true)">
                        <i class="bi bi-arrow-clockwise" aria-hidden="true"></i><span>{{ tr('retryDefaults') }}</span>
                      </button>
                    </template>
                    <span v-else class="detection-placeholder">—</span>
                  </div>
                </div>
              </div>
              <div v-if="showPath" class="cli-path-panel">
                <div class="cli-path-row">
                  <input ref="cliPathInput" v-model="form.cliPath" type="text" :placeholder="defaultCliPlaceholder" autocapitalize="none" autocorrect="off" spellcheck="false" :aria-label="tr('cliPath')" @keydown.enter.prevent="canDetectCli && detect(0, true)">
                  <button type="button" class="btn btn-outline-secondary cli-verify" :disabled="busy || detectionTone === 'pending' || !canDetectCli" @click="detect(0, true)">
                    <span v-if="detectionTone === 'pending'" class="spinner-border spinner-border-sm me-1" aria-hidden="true"></span>{{ tr('verifyCliPath') }}
                  </button>
                </div>
                <small class="cli-path-hint">{{ tr('cliHint') }}</small>
              </div>
            </template>
            <template v-if="!db && direct">
              <div class="target-mode-row">
                <span class="target-mode-label">{{ tr('targetMode') }}</span>
                <div class="key-source-segment target-mode-segment" role="group" :aria-label="tr('targetMode')">
                  <button type="button" class="seg-btn" data-testid="gateway-target-fixed" :aria-pressed="!dynamicTarget" :disabled="busy" @click="setTargetMode('fixed')">{{ tr('targetFixed') }}</button>
                  <button type="button" class="seg-btn" data-testid="gateway-target-dynamic" :aria-pressed="dynamicTarget" :disabled="busy" @click="setTargetMode('dynamic')">{{ tr('targetDynamic') }}</button>
                </div>
              </div>
              <small v-if="dynamicTarget" class="field-note target-mode-hint">{{ tr('dynamicTargetHint') }}</small>
              <template v-if="dynamicTarget">
                <div class="dynamic-target-fields">
                  <div class="select-field">
                    <span>{{ tr('allowedTargets') }}</span>
                    <BootstrapSelect data-testid="gateway-target-scope" v-model="form.sshTargetScope" :options="targetScopeOptions" />
                  </div>
                  <label v-if="form.sshTargetScope === 'whitelist'">
                    <span>{{ tr('targetWhitelist') }}</span>
                    <textarea id="gateway-target-cidrs" v-model="form.sshTargetCidrsText" required rows="3" :placeholder="tr('targetWhitelistPlaceholder')" autocapitalize="none" autocorrect="off" spellcheck="false"></textarea>
                    <small class="field-note">{{ tr('targetWhitelistHint') }}</small>
                  </label>
                  <div v-else class="target-any-box" role="note">
                    <i class="bi bi-exclamation-triangle" aria-hidden="true"></i>
                    <div class="target-any-body">
                      <span>{{ tr('targetAnyWarning') }}</span>
                      <div class="form-check target-any-confirm">
                        <input id="gateway-any-target-confirm" v-model="form.anyTargetConfirmed" class="form-check-input" type="checkbox" :required="form.sshTargetScope === 'any'">
                        <label class="form-check-label" for="gateway-any-target-confirm">{{ tr('targetAnyConfirm') }}</label>
                      </div>
                    </div>
                  </div>
                </div>
              </template>
              <label v-else>
                <span>{{ tr('serverHost') }}</span>
                <input v-model.trim="form.targetHost" required type="text" autocapitalize="none" autocorrect="off" spellcheck="false" maxlength="253">
              </label>
              <div class="server-connection-row">
                <label>{{ tr(dynamicTarget ? 'defaultPort' : 'port') }}<input v-model.number="form.targetPort" required type="number" min="1" max="65535" @input="manualPort = true"></label>
                <label>{{ tr(dynamicTarget ? 'defaultUser' : 'serverUser') }}<input v-model="form.username" required type="text" autocapitalize="none" autocorrect="off" spellcheck="false"></label>
                <div class="select-field"><span>{{ tr('auth') }}</span><BootstrapSelect data-testid="gateway-auth" v-model="form.authType" @change="resetKeyFields" :options="authOptions"/></div>
              </div>
              <label v-if="form.authType === 'password'">{{ tr('password') }}
                <input v-model="form.password" :required="!editing" type="password" autocomplete="new-password">
              </label>
            </template>
            <template v-else>
              <div v-if="direct" class="pair target">
                <label>{{ tr(db ? 'dbHost' : 'serverHost') }}<input v-model.trim="form.targetHost" required type="text" autocapitalize="none" autocorrect="off" spellcheck="false" maxlength="253"></label>
                <label>{{ tr('port') }}<input v-model.number="form.targetPort" required type="number" min="1" max="65535" @input="manualPort = true"></label>
              </div>
              <small v-if="direct && db && manualPort && form.targetPort !== ports[form.type]" class="field-note">{{ tr('customPort') }}</small>
              <div class="pair align-items-start">
                <label>{{ tr(db ? 'dbUser' : 'serverUser') }}<input ref="usernameInput" v-model="form.username" :required="!db || !['redis', 'elasticsearch', 'mongodb'].includes(form.type)" type="text" autocapitalize="none" autocorrect="off" spellcheck="false"></label>
                <div v-if="!db" class="select-field"><span>{{ tr('auth') }}</span><BootstrapSelect data-testid="gateway-auth" v-model="form.authType" @change="resetKeyFields" :options="authOptions"/></div>
                <label v-if="db || form.authType === 'password'">{{ tr(db ? 'dbPassword' : 'password') }}
                  <input v-model="form.password" :required="!editing && !db && form.authType === 'password'" type="password" autocomplete="new-password">
                </label>
                <label v-if="db">{{ tr('defaultDb') }}<input v-model="form.database" type="text" autocapitalize="none" autocorrect="off" spellcheck="false"></label>
                <div v-if="db" class="tls-field">
                  <div class="form-check form-switch m-0">
                    <input id="gateway-db-tls" v-model="form.tls" class="form-check-input" type="checkbox">
                    <label class="form-check-label" for="gateway-db-tls">TLS</label>
                  </div>
                </div>
              </div>
            </template>
            <div v-if="serverKey" class="key-section">
              <div class="key-head">
                <label class="key-label" for="gateway-key-path">{{ tr('privateKey') }}</label>
                <div class="key-source-segment" role="group" :aria-label="tr('keySource')" :aria-describedby="legacyAuto ? 'gateway-key-source-required' : undefined">
                  <button type="button" class="seg-btn" :aria-pressed="form.keySource === 'local'" :disabled="busy" @click="setKeySource('local')">{{ tr('keyLocal') }}</button>
                  <button type="button" class="seg-btn" :aria-pressed="form.keySource === 'jumper'" :disabled="busy" @click="setKeySource('jumper')">{{ tr('keyJumper') }}</button>
                </div>
              </div>
              <div class="key-row" :class="{ 'is-jumper': form.keySource === 'jumper' }">
                <SSHKeyPathField id="gateway-key-path" v-model="form.keyPath" :browse="form.keySource !== 'jumper'" :browse-label="tr('browseLocal')" input-class="" required @invalid.capture.prevent="validKeyPath" :described-by="keyLine ? 'gateway-key-status' : undefined" :invalid="keyLine?.tone === 'error'" />
                <input v-if="form.keySource !== 'jumper'" v-model="form.password" class="key-passphrase" type="password" autocomplete="new-password" :placeholder="tr('keyPassphraseOptional')" :aria-label="tr('keyPassphraseOptional')">
                <button type="button" class="btn btn-outline-secondary key-verify" :disabled="busy || testing || checking || !kind" @click="checkKey">
                  <span v-if="checking" class="spinner-border spinner-border-sm me-1" aria-hidden="true"></span>{{ tr('keyVerify') }}
                </button>
              </div>
              <div v-if="keyLine" id="gateway-key-status" class="key-status" :class="'is-' + keyLine.tone" role="status" aria-live="polite">
                <span v-if="keyLine.tone === 'pending'" class="spinner-border spinner-border-sm key-spinner" aria-hidden="true"></span>
                <span v-else class="key-status-icon" aria-hidden="true">{{ keyLine.icon }}</span>
                <span>{{ keyLine.text }}</span>
              </div>
              <small v-else-if="legacyAuto" id="gateway-key-source-required" class="key-auto-hint" role="status">{{ tr('keySourceRequired') }}</small>
              <small v-else class="key-source-hint">{{ form.keySource === 'jumper' ? keyJumperHint : tr('keyLocalSourceHint') }}</small>
            </div>
            <div class="select-field">
              <span>{{ tr('policy') }}</span>
              <BootstrapSelect v-model="form.policyId" required :placeholder="tr('selectPolicy')" :options="policies.map(p=>({value:p.id,label:policyName(p)}))"/>
              <small v-if="db && policy">{{ policy.enabledGroups?.length ? policy.enabledGroups.map(g => tr('group_' + g)).join(' · ') : policy.rules?.join(' · ') }}</small>
            </div>
            <button v-if="!policies.length" type="button" class="link" @click="emit('policy')">{{ tr('new') }} · {{ tr('policy') }}</button>
            <details class="advanced"><summary>{{ tr('advanced') }}</summary>
              <div class="pair">
                <label>{{ tr('timeout') }}<input v-model.number="form.timeoutSeconds" required type="number" min="1" max="600"></label>
                <label v-if="db">{{ tr('maxRows') }}<input v-model.number="form.maxRows" required type="number" min="1" max="10000"></label>
              </div>
              <div v-if="!db" class="form-check form-switch mt-2">
                <input id="gateway-bypass-host" v-model="form.bypassHostVerification" class="form-check-input" type="checkbox">
                <label class="form-check-label" for="gateway-bypass-host">{{ t('app.modals.jumper.bypassHostCheck') }}</label>
              </div>
            </details>
            <div v-if="detail && detailText" class="message-detail" tabindex="0">{{ detailText }}</div>
          </template>
        </div>
      </div>
      <div class="tunnel-dialog-footer">
        <button type="button" class="btn btn-outline-primary btn-sm" :disabled="!kind || blocked || busy || testing || checking" @click="validKeyPath() && $event.currentTarget.form.reportValidity() && validSelections() && test()"><span class="test-label"><span aria-hidden="true">{{ tr('test') }}</span><span aria-hidden="true">{{ tr('checking') }}</span><span class="visible-label">{{ tr(testing ? 'checking' : 'test') }}</span></span></button>
        <div class="footer-status" role="status" aria-live="polite">
          <button v-if="errorText" type="button" class="link status-text" :class="{'is-success': testSucceeded, 'is-error': testFailed}" @click="openDetail('test')">{{ errorText }}</button>
          <small v-else-if="creatingDb && !testing && !busy">{{ tr('notTested') }}</small>
        </div>
        <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="emit('close')">{{ tr('cancel') }}</button>
        <button class="btn btn-primary btn-sm" :disabled="!kind || busy || testing || checking || legacyAuto">{{ tr('save') }}</button>
      </div>
    </form>
    <div v-if="testDialogOpen" class="target-test-overlay" role="dialog" aria-modal="true" aria-labelledby="gateway-target-test-title" @keydown.esc.stop="closeTestDialog">
      <div class="dialog-card compact-dialog target-test-dialog">
        <form novalidate @submit.prevent="startDynamicTest">
          <div class="dialog-head target-test-head">
            <h3 id="gateway-target-test-title" class="dialog-title">{{ tr('test') }}</h3>
            <span class="connection-kind-tag">{{ form.name || tr('newConnection') }} · {{ tr('targetDynamic') }}</span>
          </div>
          <div class="dialog-body target-test-body">
            <label class="target-test-field">
              <span>{{ tr('testTarget') }}</span>
              <input ref="testTargetInput" id="gateway-test-target" v-model.trim="testTargetHost" class="form-control form-control-sm" type="text" required :placeholder="tr('testTargetPlaceholder')" autocapitalize="none" autocorrect="off" spellcheck="false" :disabled="testing">
            </label>
            <dl class="target-test-summary">
              <div><dt>{{ tr('jumper') }}</dt><dd>{{ testJumpers }}</dd></div>
              <div><dt>{{ tr('username') }}</dt><dd>{{ form.username || '—' }}</dd></div>
              <div><dt>{{ tr('port') }}</dt><dd>{{ form.targetPort || '—' }}</dd></div>
              <div><dt>{{ tr('auth') }}</dt><dd>{{ testAuthLabel }}</dd></div>
            </dl>
            <p class="target-test-hint">{{ tr('testTargetHint') }}</p>
            <div v-if="testTargetError" class="target-test-error" role="alert">{{ testTargetError }}</div>
          </div>
          <div class="target-test-footer">
            <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="testing" @click="closeTestDialog">{{ tr('cancel') }}</button>
            <button type="submit" class="btn btn-primary btn-sm" data-testid="gateway-start-test" :disabled="testing || busy">
              <span v-if="testing" class="spinner-border spinner-border-sm me-1" aria-hidden="true"></span>{{ tr(testing ? 'testingConnection' : 'startTest') }}
            </button>
          </div>
        </form>
      </div>
    </div>
  </div>
</template>

<style scoped>
.connection { box-sizing:border-box; width:min(650px,calc(100vw - 32px)); height:auto; max-height:min(680px,calc(100vh - 32px)); max-height:min(680px,calc(100dvh - 32px)); display:flex; flex-direction:column; overflow:hidden; padding:0; animation:none; transition:none; }
.connection-scroll { flex:1 1 auto; min-height:0; overflow-y:auto; overflow-x:hidden; scrollbar-gutter:stable; display:flex; flex-direction:column; }
.connection-head { display:flex; align-items:center; justify-content:space-between; gap:12px; padding:14px 18px 12px; }
.connection-head .dialog-title { margin:0; font-size:15px; font-weight:700; line-height:1.35; }
.connection-kind-tag { display:inline-flex; align-items:center; gap:6px; color:var(--lt-muted); font-size:13px; line-height:1.2; white-space:nowrap; }
.connection-kind-tag .bi { font-size:15px; }
.connection-kinds { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:12px; padding:12px 18px; }
.body { padding:12px 18px 14px; display:grid; gap:12px; min-height:0; min-width:0; align-content:start; grid-auto-rows:max-content; font-size:13px; grid-template-columns:minmax(0,1fr); }
.body.new-db { padding-top:4px; }
.body.manual-db { row-gap:10px; }
.body > * { min-width:0; overflow-wrap:anywhere; }
.connection .tunnel-dialog-footer { flex:none; display:grid; grid-template-columns:auto minmax(0,1fr) auto auto; align-items:center; gap:8px; padding:12px 18px; border-top:1px solid var(--lt-border); background:var(--lt-surface); }
.footer-status { display:flex; align-items:center; min-height:32px; min-width:0; }
.status-text { font-size:12px; line-height:16px; height:32px; overflow:hidden; overflow-wrap:anywhere; min-width:0; width:100%; display:-webkit-box; -webkit-line-clamp:2; -webkit-box-orient:vertical; }
.footer-status .status-text { height:auto; max-height:32px; }
.status-text.is-success { color:var(--lt-positive-ink); }
.status-text.is-error { color:var(--lt-danger-ink); }
.message-detail { white-space:pre-wrap; overflow-wrap:anywhere; border:1px solid var(--lt-border); padding:8px; }
.common-fields { align-items:start; }
.extra-hop { grid-column:1/-1; order:1; }
.detection-col { display:grid; gap:4px; min-width:0; }
.detection-head { display:flex; align-items:center; justify-content:space-between; gap:8px; min-width:0; }
.detection-label { font-size:13px; font-weight:600; color:var(--lt-ink); }
.detection-toggle { font-size:12px; font-weight:500; white-space:nowrap; }
.detection-bar { display:flex; align-items:center; gap:6px; height:32px; min-width:0; padding:0 10px; border:1px solid var(--lt-border); border-radius:5px; background:var(--lt-surface-soft); font-size:12px; color:var(--lt-muted); }
.detection-bar.is-ok .detection-icon,.detection-bar.is-ok .detection-text { color:var(--lt-positive-ink); }
.detection-bar.is-warning .detection-icon,.detection-bar.is-warning .detection-text { color:var(--lt-warning-ink); }
.detection-bar.is-error .detection-icon,.detection-bar.is-error .detection-text { color:var(--lt-danger-ink); }
.detection-icon { flex:none; font-size:13px; line-height:1; }
.detection-spinner { flex:none; width:12px; height:12px; border-width:2px; }
.detection-text { flex:1 1 auto; min-width:0; padding:0; border:0; background:none; color:inherit; font-size:12px; line-height:1.2; text-align:left; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; cursor:pointer; }
.detection-placeholder { color:var(--lt-muted); }
.detection-retry { flex:none; display:inline-flex; align-items:center; gap:3px; padding:2px 4px; border:0; border-radius:4px; background:none; color:var(--lt-muted); font-size:12px; line-height:1; white-space:nowrap; cursor:pointer; }
.detection-retry:hover:not(:disabled) { color:var(--bs-primary); background:var(--lt-surface); }
.cli-path-panel { display:grid; gap:4px; min-width:0; }
.cli-path-row { display:flex; align-items:center; gap:8px; min-width:0; }
.cli-path-row input { flex:1 1 auto; min-width:0; }
.cli-verify { flex:none; height:32px; padding:0 12px; font-size:13px; white-space:nowrap; color:var(--bs-primary); border-color:var(--lt-border); background:var(--lt-surface); }
.cli-verify:hover:not(:disabled) { color:var(--bs-primary); border-color:var(--bs-primary); background:var(--lt-brand-soft-hover); }
.cli-path-hint { margin:0; }
.tls-field { display:flex; align-items:center; height:32px; align-self:end; }
.tls-field .form-check { display:inline-flex; align-items:center; gap:8px; min-height:0; }
.tls-field .form-check-input { margin-top:0; cursor:pointer; }
.tls-field .form-check-label { cursor:pointer; font-weight:500; }
.test-label { display:grid; }
.test-label > span { grid-area:1/1; visibility:hidden; }
.test-label > .visible-label { visibility:visible; }
@media(max-width:570px) { .connection .tunnel-dialog-footer { grid-template-columns:auto 1fr auto auto; } .footer-status { grid-column:1/-1; grid-row:1; } .tunnel-dialog-footer > button:first-child { grid-row:2; } .tunnel-dialog-footer > button:nth-last-child(2) { grid-column:3; } }
@media(max-height:560px),(max-width:540px) { .connection-kinds .choice small { display:none; } }
.pair { display:grid; grid-template-columns:repeat(2,minmax(0,1fr)); gap:12px; }
.target { grid-template-columns:minmax(0,1fr) 100px; }
.target-mode-row { display:flex; align-items:center; justify-content:space-between; gap:12px; min-width:0; }
.target-mode-label { font-size:13px; font-weight:600; color:var(--lt-ink); }
.target-mode-hint { margin-top:-6px; }
.dynamic-target-fields { display:grid; gap:10px; min-width:0; }
.body textarea { border:1px solid var(--lt-border); background:var(--lt-surface); color:var(--lt-ink); padding:6px 10px; border-radius:5px; min-width:0; width:100%; min-height:64px; font-size:13px; font-weight:400; resize:vertical; }
.body textarea::placeholder { color:var(--lt-muted); opacity:.85; }
.target-any-box { display:flex; align-items:flex-start; gap:8px; padding:8px 10px; border:1px solid var(--lt-warning-border); border-radius:5px; background:var(--lt-warning-bg); color:var(--lt-warning-ink); font-size:12px; line-height:1.5; }
.target-any-box > .bi { flex:none; margin-top:2px; font-size:13px; line-height:1; }
.target-any-body { display:grid; gap:4px; min-width:0; }
.target-any-confirm { display:flex; align-items:center; gap:6px; min-height:0; margin:0; }
.target-any-confirm .form-check-input { flex:none; margin-top:0; cursor:pointer; }
.target-any-confirm .form-check-label { font-size:12px; color:var(--lt-ink); cursor:pointer; }
.server-connection-row { display:grid; grid-template-columns:minmax(0,.8fr) minmax(0,1fr) minmax(0,1fr); gap:10px; align-items:end; }
.hop { display:flex; gap:6px; align-items:end; }
.hop label,.hop .select-field { flex:1; min-width:0; }
.tunnel-binding { min-width:0; font-size:13px; display:grid; gap:4px; }
.tunnel-binding-label { font-size:13px; font-weight:600; color:var(--lt-ink); }
.tunnel-binding-value { display:flex; align-items:center; height:32px; min-width:0; padding:0 10px; border:1px solid var(--lt-border); border-radius:5px; background:var(--lt-surface-soft); color:var(--lt-muted); font-size:13px; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.source-head { display:flex; align-items:center; gap:12px; flex-wrap:wrap; min-width:0; }
.source-label { font-size:13px; font-weight:600; color:var(--lt-ink); }
.name-hint { display:inline; margin-left:8px; font-size:11px; }
.tunnel-route-summary { display:flex; align-items:baseline; gap:8px; margin-top:-5px; padding:6px 10px; border-radius:4px; background:var(--lt-surface-soft); color:var(--lt-muted); font-size:12px; line-height:1.4; min-width:0; }
.route-summary-label { flex:none; color:var(--lt-muted); font-weight:600; }
.route-summary-value { min-width:0; color:var(--lt-ink); overflow-wrap:anywhere; }
.body label:not(.form-check-label),.body .select-field { display:grid; gap:4px; min-width:0; font-size:13px; font-weight:600; color:var(--lt-ink); }
.body .form-check-label { display:inline-block; font-size:13px; font-weight:400; color:var(--lt-ink); }
.body input:not([type=checkbox]):not([type=radio]),.body select,.choice,.hop-icon-btn { border:1px solid var(--lt-border); background:var(--lt-surface); color:var(--lt-ink); padding:4px 10px; border-radius:5px; min-width:0; height:32px; min-height:32px; font-size:13px; font-weight:400; }
.body input:not([type=checkbox]):not([type=radio]),.body select,.choice { width:100%; }
.body input::placeholder { color:var(--lt-muted); opacity:.85; }
.body :deep(.ssh-key-path .ssh-key-input) { border:1px solid var(--lt-border); background:var(--lt-surface); color:var(--lt-ink); padding:4px 10px; border-radius:5px; min-width:0; height:32px; min-height:32px; font-size:13px; font-weight:400; width:100%; }
.body :deep(.ssh-key-path .ssh-key-input::placeholder) { color:var(--lt-muted); opacity:.85; }
.hop-icon-btn { width:32px; padding:0; }
.choice { text-align:left; font-weight:600; padding:8px 10px; height:auto; }
.choice[aria-pressed=true] { border-color:var(--bs-primary); color:var(--bs-primary); background:var(--lt-brand-soft); }
.choice small { font-weight:400; margin-top:2px; }
.key-section { display:grid; gap:8px; min-width:0; }
.key-head { display:flex; align-items:center; justify-content:space-between; gap:12px; flex-wrap:wrap; min-width:0; }
.body label.key-label { display:block; margin:0; font-size:13px; font-weight:600; color:var(--lt-ink); }
.key-source-segment { display:inline-flex; flex:none; }
.seg-btn { height:28px; padding:0 10px; border:1px solid var(--lt-border); background:var(--lt-surface); color:var(--lt-muted); font-size:12px; line-height:1; white-space:nowrap; cursor:pointer; }
.seg-btn:first-child { border-radius:5px 0 0 5px; }
.seg-btn:last-child { border-radius:0 5px 5px 0; margin-left:-1px; }
.seg-btn[aria-pressed=true] { position:relative; z-index:1; border-color:var(--bs-primary); background:var(--lt-brand-soft); color:var(--bs-primary); font-weight:600; }
.seg-btn:focus-visible { position:relative; z-index:2; outline:2px solid var(--lt-accent-ink); outline-offset:1px; }
.seg-btn:disabled { opacity:.55; cursor:default; }
.key-row { display:flex; align-items:center; gap:8px; min-width:0; flex-wrap:wrap; }
.key-row .ssh-key-path { flex:1 1 180px; min-width:0; }
.key-row .key-passphrase { flex:0 0 150px; width:150px; min-width:0; }
.key-row .key-verify { flex:none; height:32px; padding:0 12px; font-size:13px; white-space:nowrap; color:var(--bs-primary); border-color:var(--lt-border); background:var(--lt-surface); }
.key-row .key-verify:hover:not(:disabled) { color:var(--bs-primary); border-color:var(--bs-primary); background:var(--lt-brand-soft-hover); }
.key-row.is-jumper .ssh-key-path { flex:1 1 0; }
.key-source-hint,.key-auto-hint { display:block; margin:0; font-size:12px; line-height:18px; min-height:18px; color:var(--lt-muted); font-weight:400; }
.key-auto-hint { color:var(--lt-warning-ink); }
.key-status { display:flex; align-items:flex-start; gap:5px; font-size:12px; line-height:18px; min-height:18px; color:var(--lt-muted); overflow-wrap:anywhere; }
.key-status.is-ok { color:var(--lt-positive-ink); }
.key-status.is-warning { color:var(--lt-warning-ink); }
.key-status.is-error { color:var(--lt-danger-ink); }
.key-status-icon { flex:none; font-weight:700; line-height:18px; }
.key-spinner { flex:none; width:12px; height:12px; margin-top:3px; border-width:2px; }
small { display:block; color:var(--lt-muted); font-weight:400; font-size:12px; }
summary,.link { color:var(--bs-primary); cursor:pointer; }
.link { background:none; padding:0; border:0; text-align:left; }
button:disabled { opacity:.55; }
details[open] summary { margin-bottom:6px; }
details.advanced summary { font-size:13px; font-weight:500; }
@media(max-width:600px){.server-connection-row{grid-template-columns:repeat(2,minmax(0,1fr))}}
@media(max-width:540px){.pair:not(.target),.server-connection-row{grid-template-columns:1fr}}
.target-test-overlay { position:fixed; inset:0; z-index:1100; display:grid; place-items:center; padding:16px; background:var(--lt-overlay-bg); }
.target-test-dialog { width:min(440px,calc(100vw - 32px)); max-height:calc(100vh - 32px); padding:0; overflow:hidden; animation:none; transition:none; }
.target-test-dialog form { display:flex; flex-direction:column; min-height:0; }
.target-test-head { display:flex; align-items:baseline; justify-content:space-between; gap:12px; }
.target-test-head .connection-kind-tag { min-width:0; font-size:12px; overflow:hidden; text-overflow:ellipsis; }
.target-test-body { display:grid; gap:10px; }
.target-test-field { display:grid; gap:4px; font-size:13px; font-weight:600; color:var(--lt-ink); }
.target-test-field input { width:100%; }
.target-test-summary { display:grid; gap:4px; margin:0; padding:8px 10px; border:1px solid var(--lt-border); border-radius:5px; background:var(--lt-surface-soft); font-size:12px; }
.target-test-summary > div { display:grid; grid-template-columns:72px minmax(0,1fr); gap:8px; }
.target-test-summary dt { color:var(--lt-muted); font-weight:400; }
.target-test-summary dd { margin:0; color:var(--lt-ink); overflow-wrap:anywhere; }
.target-test-hint { margin:0; font-size:12px; line-height:1.5; color:var(--lt-muted); }
.target-test-error { padding:7px 9px; border:1px solid var(--lt-danger-border); border-radius:5px; background:var(--lt-danger-bg); color:var(--lt-danger-ink); font-size:12px; line-height:1.45; overflow-wrap:anywhere; }
.target-test-footer { display:flex; justify-content:flex-end; gap:8px; padding:12px 16px; border-top:1px solid var(--lt-border); background:var(--lt-surface); }
</style>
