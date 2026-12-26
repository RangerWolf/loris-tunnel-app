<script setup>
import BootstrapSelect from '../common/BootstrapSelect.vue'
import AgentAccessFields from '../gateway/AgentAccessFields.vue'
import ServerKeyFields from '../gateway/ServerKeyFields.vue'
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as backend from '../../../wailsjs/go/main/App'
import {
  agentFormFromResource,
  batchAgentCandidates,
  batchCanAddHop,
  batchCanAddServer,
  batchChainLabel,
  batchChainLocked,
  batchHasServerRow,
  batchLocalAgentInput,
  batchLocalPrecheckInput,
  batchRowSignature,
  batchServerInput,
  buildBatchAgentInput,
  buildBatchLocalTunnelPayload,
  defaultBatchLocalRow,
  defaultBatchServerRow,
  newAgentFormForTunnel,
  validateBatchLocalRow,
  validateBatchServerRow,
} from '../../utils/gateway-batch'
import { databaseCredentialContext, draftSignature, serverCredentialContext, serverJumperRefs, validateAgentForm } from '../../utils/gateway-agent-draft'
import { formatGatewayDiagnostic } from '../../utils/gateway-error'
import { gatewayPolicyName, resourceAgentState } from '../../utils/gateway-resources'
import { inferDatabaseEngine } from '../../utils/gateway-tunnel'

const props = defineProps({
  show: { type: Boolean, default: false },
  mode: { type: String, default: 'add' },
  jumperId: { type: Number, default: 0 },
  jumpers: { type: Array, default: () => [] },
  tunnels: { type: Array, default: () => [] },
  gatewayState: { type: Object, default: null },
})

const emit = defineEmits(['close', 'changed'])
const { t } = useI18n()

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

const policies = computed(() => props.gatewayState?.policies || [])
const resources = computed(() => props.gatewayState?.resources || [])
const sqlPolicies = computed(() => policies.value.filter((policy) => policy?.type === 'sql'))
const sshPolicies = computed(() => policies.value.filter((policy) => policy?.type === 'ssh'))

function defaultSqlPolicyId() {
  return (sqlPolicies.value.find((policy) => policy.mode === 'readonly') ||
    sqlPolicies.value.find((policy) => policy.mode === 'allowlist'))?.id || ''
}

function defaultSshPolicyId() {
  return (sshPolicies.value.find((policy) => policy.mode === 'readonly') ||
    sshPolicies.value.find((policy) => policy.mode === 'allowlist'))?.id || ''
}

function jumperName(id) {
  const jumper = (props.jumpers || []).find((item) => Number(item?.id) === Number(id))
  return jumper?.name || `#${id}`
}

function jumperOptions(excludeIds = []) {
  const excluded = new Set((excludeIds || []).map(Number))
  return (props.jumpers || [])
    .filter((jumper) => !excluded.has(Number(jumper.id)))
    .map((jumper) => ({
      value: jumper.id,
      label: jumper.name,
      description: `${jumper.user || ''}@${jumper.host || ''}:${jumper.port || ''}`,
      searchText: `${jumper.name || ''} ${jumper.user || ''} ${jumper.host || ''} ${jumper.port || ''}`,
    }))
}

/* ------------------------------------------------------------------ */
/* Batch add                                                           */
/* ------------------------------------------------------------------ */

const addState = reactive({
  chain: [],
  rows: [],
  saved: [],
  busy: false,
  testingAll: false,
  error: '',
})
const nextHopId = ref('')
const expandedRowKey = ref('')
let rowKeySeq = 0

function nextRowKey() {
  rowKeySeq += 1
  return `batch-row-${rowKeySeq}`
}

const chainLocked = computed(() => batchChainLocked(addState.rows))
const hasServerRow = computed(() => batchHasServerRow(addState.rows))
const availableHopOptions = computed(() => jumperOptions(addState.chain))
const canAddHop = computed(() => batchCanAddHop(addState.rows, availableHopOptions.value.length))
const canAddServer = computed(() => batchCanAddServer(addState.chain, addState.rows))
const chainHint = computed(() => {
  if (chainLocked.value) return t('app.batchAdd.chainLocked')
  if (addState.chain.length > 1) return t('app.modals.tunnel.serverJumperHint')
  if (hasServerRow.value && availableHopOptions.value.length > 0) return t('app.batchAdd.chainLockedByServer')
  if (!availableHopOptions.value.length && (props.jumpers || []).length === 0) return t('app.modals.tunnel.noJumpersHint')
  return t('app.batchAdd.chainHint')
})

function resetAddState() {
  const id = Number(props.jumperId)
  const valid = Number.isSafeInteger(id) && id > 0 && (props.jumpers || []).some((jumper) => Number(jumper.id) === id)
  addState.chain = valid ? [id] : (props.jumpers?.[0]?.id ? [props.jumpers[0].id] : [])
  addState.rows = []
  addState.saved = []
  addState.busy = false
  addState.testingAll = false
  addState.error = ''
  nextHopId.value = ''
  expandedRowKey.value = ''
  const row = createLocalRow()
  addState.rows.push(row)
  expandedRowKey.value = row.key
}

function createLocalRow() {
  const row = defaultBatchLocalRow(nextRowKey())
  row.agent.policyId = defaultSqlPolicyId()
  row.agent.type = inferDatabaseEngine({ name: row.name, remotePort: row.remotePort })
  return row
}

function createServerRow() {
  const row = defaultBatchServerRow(nextRowKey(), defaultSshPolicyId())
  return row
}

function addLocalRow() {
  if (addState.busy) return
  const row = createLocalRow()
  addState.rows.push(row)
  expandedRowKey.value = row.key
}

function addServerRow() {
  if (addState.busy || !canAddServer.value) return
  const row = createServerRow()
  addState.rows.push(row)
  expandedRowKey.value = row.key
}

function copyRow(row) {
  if (addState.busy) return
  const copy = JSON.parse(JSON.stringify(row))
  copy.key = nextRowKey()
  copy.name = ''
  copy.test = { status: 'idle', message: '' }
  copy.error = ''
  copy.expanded = false
  copy.tunnelSavedId = 0
  copy.savedTunnelName = ''
  copy.savedResourceId = ''
  copy.resourceSaved = false
  copy.prechecked = false
  copy.token = ''
  copy.tokenSignature = ''
  copy.savedId = ''
  if (copy.kind === 'local') {
    copy.agent.password = ''
    copy.cliState = { status: 'idle', version: '', message: '' }
  } else {
    copy.server.password = ''
    copy.server.passphrase = ''
    copy.server.anyTargetConfirmed = false
    copy.keyCheck = null
    copy.keyChecking = false
  }
  addState.rows.push(copy)
  expandedRowKey.value = copy.key
}

function removeRow(row) {
  if (addState.busy) return
  const index = addState.rows.findIndex((item) => item.key === row.key)
  if (index < 0) return
  addState.rows.splice(index, 1)
  if (expandedRowKey.value === row.key) {
    expandedRowKey.value = addState.rows[Math.min(index, addState.rows.length - 1)]?.key || ''
  }
}

function toggleRow(row) {
  expandedRowKey.value = expandedRowKey.value === row.key ? '' : row.key
}

function clearRowVerification(row) {
  row.test = { status: 'idle', message: '' }
  row.error = ''
  row.prechecked = false
  row.token = ''
  row.tokenSignature = ''
}

function clearRowKeyCheck(row) {
  if (!row) return
  row.keyCheckSeq = (row.keyCheckSeq || 0) + 1
  row.keyCheck = null
  row.keyChecking = false
}

async function checkRowKey(row) {
  if (!row || row.kind !== 'server' || row.keyChecking || addState.busy) return
  const input = batchServerInput(row, addState.chain, props.jumpers)
  if (!input.keyPath) {
    row.keyCheck = { status: 'KEY_EMPTY' }
    return
  }
  if (input.jumperIds?.length !== 1) {
    row.keyCheck = { status: t('app.modals.tunnel.serverJumperRequired') }
    return
  }
  const jumper = (props.jumpers || []).find((item) => Number(item?.id) === Number(input.jumperIds[0]))
  if (!jumper || jumper.needsCredentials) {
    row.keyCheck = { status: t('app.batchAdd.jumperUnavailable') }
    return
  }
  const ticket = (row.keyCheckSeq || 0) + 1
  row.keyCheckSeq = ticket
  row.keyChecking = true
  row.keyCheck = { pending: true }
  try {
    const reply = await backend.CheckGatewaySSHKey(input)
    if (row.keyCheckSeq !== ticket) return
    row.keyCheck = reply ?? { status: 'CONNECTION_FAILED' }
  } catch (err) {
    if (row.keyCheckSeq !== ticket) return
    row.keyCheck = { status: formatError(err) }
  } finally {
    if (row.keyCheckSeq === ticket) row.keyChecking = false
  }
}

function onPickHop(id) {
  if (addState.busy) return
  const value = Number(id)
  nextHopId.value = ''
  if (!Number.isSafeInteger(value) || value <= 0) return
  if (addState.chain.includes(value)) return
  if (hasServerRow.value || chainLocked.value) return
  addState.chain = [...addState.chain, value]
}

function removeHop(index) {
  if (addState.busy || chainLocked.value) return
  if (addState.chain.length <= 1) return
  const next = [...addState.chain]
  next.splice(index, 1)
  addState.chain = next
}

function rowTypeLabel(row) {
  if (row.kind === 'server') return t('app.modals.tunnel.serverMode')
  const engine = row.agent?.type || inferDatabaseEngine({ name: row.name, remotePort: row.remotePort })
  return engine ? `${t('app.batchAdd.typeLocal')} · ${engine}` : t('app.batchAdd.typeLocal')
}

function rowTargetText(row) {
  if (row.kind === 'server') {
    const server = row.server || {}
    if (server.targetMode === 'dynamic') {
      const scope = server.targetScope === 'any'
        ? t('app.modals.tunnel.targetScopeAny')
        : (String(server.targetCidrsText || '').trim() ? String(server.targetCidrsText).trim().replace(/\s+/g, ', ') : t('app.modals.tunnel.targetScopeWhitelist'))
      return `${t('app.modals.tunnel.targetDynamic')} · ${scope}`
    }
    return server.targetHost ? `${server.targetHost}:${server.targetPort || 22}` : '—'
  }
  return row.remoteHost ? `${row.remoteHost}:${row.remotePort || ''}` : '—'
}

function rowPortText(row) {
  if (row.kind === 'server') return row.server?.targetPort || '—'
  return row.localPort || '—'
}

function rowAccountText(row) {
  if (row.kind === 'server') return row.server?.username || '—'
  return row.agent?.enabled ? (row.agent.username || '—') : '—'
}

function rowStatus(row) {
  if (row.saving) return { key: 'saving', label: t('app.batchAdd.statusSaving'), dot: 'busy' }
  if (row.test.status === 'testing') return { key: 'testing', label: t('app.batchAdd.statusTesting'), dot: 'busy' }
  if (row.error || row.test.status === 'error') return { key: 'error', label: t('app.batchAdd.statusError'), dot: 'error' }
  if (row.tunnelSavedId && row.kind === 'local') return { key: 'partial', label: t('app.batchAdd.statusPartial'), dot: 'busy' }
  if (row.test.status === 'success') return { key: 'tested', label: t('app.batchAdd.statusTested'), dot: 'running' }
  return { key: 'draft', label: t('app.batchAdd.statusDraft'), dot: 'stopped' }
}

const canSaveAvailable = computed(() =>
  !addState.busy && !addState.testingAll && !addState.rows.some((row) => row.test.status === 'testing') && addState.rows.some((row) => !row.saving && !(row.kind === 'local' && row.resourceSaved)))

function validationForRow(row) {
  const context = {
    chain: addState.chain,
    jumpers: props.jumpers,
    tunnels: props.tunnels,
    resources: resources.value,
    rows: addState.rows,
    ignoreTunnelId: row.tunnelSavedId || 0,
    t,
    nameLimit: 20,
    nameUnits: (text) => String(text || '').length,
  }
  if (row.kind === 'server') return validateBatchServerRow(row, context)
  return validateBatchLocalRow(row, context)
}

async function detectRowCli(row) {
  if (row.kind !== 'local' || row.cliState?.status === 'checking') return
  const type = row.agent?.type || inferDatabaseEngine({ name: row.name, remotePort: row.remotePort })
  if (!type) {
    row.cliState = { status: 'error', version: '', message: t('app.modals.tunnel.agentTypeRequired') }
    return
  }
  const chain = addState.chain.map(Number).filter((id) => id > 0)
  row.cliState = { status: 'checking', version: '', message: '' }
  const operation = row.cliState
  const isCurrent = () => props.show && addState.rows.includes(row) && row.cliState === operation
  try {
    const report = await backend.DetectGatewayCLI({
      type,
      cliPath: String(row.agent?.cliPath || '').trim(),
      tunnelId: 0,
      targetPort: Number(row.remotePort) || 0,
      jumperIds: chain,
      jumperRefs: serverJumperRefs(chain, props.jumpers),
      force: false,
    })
    if (!isCurrent()) return
    if (report?.status === 'cliFound') {
      row.cliState = { status: 'ready', version: report.version || '', message: '' }
    } else if (report?.status === 'cliNotInstalled') {
      row.cliState = { status: 'missing', version: '', message: t('gateway.cliNotInstalled') }
    } else {
      row.cliState = { status: 'error', version: '', message: report?.status ? t('gateway.' + report.status) : t('gateway.cliConnectionFailed') }
    }
  } catch (err) {
    if (!isCurrent()) return
    row.cliState = { status: 'error', version: '', message: formatError(err) }
  }
}

async function testRow(row) {
  if (!props.show || !addState.rows.includes(row) || row.saving || row.test.status === 'testing' || addState.busy) return false
  const validation = validationForRow(row)
  if (validation) {
    row.error = validation
    row.test = { status: 'error', message: validation }
    return false
  }
  clearRowVerification(row)
  const signature = batchRowSignature(row, addState.chain, props.jumpers)
  row.test = { status: 'testing', message: t('app.batchAdd.statusTesting') }
  const operation = row.test
  const isCurrent = () => props.show && addState.rows.includes(row) && row.test === operation &&
    signature === batchRowSignature(row, addState.chain, props.jumpers)
  try {
    if (row.kind === 'server') {
      const input = batchServerInput(row, addState.chain, props.jumpers)
      if (input.sshTargetMode === 'dynamic' && !input.testTargetHost) throw new Error('TARGET_HOST_REQUIRED')
      const result = await backend.TestGatewayConnectionDraft(input)
      if (!isCurrent()) return false
      row.token = result?.verificationToken || ''
      row.tokenSignature = draftSignature(input)
    } else {
      const payload = buildBatchLocalTunnelPayload(row, addState.chain)
      const precheck = row.agent?.enabled ? batchLocalPrecheckInput(row, addState.chain, {
        resources: resources.value,
        jumpers: props.jumpers,
      }) : null
      await backend.TestTunnelConnection(payload, null)
      if (!isCurrent()) return false
      if (precheck) {
        await backend.TestGatewayConnectionDraft(precheck)
        if (!isCurrent()) return false
        row.prechecked = true
      }
    }
    row.test = { status: 'success', message: t(row.prechecked ? 'app.batchAdd.testPassedWithAgent' : 'app.batchAdd.testPassed') }
    return true
  } catch (err) {
    if (!isCurrent()) return false
    const message = formatError(err)
    row.error = message
    row.test = { status: 'error', message }
    return false
  }
}

async function testAllRows() {
  if (addState.testingAll || addState.busy) return
  addState.testingAll = true
  const queue = addState.rows.filter((row) => !row.saving)
  let index = 0
  const worker = async () => {
    while (index < queue.length) {
      const row = queue[index]
      index += 1
      await testRow(row)
    }
  }
  try {
    await Promise.all([worker(), worker()])
  } finally {
    addState.testingAll = false
  }
}

function markRowSaved(row) {
  const index = addState.rows.findIndex((item) => item.key === row.key)
  if (index >= 0) addState.rows.splice(index, 1)
  addState.saved.push({
    key: row.key,
    name: String(row.name || '').trim(),
    kind: row.kind,
    typeLabel: rowTypeLabel(row),
    target: rowTargetText(row),
  })
  if (expandedRowKey.value === row.key) {
    expandedRowKey.value = addState.rows[Math.min(index, addState.rows.length - 1)]?.key || ''
  }
  emit('changed')
}

async function saveRow(row) {
  if (row.saving) return false
  const validation = validationForRow(row)
  if (validation) {
    row.error = validation
    row.test = { status: 'error', message: validation }
    return false
  }
  row.error = ''
  row.saving = true
  try {
    if (row.kind === 'server') {
      const input = batchServerInput(row, addState.chain, props.jumpers)
      if (row.token && row.tokenSignature === draftSignature(input)) {
        input.verificationToken = row.token
        // Tokens are single use; clear before the request so a retry tests again.
        row.token = ''
        row.tokenSignature = ''
      }
      await backend.SaveGatewayResource(input)
      row.savedId = 'saved'
      markRowSaved(row)
      return true
    }
    const agentInput = row.agent?.enabled ? batchLocalAgentInput(row, row.tunnelSavedId, addState.chain, {
      tunnels: props.tunnels,
      resources: resources.value,
    }) : null
    if (!row.tunnelSavedId) {
      const payload = buildBatchLocalTunnelPayload(row, addState.chain)
      const created = await backend.CreateTunnel(payload)
      const tunnelId = Number(created?.id) || 0
      if (tunnelId <= 0) throw new Error(t('gateway.errConnectionFailed'))
      row.tunnelSavedId = tunnelId
      row.savedTunnelName = created?.name || payload.name
      emit('changed')
    }
    if (agentInput) {
      const input = { ...agentInput, tunnelId: row.tunnelSavedId }
      const signature = draftSignature(input)
      let verificationToken = ''
      let usedTest = false
      try {
        if (row.token && row.tokenSignature === signature) {
          verificationToken = row.token
          usedTest = true
        } else if (row.prechecked) {
          const draft = await backend.TestGatewayConnectionDraft({ ...input, verificationToken: '' })
          verificationToken = draft?.verificationToken || ''
          usedTest = true
        }
        if (usedTest) {
          row.token = ''
          row.tokenSignature = ''
        }
        await backend.SaveGatewayResource({ ...input, verificationToken })
        row.resourceSaved = true
        row.prechecked = false
        row.savedResourceId = 'saved'
      } catch (err) {
        if (usedTest) {
          row.prechecked = true
        }
        const reason = formatError(err)
        row.error = t('app.batchAdd.tunnelSavedAgentFailed', { name: row.savedTunnelName || row.name, reason })
        row.test = { status: 'error', message: row.error }
        return false
      }
    }
    markRowSaved(row)
    return true
  } catch (err) {
    const message = formatError(err)
    row.error = message
    row.test = { status: 'error', message }
    return false
  } finally {
    row.saving = false
  }
}

async function saveAvailableRows() {
  if (addState.busy || !canSaveAvailable.value) return
  addState.busy = true
  addState.error = ''
  try {
    for (const row of [...addState.rows]) {
      if (!addState.rows.some((item) => item.key === row.key)) continue
      if (row.kind === 'local' && row.resourceSaved) {
        markRowSaved(row)
        continue
      }
      await saveRow(row)
    }
  } finally {
    addState.busy = false
  }
}

watch(
  () => addState.rows.map((row) => ({
    key: row.key,
    credential: row.kind === 'local'
      ? databaseCredentialContext(row, addState.chain)
      : serverCredentialContext(row.server, addState.chain),
    signature: batchRowSignature(row, addState.chain, props.jumpers),
  })),
  (drafts, previous) => {
    const previousByKey = new Map(previous.map((draft) => [draft.key, draft]))
    addState.rows.forEach((row, index) => {
      const old = previousByKey.get(row.key)
      if (!old) return
      const draft = drafts[index]
      if (draft.credential !== old.credential) {
        if (row.kind === 'local') {
          row.agent.password = ''
        } else {
          row.server.password = ''
          row.server.passphrase = ''
          row.server.anyTargetConfirmed = false
          clearRowKeyCheck(row)
        }
      }
      if (draft.signature === old.signature && draft.credential === old.credential) return
      clearRowVerification(row)
      if (row.kind === 'local') row.cliState = { status: 'idle', version: '', message: '' }
    })
  },
)

/* ------------------------------------------------------------------ */
/* Batch agent configuration for existing tunnels                      */
/* ------------------------------------------------------------------ */

const agentState = reactive({
  expandedTunnelId: 0,
  editor: null,
  busy: false,
  error: '',
  summary: '',
})

const agentCandidates = computed(() =>
  batchAgentCandidates(props.tunnels, resources.value, props.jumperId))

const expandedCandidate = computed(() =>
  agentCandidates.value.find((item) => item.id === agentState.expandedTunnelId) || null)

function resetAgentState() {
  agentState.editor = null
  agentState.busy = false
  agentState.error = ''
  agentState.summary = ''
  const list = agentCandidates.value
  const preferred = list.find((item) => !item.configured) || list[0]
  agentState.expandedTunnelId = preferred?.id || 0
}

function toggleCandidate(candidate) {
  if (agentState.busy) return
  agentState.expandedTunnelId = agentState.expandedTunnelId === candidate.id ? 0 : candidate.id
  agentState.editor = null
  agentState.error = ''
}

function candidatePolicyLabel(resource) {
  return gatewayPolicyName(policies.value, resource?.policyId) || '—'
}

function resourceStateKey(resource) {
  const state = resourceAgentState(resource)
  return state === 'none' ? 'unverified' : state
}

function resourceStateText(resource) {
  return t(`app.tunnels.agent.${resourceStateKey(resource)}`)
}

function resourceDotClass(resource) {
  return {
    allowed: 'running',
    denied: 'stopped',
    unverified: 'busy',
    problem: 'error',
  }[resourceStateKey(resource)] || ''
}

function startEditAccount(candidate, resource) {
  if (agentState.busy) return
  agentState.error = ''
  agentState.summary = ''
  agentState.editor = {
    tunnelId: candidate.id,
    resourceId: resource.id,
    form: agentFormFromResource(resource),
    test: { status: 'idle', message: '' },
    cliState: { status: 'idle', version: '', message: '' },
    token: '',
    tokenSignature: '',
    error: '',
  }
}

function startNewAccount(candidate) {
  if (agentState.busy) return
  agentState.error = ''
  agentState.summary = ''
  agentState.editor = {
    tunnelId: candidate.id,
    resourceId: '',
    form: newAgentFormForTunnel(candidate.tunnel, policies.value, resources.value),
    test: { status: 'idle', message: '' },
    cliState: { status: 'idle', version: '', message: '' },
    token: '',
    tokenSignature: '',
    error: '',
  }
}

function closeEditor() {
  if (agentState.busy) return
  agentState.editor = null
  agentState.error = ''
}

function editorTunnelForm(candidate, editor) {
  return {
    name: candidate?.name || '',
    remoteHost: candidate?.remoteHost || '',
    remotePort: candidate?.remotePort || 0,
    jumperIds: candidate?.chain || [],
    agent: editor.form,
  }
}

function editorValidation(candidate, editor) {
  const a = editor.form || {}
  const type = a.type || candidate?.inferredEngine || inferDatabaseEngine(candidate?.tunnel)
  const form = editorTunnelForm(candidate, editor)
  return validateAgentForm({ ...form, agent: { ...a, type } }, { t })
}

function editorInput(candidate, editor) {
  return buildBatchAgentInput(editor.form, candidate, {
    tunnels: props.tunnels,
    resources: resources.value,
  })
}

function resetEditorTest(editor) {
  editor.test = { status: 'idle', message: '' }
  editor.token = ''
  editor.tokenSignature = ''
  editor.error = ''
}

watch(
  () => {
    const candidate = expandedCandidate.value
    const editor = agentState.editor
    return candidate && editor ? databaseCredentialContext(editorTunnelForm(candidate, editor), candidate.chain) : ''
  },
  () => {
    if (agentState.editor) agentState.editor.form.password = ''
  },
)

watch(
  () => {
    const candidate = expandedCandidate.value
    const editor = agentState.editor
    return candidate && editor ? draftSignature(editorInput(candidate, editor)) : ''
  },
  () => {
    if (!agentState.editor) return
    resetEditorTest(agentState.editor)
    agentState.editor.cliState = { status: 'idle', version: '', message: '' }
  },
)

async function testAgentEditor() {
  const candidate = expandedCandidate.value
  const editor = agentState.editor
  if (!candidate || !editor || agentState.busy || editor.test.status === 'testing') return
  const validation = editorValidation(candidate, editor)
  if (validation) {
    editor.test = { status: 'error', message: validation }
    editor.error = validation
    return
  }
  editor.test = { status: 'testing', message: t('app.modals.tunnel.agentTesting') }
  editor.error = ''
  const operation = editor.test
  const isCurrent = () => props.show && agentState.editor === editor && editor.test === operation
  try {
    const input = editorInput(candidate, editor)
    const result = await backend.TestGatewayConnectionDraft({ ...input, verificationToken: '' })
    if (!isCurrent()) return
    editor.token = result?.verificationToken || ''
    editor.tokenSignature = draftSignature(input)
    editor.test = { status: 'success', message: t('app.modals.tunnel.agentTestPassed') }
  } catch (err) {
    if (!isCurrent()) return
    editor.token = ''
    editor.tokenSignature = ''
    const message = formatError(err)
    editor.error = message
    editor.test = { status: 'error', message }
  }
}

async function detectAgentCli() {
  const candidate = expandedCandidate.value
  const editor = agentState.editor
  if (!candidate || !editor || editor.cliState?.status === 'checking') return
  const type = editor.form?.type || candidate.inferredEngine
  if (!type) {
    editor.cliState = { status: 'error', version: '', message: t('app.modals.tunnel.agentTypeRequired') }
    return
  }
  editor.cliState = { status: 'checking', version: '', message: '' }
  const operation = editor.cliState
  const isCurrent = () => props.show && agentState.editor === editor && editor.cliState === operation
  try {
    const report = await backend.DetectGatewayCLI({
      type,
      cliPath: String(editor.form?.cliPath || '').trim(),
      tunnelId: candidate.id,
      targetPort: candidate.remotePort,
      jumperIds: [],
      jumperRefs: [],
      force: false,
    })
    if (!isCurrent()) return
    if (report?.status === 'cliFound') {
      editor.cliState = { status: 'ready', version: report.version || '', message: '' }
    } else if (report?.status === 'cliNotInstalled') {
      editor.cliState = { status: 'missing', version: '', message: t('gateway.cliNotInstalled') }
    } else {
      editor.cliState = { status: 'error', version: '', message: report?.status ? t('gateway.' + report.status) : t('gateway.cliConnectionFailed') }
    }
  } catch (err) {
    if (!isCurrent()) return
    editor.cliState = { status: 'error', version: '', message: formatError(err) }
  }
}

async function saveAgentEditor() {
  const candidate = expandedCandidate.value
  const editor = agentState.editor
  if (!candidate || !editor || agentState.busy || editor.test.status === 'testing') return
  const validation = editorValidation(candidate, editor)
  if (validation) {
    editor.error = validation
    editor.test = { status: 'error', message: validation }
    return
  }
  agentState.busy = true
  editor.error = ''
  let usedTest = false
  try {
    const input = editorInput(candidate, editor)
    let verificationToken = ''
    if (editor.token && editor.tokenSignature === draftSignature(input)) {
      verificationToken = editor.token
      usedTest = true
    }
    // Draft tokens are single use. Drop the local copy before submitting so a
    // failed save can never resend an already consumed token.
    if (usedTest) {
      editor.token = ''
      editor.tokenSignature = ''
    }
    await backend.SaveGatewayResource({ ...input, verificationToken })
    const name = input.name || editor.form?.name || candidate.name
    agentState.summary = t('app.batchAdd.agentSaved', { name })
    agentState.editor = null
    emit('changed')
  } catch (err) {
    const message = formatError(err)
    editor.error = message
    editor.test = { status: 'error', message }
  } finally {
    agentState.busy = false
  }
}

/* ------------------------------------------------------------------ */
/* Modal lifecycle                                                     */
/* ------------------------------------------------------------------ */

function resetAll() {
  if (props.mode === 'agent') resetAgentState()
  else resetAddState()
}

watch(
  () => [props.show, props.mode, props.jumperId],
  ([show]) => {
    if (show) resetAll()
  },
  { immediate: true },
)

watch(
  () => agentCandidates.value,
  (list) => {
    if (!props.show || props.mode !== 'agent') return
    if (!list.some((item) => item.id === agentState.expandedTunnelId)) {
      agentState.expandedTunnelId = (list.find((item) => !item.configured) || list[0])?.id || 0
    }
  },
)

watch(
  () => policies.value,
  (list) => {
    if (!Array.isArray(list) || !list.length) return
    if (props.mode === 'add') {
      for (const row of addState.rows) {
        if (row.kind === 'local') {
          if (!row.agent.policyId) row.agent.policyId = defaultSqlPolicyId()
          if (!row.agent.type) row.agent.type = inferDatabaseEngine({ name: row.name, remotePort: row.remotePort })
        } else if (!row.server.policyId) {
          row.server.policyId = defaultSshPolicyId()
        }
      }
    }
  },
)

watch(
  () => addState.rows.map((row) => (row.kind === 'local' ? row.agent?.enabled : false)),
  (enabledList) => {
    addState.rows.forEach((row, index) => {
      if (row.kind !== 'local' || !enabledList[index]) return
      if (!row.agent.policyId) row.agent.policyId = defaultSqlPolicyId()
      if (!row.agent.type) row.agent.type = inferDatabaseEngine({ name: row.name, remotePort: row.remotePort })
    })
  },
)

watch(
  () => addState.rows.map((row) => (row.kind === 'server' ? row.server?.targetMode : '')),
  (modes) => {
    addState.rows.forEach((row, index) => {
      if (row.kind !== 'server' || modes[index] !== 'dynamic') return
      if (row.server.authType === 'password') {
        row.server.authType = 'ssh_key'
        row.server.password = ''
      }
      if (row.server.keySource === 'auto') {
        row.server.keySource = 'local'
        row.server.passphrase = ''
      }
      if (row.server.targetScope !== 'any') row.server.targetScope = 'whitelist'
    })
  },
)

function requestClose() {
  if (addState.busy || agentState.busy) return
  emit('close')
}

const serverAuthOptionsFor = (row) => {
  const options = [
    { value: 'ssh_key', label: t('app.options.auth.sshKey') },
    { value: 'ssh_agent', label: t('app.options.auth.sshAgent') },
  ]
  if (row.server?.targetMode !== 'dynamic') {
    options.unshift({ value: 'password', label: t('app.options.auth.password') })
  }
  return options
}
</script>

<template>
  <div v-if="show" class="overlay" @keydown.esc.stop="requestClose">
    <div
      class="dialog-card dialog-large compact-dialog batch-dialog"
      role="dialog"
      aria-modal="true"
      :aria-labelledby="mode === 'agent' ? 'batch-agent-title' : 'batch-add-title'"
    >
      <div class="dialog-head">
        <h3 :id="mode === 'agent' ? 'batch-agent-title' : 'batch-add-title'" class="dialog-title">
          {{ mode === 'agent' ? $t('app.batchAdd.agentTitle') : $t('app.batchAdd.title') }}
        </h3>
        <span class="batch-jumper-tag">{{ jumperName(jumperId) }}</span>
      </div>

      <template v-if="mode === 'add'">
        <div class="batch-body">
          <section class="batch-chain" aria-labelledby="batch-chain-label">
            <div class="batch-chain-head">
              <span id="batch-chain-label" class="batch-section-label">{{ $t('app.batchAdd.sharedChain') }}</span>
              <div class="batch-chain-chips">
                <span v-for="(id, index) in addState.chain" :key="`hop-${index}-${id}`" class="batch-hop-chip">
                  <span class="batch-hop-index">{{ index + 1 }}</span>
                  <span class="batch-hop-name">{{ jumperName(id) }}</span>
                  <button
                    v-if="addState.chain.length > 1 && !chainLocked"
                    type="button"
                    class="batch-hop-remove"
                    :aria-label="$t('app.modals.tunnel.removeJumper')"
                    :disabled="addState.busy"
                    @click="removeHop(index)"
                  >×</button>
                </span>
              </div>
              <div v-if="canAddHop" class="batch-hop-picker">
                <BootstrapSelect
                  :model-value="nextHopId"
                  searchable
                  :disabled="addState.busy"
                  :placeholder="$t('app.modals.tunnel.selectAdditionalJumperPlaceholder')"
                  :search-placeholder="$t('gateway.search')"
                  :empty-text="$t('gateway.noMatches')"
                  :options="availableHopOptions"
                  @change="onPickHop"
                />
              </div>
            </div>
            <div class="field-note">{{ chainHint }}</div>
          </section>

          <div class="batch-toolbar">
            <button type="button" class="btn btn-sm btn-outline-secondary" :disabled="addState.busy" @click="addLocalRow">
              <i class="bi bi-plus-lg" aria-hidden="true" /> {{ $t('app.batchAdd.addLocal') }}
            </button>
            <button
              type="button"
              class="btn btn-sm btn-outline-secondary"
              :disabled="addState.busy || !canAddServer"
              :title="canAddServer ? '' : $t('app.modals.tunnel.serverJumperHint')"
              @click="addServerRow"
            >
              <i class="bi bi-hdd-stack" aria-hidden="true" /> {{ $t('app.batchAdd.addServer') }}
            </button>
            <span v-if="!canAddServer && addState.chain.length !== 1" class="field-note batch-toolbar-hint">
              {{ $t('app.modals.tunnel.serverJumperHint') }}
            </span>
          </div>

          <div v-if="addState.rows.length" class="batch-rows">
            <div class="batch-row-header batch-grid" aria-hidden="true">
              <span>{{ $t('app.batchAdd.colName') }}</span>
              <span>{{ $t('app.batchAdd.colType') }}</span>
              <span>{{ $t('app.batchAdd.colTarget') }}</span>
              <span>{{ $t('app.batchAdd.colPort') }}</span>
              <span>{{ $t('app.batchAdd.colAccount') }}</span>
              <span>{{ $t('app.batchAdd.colStatus') }}</span>
            </div>
            <div v-for="row in addState.rows" :key="row.key" class="batch-row" :class="{ 'is-expanded': expandedRowKey === row.key }">
              <div class="batch-row-summary batch-grid">
                <button
                  type="button"
                  class="batch-row-toggle"
                  :aria-expanded="expandedRowKey === row.key"
                  :aria-label="$t('app.batchAdd.toggleRow')"
                  @click="toggleRow(row)"
                >
                  <span class="batch-row-name">{{ row.name || $t('app.batchAdd.unnamed') }}</span>
                  <span class="batch-row-type">{{ rowTypeLabel(row) }}</span>
                  <span class="batch-row-target">{{ rowTargetText(row) }}</span>
                  <span class="batch-row-port">{{ rowPortText(row) }}</span>
                  <span class="batch-row-account">{{ rowAccountText(row) }}</span>
                  <span class="lt-agent-status batch-row-status" :class="`is-${rowStatus(row).key}`">
                    <span class="lt-status-dot" :class="rowStatus(row).dot" aria-hidden="true" />
                    <span>{{ rowStatus(row).label }}</span>
                  </span>
                </button>
                <div class="batch-row-actions">
                  <button
                    type="button"
                    class="btn btn-sm btn-outline-secondary batch-icon-btn"
                    :title="$t('app.batchAdd.copyRow')"
                    :aria-label="$t('app.batchAdd.copyRow')"
                    :disabled="addState.busy"
                    @click="copyRow(row)"
                  >
                    <i class="bi bi-copy" aria-hidden="true" />
                  </button>
                  <button
                    type="button"
                    class="btn btn-sm btn-outline-danger batch-icon-btn"
                    :title="$t('app.common.delete')"
                    :aria-label="$t('app.common.delete')"
                    :disabled="addState.busy"
                    @click="removeRow(row)"
                  >
                    <i class="bi bi-trash3" aria-hidden="true" />
                  </button>
                </div>
              </div>

              <div v-if="expandedRowKey === row.key" class="batch-row-editor">
                <div class="batch-field-grid">
                  <label class="batch-field">
                    <span>{{ $t('app.modals.tunnel.name') }}</span>
                    <input
                      v-model="row.name"
                      type="text"
                      maxlength="20"
                      autocapitalize="none"
                      autocorrect="off"
                      spellcheck="false"
                      :disabled="addState.busy || !!row.tunnelSavedId"
                      required
                    />
                  </label>
                  <template v-if="row.kind === 'local'">
                    <label class="batch-field">
                      <span>{{ $t('app.modals.tunnel.localHost') }}</span>
                      <input
                        v-model="row.localHost"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.tunnelSavedId"
                      />
                    </label>
                    <label class="batch-field">
                      <span>{{ $t('app.modals.tunnel.localPort') }}</span>
                      <input v-model.number="row.localPort" type="number" min="1" max="65535" :disabled="addState.busy || !!row.tunnelSavedId" />
                    </label>
                    <label class="batch-field">
                      <span>{{ $t('app.modals.tunnel.remoteHost') }}</span>
                      <input
                        v-model="row.remoteHost"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.tunnelSavedId"
                      />
                    </label>
                    <label class="batch-field">
                      <span>{{ $t('app.modals.tunnel.remotePort') }}</span>
                      <input v-model.number="row.remotePort" type="number" min="1" max="65535" :disabled="addState.busy || !!row.tunnelSavedId" />
                    </label>
                    <label class="batch-field batch-field-wide">
                      <span>{{ $t('app.modals.tunnel.description') }}</span>
                      <input
                        v-model="row.description"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.tunnelSavedId"
                      />
                    </label>
                  </template>
                  <template v-else>
                    <div class="batch-field">
                      <span>{{ $t('app.modals.tunnel.targetMode') }}</span>
                      <BootstrapSelect
                        v-model="row.server.targetMode"
                        :disabled="addState.busy || !!row.savedId"
                        :options="[
                          { value: 'fixed', label: $t('app.modals.tunnel.targetFixed') },
                          { value: 'dynamic', label: $t('app.modals.tunnel.targetDynamic') },
                        ]"
                      />
                    </div>
                    <label v-if="row.server.targetMode !== 'dynamic'" class="batch-field">
                      <span>{{ $t('app.modals.tunnel.serverHost') }}</span>
                      <input
                        v-model.trim="row.server.targetHost"
                        type="text"
                        maxlength="253"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.savedId"
                      />
                    </label>
                    <label class="batch-field">
                      <span>{{ $t('app.modals.tunnel.serverPort') }}</span>
                      <input v-model.number="row.server.targetPort" type="number" min="1" max="65535" :disabled="addState.busy || !!row.savedId" />
                    </label>
                    <div v-if="row.server.targetMode === 'dynamic'" class="batch-field">
                      <span>{{ $t('app.modals.tunnel.allowedTargets') }}</span>
                      <BootstrapSelect
                        v-model="row.server.targetScope"
                        :disabled="addState.busy || !!row.savedId"
                        :options="[
                          { value: 'whitelist', label: $t('app.modals.tunnel.targetScopeWhitelist') },
                          { value: 'any', label: $t('app.modals.tunnel.targetScopeAny') },
                        ]"
                      />
                    </div>
                    <label v-if="row.server.targetMode === 'dynamic' && row.server.targetScope === 'whitelist'" class="batch-field batch-field-wide">
                      <span>{{ $t('app.modals.tunnel.targetWhitelist') }}</span>
                      <textarea
                        v-model="row.server.targetCidrsText"
                        rows="2"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :placeholder="$t('app.modals.tunnel.targetWhitelistHint')"
                        :disabled="addState.busy || !!row.savedId"
                      />
                    </label>
                    <div v-if="row.server.targetMode === 'dynamic' && row.server.targetScope === 'any'" class="batch-field batch-field-wide">
                      <div class="form-check batch-any-confirm">
                        <input :id="`batch-any-${row.key}`" v-model="row.server.anyTargetConfirmed" class="form-check-input" type="checkbox" :disabled="addState.busy || !!row.savedId" />
                        <label class="form-check-label" :for="`batch-any-${row.key}`">{{ $t('app.modals.tunnel.targetAnyConfirm') }}</label>
                      </div>
                    </div>
                    <label v-if="row.server.targetMode === 'dynamic'" class="batch-field">
                      <span>{{ $t('app.modals.tunnel.testTargetOptional') }}</span>
                      <input
                        v-model.trim="row.server.testTargetHost"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.savedId"
                      />
                    </label>
                    <label class="batch-field">
                      <span>{{ $t('app.modals.tunnel.serverUser') }}</span>
                      <input
                        v-model="row.server.username"
                        type="text"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.savedId"
                      />
                    </label>
                    <div class="batch-field">
                      <span>{{ $t('app.modals.tunnel.serverAuth') }}</span>
                      <BootstrapSelect
                        v-model="row.server.authType"
                        :disabled="addState.busy || !!row.savedId"
                        :options="serverAuthOptionsFor(row)"
                      />
                    </div>
                    <label v-if="row.server.authType === 'password'" class="batch-field">
                      <span>{{ $t('app.modals.tunnel.agentPassword') }}</span>
                      <input
                        v-model="row.server.password"
                        type="password"
                        autocomplete="new-password"
                        autocapitalize="none"
                        autocorrect="off"
                        spellcheck="false"
                        :disabled="addState.busy || !!row.savedId"
                      />
                    </label>
                    <div class="batch-field batch-field-wide">
                      <ServerKeyFields
                        :form="row.server"
                        :disabled="addState.busy || !!row.savedId"
                        :checking="row.keyChecking"
                        :key-check="row.keyCheck"
                        :id-prefix="`batch-server-${row.key}`"
                        :label="$t('app.modals.tunnel.serverKeyPath')"
                        @check-key="checkRowKey(row)"
                        @clear-key-check="clearRowKeyCheck(row)"
                      />
                    </div>
                    <div class="batch-field">
                      <span>{{ $t('app.modals.tunnel.serverPolicy') }}</span>
                      <BootstrapSelect
                        v-model="row.server.policyId"
                        :disabled="addState.busy || !!row.savedId"
                        :placeholder="$t('app.modals.tunnel.selectPolicy')"
                        :options="sshPolicies.map((policy) => ({ value: policy.id, label: policy.name }))"
                      />
                    </div>
                  </template>
                </div>

                <template v-if="row.kind === 'local'">
                  <div class="agent-access-section batch-agent-toggle">
                    <div class="form-check form-switch">
                      <input :id="`batch-agent-${row.key}`" v-model="row.agent.enabled" class="form-check-input" type="checkbox" :disabled="addState.busy || !!row.tunnelSavedId" />
                      <label class="form-check-label" :for="`batch-agent-${row.key}`">{{ $t('app.modals.tunnel.agentSection') }}</label>
                    </div>
                  </div>
                  <AgentAccessFields
                    v-if="row.agent.enabled"
                    :form="row.agent"
                    :policies="policies"
                    :test-state="row.test"
                    :cli-state="row.cliState"
                    :disabled="addState.busy || !!row.tunnelSavedId"
                    hide-test
                    @detect-cli="detectRowCli(row)"
                  />
                </template>

                <div class="batch-row-footer">
                  <button
                    type="button"
                    class="btn btn-sm btn-outline-primary"
                    :disabled="addState.busy || row.saving || row.test.status === 'testing'"
                    @click="testRow(row)"
                  >
                    {{ row.test.status === 'testing' ? $t('app.batchAdd.statusTesting') : $t('gateway.test') }}
                  </button>
                  <span v-if="row.test.message" class="test-result batch-row-result" :class="{ success: row.test.status === 'success', error: row.test.status === 'error' }" role="status" aria-live="polite">
                    {{ row.test.message }}
                  </span>
                </div>
                <div v-if="row.error" class="batch-row-error" role="alert">{{ row.error }}</div>
              </div>
            </div>
          </div>
          <p v-else class="field-note batch-empty">{{ $t('app.batchAdd.empty') }}</p>

          <div v-if="addState.saved.length" class="batch-saved" role="status">
            <div class="batch-saved-title">{{ $t('app.batchAdd.savedTitle', { count: addState.saved.length }) }}</div>
            <ul class="batch-saved-list">
              <li v-for="item in addState.saved" :key="`saved-${item.key}`">
                <span class="lt-status-dot running" aria-hidden="true" />
                <span class="provider-name">{{ item.name }}</span>
                <span class="batch-saved-meta">{{ item.typeLabel }} · {{ item.target }}</span>
              </li>
            </ul>
            <div class="field-note">{{ $t('app.modals.tunnel.agentSavedNotAllowed') }}</div>
          </div>
          <div v-if="addState.error" class="form-error" role="alert">{{ addState.error }}</div>
        </div>

        <div class="tunnel-dialog-footer batch-footer">
          <div class="dialog-left-actions">
            <button type="button" class="btn btn-outline-primary" :disabled="addState.busy || addState.testingAll || !addState.rows.length" @click="testAllRows">
              {{ addState.testingAll ? $t('app.batchAdd.testingAll') : $t('app.batchAdd.testAll') }}
            </button>
          </div>
          <div class="dialog-right-actions">
            <button type="button" class="btn btn-outline-secondary" :disabled="addState.busy" @click="requestClose">{{ $t('app.common.close') }}</button>
            <button type="button" class="btn btn-primary" :disabled="!canSaveAvailable" @click="saveAvailableRows">
              {{ addState.busy ? $t('app.batchAdd.saving') : $t('app.batchAdd.saveAvailable') }}
            </button>
          </div>
        </div>
      </template>

      <template v-else>
        <div class="batch-body">
          <div v-if="!agentCandidates.length" class="batch-empty-state">
            <p class="mb-1">{{ $t('app.batchAdd.agentNoCandidates') }}</p>
            <p class="field-note mb-0">{{ $t('app.batchAdd.agentNoCandidatesHint') }}</p>
          </div>
          <template v-else>
            <p class="field-note batch-agent-hint">{{ $t('app.batchAdd.agentHint') }}</p>
            <div class="batch-rows">
              <div v-for="candidate in agentCandidates" :key="`candidate-${candidate.id}`" class="batch-row" :class="{ 'is-expanded': agentState.expandedTunnelId === candidate.id }">
                <div class="batch-row-summary agent-candidate-summary">
                  <button
                    type="button"
                    class="batch-row-toggle agent-candidate-toggle"
                    :aria-expanded="agentState.expandedTunnelId === candidate.id"
                    @click="toggleCandidate(candidate)"
                  >
                    <span class="batch-row-name">{{ candidate.name }}</span>
                    <span class="batch-row-type">{{ batchChainLabel(candidate.chain, jumpers) }}</span>
                    <span class="batch-row-target">{{ candidate.remoteHost }}:{{ candidate.remotePort }}</span>
                    <span class="batch-row-account">{{ candidate.inferredEngine || '—' }}</span>
                    <span class="lt-agent-status batch-row-status" :class="candidate.configured ? 'is-allowed' : 'is-draft'">
                      <span class="lt-status-dot" :class="candidate.configured ? 'running' : 'stopped'" aria-hidden="true" />
                      <span>{{ $t('app.batchAdd.linkedCount', { count: candidate.linkedCount }) }}</span>
                    </span>
                  </button>
                </div>

                <div v-if="agentState.expandedTunnelId === candidate.id" class="batch-row-editor">
                  <dl class="batch-readonly">
                    <div>
                      <dt>{{ $t('app.batchAdd.colChain') }}</dt>
                      <dd>{{ batchChainLabel(candidate.chain, jumpers) }}</dd>
                    </div>
                    <div>
                      <dt>{{ $t('app.batchAdd.colTarget') }}</dt>
                      <dd>{{ candidate.remoteHost }}:{{ candidate.remotePort }}</dd>
                    </div>
                    <div>
                      <dt>{{ $t('app.batchAdd.colType') }}</dt>
                      <dd>{{ candidate.inferredEngine || '—' }}</dd>
                    </div>
                  </dl>

                  <div v-if="candidate.linkedResources.length" class="agent-existing-accounts batch-existing">
                    <div class="form-label">{{ $t('app.batchAdd.agentExisting', { count: candidate.linkedCount }) }}</div>
                    <div class="agent-existing-list">
                      <div v-for="resource in candidate.linkedResources" :key="resource.id" class="agent-existing-item">
                        <div class="agent-existing-main">
                          <span class="lt-status-dot" :class="resourceDotClass(resource)" aria-hidden="true" />
                          <span class="provider-name">{{ resource.name }}</span>
                          <span class="agent-existing-meta">{{ resource.username || '—' }} · {{ candidatePolicyLabel(resource) }} · {{ resourceStateText(resource) }}</span>
                        </div>
                        <button
                          type="button"
                          class="btn btn-sm btn-outline-secondary"
                          :disabled="agentState.busy"
                          @click="startEditAccount(candidate, resource)"
                        >
                          {{ $t('app.tunnels.agent.edit') }}
                        </button>
                      </div>
                    </div>
                  </div>

                  <div class="batch-agent-actions">
                    <button type="button" class="btn btn-sm btn-outline-primary" :disabled="agentState.busy" @click="startNewAccount(candidate)">
                      <i class="bi bi-plus-lg" aria-hidden="true" /> {{ $t('app.batchAdd.agentNew') }}
                    </button>
                  </div>

                  <div v-if="agentState.editor && agentState.editor.tunnelId === candidate.id" class="batch-agent-editor">
                    <div class="batch-agent-editor-head">
                      <span class="batch-section-label">
                        {{ agentState.editor.resourceId ? $t('app.batchAdd.agentEditTitle') : $t('app.batchAdd.agentNewTitle') }}
                        <template v-if="agentState.editor.resourceId"> · {{ agentState.editor.form?.name }}</template>
                      </span>
                      <button type="button" class="btn btn-sm btn-outline-secondary" :disabled="agentState.busy" @click="closeEditor">
                        {{ $t('app.common.cancel') }}
                      </button>
                    </div>
                    <AgentAccessFields
                      :form="agentState.editor.form"
                      :policies="policies"
                      :test-state="agentState.editor.test"
                      :cli-state="agentState.editor.cliState"
                      :disabled="agentState.busy"
                      hide-test
                      @detect-cli="detectAgentCli"
                    />
                    <div class="batch-row-footer">
                      <button type="button" class="btn btn-sm btn-outline-primary" :disabled="agentState.busy || agentState.editor.test.status === 'testing'" @click="testAgentEditor">
                        {{ agentState.editor.test.status === 'testing' ? $t('app.modals.tunnel.agentTesting') : $t('gateway.test') }}
                      </button>
                      <button type="button" class="btn btn-sm btn-primary" :disabled="agentState.busy || agentState.editor.test.status === 'testing'" @click="saveAgentEditor">
                        {{ agentState.busy ? $t('app.batchAdd.saving') : $t('gateway.save') }}
                      </button>
                      <span v-if="agentState.editor.test.message" class="test-result batch-row-result" :class="{ success: agentState.editor.test.status === 'success', error: agentState.editor.test.status === 'error' }" role="status" aria-live="polite">
                        {{ agentState.editor.test.message }}
                      </span>
                    </div>
                    <div v-if="agentState.editor.error" class="batch-row-error" role="alert">{{ agentState.editor.error }}</div>
                  </div>

                  <div v-if="agentState.summary" class="batch-saved-note" role="status">
                    <span class="lt-status-dot running" aria-hidden="true" />
                    {{ agentState.summary }}
                  </div>
                </div>
              </div>
            </div>
            <div v-if="agentState.error" class="form-error" role="alert">{{ agentState.error }}</div>
          </template>
        </div>
        <div class="tunnel-dialog-footer batch-footer">
          <div class="dialog-left-actions" />
          <div class="dialog-right-actions">
            <button type="button" class="btn btn-outline-secondary" :disabled="agentState.busy" @click="requestClose">{{ $t('app.common.close') }}</button>
          </div>
        </div>
      </template>
    </div>
  </div>
</template>

<style scoped>
.batch-dialog { width: min(920px, calc(100vw - 32px)); max-height: min(780px, calc(100vh - 32px)); display: flex; flex-direction: column; overflow: hidden; padding: 0; }
.batch-dialog .dialog-head { flex: none; display: flex; align-items: baseline; justify-content: space-between; gap: 12px; padding: 14px 18px 10px; border-bottom: 1px solid var(--lt-border); }
.batch-dialog .dialog-head .dialog-title { margin: 0; font-size: 15px; font-weight: 700; }
.batch-jumper-tag { color: var(--lt-muted); font-size: 12px; white-space: nowrap; }
.batch-body { flex: 1 1 auto; min-height: 0; overflow-y: auto; padding: 12px 18px; display: grid; gap: 12px; align-content: start; }
.batch-section-label { font-size: 13px; font-weight: 600; color: var(--lt-ink); }
.batch-chain { display: grid; gap: 6px; padding: 10px 12px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface-soft); }
.batch-chain-head { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.batch-chain-chips { display: flex; flex-wrap: wrap; gap: 6px; min-width: 0; }
.batch-hop-chip { display: inline-flex; align-items: center; gap: 4px; height: 28px; padding: 0 6px 0 3px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface); font-size: 12px; color: var(--lt-ink); }
.batch-hop-index { display: inline-grid; place-items: center; width: 18px; height: 18px; border-radius: 4px; background: var(--lt-surface-soft); color: var(--lt-muted); font-size: 11px; }
.batch-hop-remove { border: 0; background: none; color: var(--lt-muted); font-size: 14px; line-height: 1; padding: 0 2px; cursor: pointer; }
.batch-hop-remove:hover { color: var(--lt-danger-ink); }
.batch-hop-picker { min-width: 190px; flex: 0 1 220px; }
.batch-toolbar { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
.batch-toolbar-hint { margin: 0; }
.batch-rows { --batch-cols: minmax(120px, 1.3fr) minmax(110px, 1fr) minmax(120px, 1.2fr) 56px minmax(80px, .8fr) 86px; display: grid; gap: 6px; min-width: 0; }
.batch-grid { display: grid; grid-template-columns: var(--batch-cols); gap: 8px; align-items: center; min-width: 0; }
.batch-row-header { padding: 0 36px 0 10px; color: var(--lt-muted); font-size: 11px; font-weight: 600; }
.batch-row { border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface); min-width: 0; }
.batch-row.is-expanded { border-color: var(--bs-primary); }
.batch-row-summary { display: grid; grid-template-columns: minmax(0, 1fr) auto; align-items: center; gap: 4px; min-width: 0; padding-right: 6px; }
.batch-row-toggle { min-width: 0; display: grid; grid-template-columns: var(--batch-cols); align-items: center; gap: 8px; padding: 8px 4px 8px 10px; border: 0; background: none; text-align: left; font-size: 12px; color: var(--lt-ink); cursor: pointer; }
.batch-row-toggle > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.batch-row-name { font-weight: 600; }
.batch-row-type, .batch-row-target, .batch-row-port, .batch-row-account { color: var(--lt-muted); }
.batch-row-status { display: inline-flex; align-items: center; gap: 5px; font-size: 12px; color: var(--lt-ink); white-space: nowrap; }
.batch-row-status .lt-status-dot { width: 7px; height: 7px; flex: 0 0 7px; }
.batch-row-actions { display: flex; align-items: center; gap: 4px; flex: none; }
.batch-icon-btn { display: inline-grid; place-items: center; width: 28px; height: 28px; padding: 0; }
.batch-row-editor { padding: 10px 12px 12px; border-top: 1px solid var(--lt-border); display: grid; gap: 10px; min-width: 0; }
.batch-field-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 8px 10px; min-width: 0; }
.batch-field { display: grid; gap: 3px; min-width: 0; font-size: 12px; font-weight: 600; color: var(--lt-ink); }
.batch-field-wide { grid-column: 1 / -1; }
.batch-field input, .batch-field textarea { width: 100%; min-width: 0; padding: 4px 8px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface); color: var(--lt-ink); font-size: 13px; font-weight: 400; }
.batch-field input { height: 32px; }
.batch-field textarea { min-height: 52px; resize: vertical; }
.batch-any-confirm { display: flex; align-items: center; gap: 6px; margin: 0; min-height: 32px; }
.batch-any-confirm .form-check-input { margin-top: 0; }
.batch-any-confirm .form-check-label { font-size: 12px; font-weight: 400; color: var(--lt-ink); }
.batch-agent-toggle { margin: 0; }
.batch-agent-toggle .form-check { display: flex; align-items: center; gap: 8px; min-height: 0; margin: 0; }
.batch-agent-toggle .form-check-input { margin-top: 0; }
.batch-agent-toggle .form-check-label { font-size: 13px; font-weight: 600; color: var(--lt-ink); }
.batch-row-footer { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; min-width: 0; }
.batch-row-result { min-width: 0; overflow-wrap: anywhere; font-size: 12px; }
.batch-row-error { padding: 6px 9px; border: 1px solid var(--lt-danger-border); border-radius: 5px; background: var(--lt-danger-bg); color: var(--lt-danger-ink); font-size: 12px; line-height: 1.45; overflow-wrap: anywhere; }
.batch-saved { padding: 10px 12px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface-soft); display: grid; gap: 6px; }
.batch-saved-title { font-size: 13px; font-weight: 600; color: var(--lt-ink); }
.batch-saved-list { list-style: none; margin: 0; padding: 0; display: grid; gap: 4px; }
.batch-saved-list li { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; font-size: 12px; }
.batch-saved-list .lt-status-dot { width: 7px; height: 7px; flex: 0 0 7px; }
.batch-saved-meta { color: var(--lt-muted); }
.batch-empty { margin: 0; }
.batch-empty-state { padding: 18px 4px; text-align: center; color: var(--lt-ink); font-size: 13px; }
.batch-footer { flex: none; display: flex; align-items: center; justify-content: space-between; gap: 8px; padding: 10px 18px; border-top: 1px solid var(--lt-border); background: var(--lt-surface); }
.batch-footer .dialog-left-actions, .batch-footer .dialog-right-actions { display: flex; align-items: center; gap: 8px; }
.batch-agent-hint { margin: 0; }
.batch-readonly { display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 6px 12px; margin: 0; padding: 8px 10px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface-soft); font-size: 12px; }
.batch-readonly > div { display: grid; gap: 2px; min-width: 0; }
.batch-readonly dt { color: var(--lt-muted); font-weight: 400; }
.batch-readonly dd { margin: 0; color: var(--lt-ink); overflow-wrap: anywhere; }
.batch-existing { margin: 0; }
.batch-agent-actions { display: flex; gap: 8px; }
.batch-agent-editor { padding: 10px 12px; border: 1px solid var(--lt-border); border-radius: 5px; background: var(--lt-surface-soft); display: grid; gap: 8px; }
.batch-agent-editor-head { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
.batch-saved-note { display: flex; align-items: center; gap: 6px; font-size: 12px; color: var(--lt-positive-ink); }
.batch-saved-note .lt-status-dot { width: 7px; height: 7px; flex: 0 0 7px; }
.batch-row-summary.agent-candidate-summary { padding-right: 8px; }
.batch-row-toggle.agent-candidate-toggle { grid-template-columns: minmax(120px, 1.2fr) minmax(120px, 1fr) minmax(130px, 1fr) 90px 100px; }
@media (max-width: 760px) {
  .batch-rows { --batch-cols: minmax(100px, 1.2fr) minmax(90px, 1fr) 50px 80px; }
  .batch-row-header { display: none; }
  .batch-row-toggle .batch-row-type, .batch-row-toggle .batch-row-account { display: none; }
}
</style>
