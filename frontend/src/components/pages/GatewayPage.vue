<script setup>
import BootstrapSelect from '../common/BootstrapSelect.vue'
import { computed, nextTick, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import * as backend from '../../../wailsjs/go/main/App'
import { writeTextToClipboard } from '../../utils/clipboard'
import ProviderRowActions from '../common/ProviderRowActions.vue'
import ProviderResourceToolbar from '../common/ProviderResourceToolbar.vue'
import CardHeader from '../common/CardHeader.vue'
import CopyIconButton from '../common/CopyIconButton.vue'
import IconActionButton from '../common/IconActionButton.vue'
import GatewayMcpHelp from './GatewayMcpHelp.vue'
import McpToolPermissions from './McpToolPermissions.vue'
import AllowedResourcesModal from '../modals/AllowedResourcesModal.vue'
import { formatGatewayDiagnostic } from '../../utils/gateway-error'
import { highRiskCommandsIn, validateCategoryInput } from '../../utils/policy-commands'
import { allowedResourcesByCategory, countVerificationPendingAllowedResources, summarizeAllowedResources, summarizeVisibleAllowedResources } from '../../utils/gateway-resources'
import { useGatewayResources } from '../../composables/useGatewayResources'

const props = defineProps({ jumperOpen: Boolean })
const emit = defineEmits(['edit-resource'])
const gatewayResources = useGatewayResources()
const { state, loadStatus: gatewayLoadStatus, loadError: gatewayLoadError, rowBusyIds, rowErrors } = gatewayResources
watch(() => props.jumperOpen, open => { if (!open) run(backend.GetGateway) })
const { t } = useI18n()
const tr = (key) => t('gateway.' + key)
const tabs = ['mcp', 'permissions', 'policies']
const tab = ref(tabs[0])
const permissionSavingKey = ref('')
const permissionSavedRefreshFailed = ref(false)
const allowedModalCategory = ref('')
const summaryRowRef = ref(null)
let allowedModalTriggerEl = null
const query = ref('')
const editor = ref(null)
const categoryDialog = ref(null)
const categoryAttempted = ref(false)
const pendingDeleteCategory = ref(null)
const pendingDelete = ref(null)
const pendingSharedSave = ref(false)
let categorySeq = 0
const busy = ref(false)
const error = ref('')
const defaultsRetryBusy = ref(false)
const port = ref(18765)
const portBaseline = ref(18765)
const portDirty = ref(false)
let portInitialized = false
const configMode = ref('json')
const token = ref('')
const tokenVisible = ref(false)
const confirmRotation = ref(false)
const rotating = ref(false)
const rotated = ref(false)
const rotationVersion = ref(0)
let tokenRevealSeq = 0
const isMacOS = computed(() => {
  if (typeof navigator === 'undefined') return false
  return /Mac/i.test(navigator.platform || navigator.userAgent || '')
})
const mcpEnabled = computed(() => Boolean(state.value?.mcp?.enabled))
const mcpStarting = computed(() => Boolean(state.value?.mcpStarting))
const mcpRecoveryFailed = computed(() => mcpEnabled.value && !state.value?.running && !mcpStarting.value)
const mcpStatusClass = computed(() => {
  if (state.value?.running) return 'running'
  if (mcpStarting.value) return 'starting'
  if (mcpRecoveryFailed.value) return 'failed'
  return ''
})
const mcpStatusLabel = computed(() => {
  if (state.value?.running) return tr('running')
  if (mcpStarting.value) return tr('mcpStarting')
  if (mcpRecoveryFailed.value) return tr('mcpNotStarted')
  return tr('stopped')
})
const mcpRecoveryErrorText = computed(() => {
  const code = state.value?.mcpError || 'MCP_START_FAILED'
  return formatDefaultsError(code)
})
const mcpURL = computed(() => 'http://127.0.0.1:' + (state.value?.mcp.port ?? 18765) + '/mcp')
const allowedSummary = computed(() => summarizeAllowedResources(state.value?.resources ?? []))
const pendingAllowedCount = computed(() => countVerificationPendingAllowedResources(state.value?.resources ?? []))
const visibleSummary = computed(() => summarizeVisibleAllowedResources(state.value?.resources ?? [], state.value?.toolPermissions))
const modalAllowedResources = computed(() => allowedModalCategory.value ? allowedResourcesByCategory(state.value?.resources ?? [], allowedModalCategory.value) : [])
const modalAllowedTitle = computed(() => {
  if (allowedModalCategory.value === 'ssh') return t('gateway.toolPermissions.modalTitleSsh')
  if (allowedModalCategory.value === 'database') return t('gateway.toolPermissions.modalTitleDatabase')
  return ''
})
const modalAllowedEmpty = computed(() => t('gateway.toolPermissions.modalEmpty'))
const topError = computed(() => error.value || (state.value ? '' : gatewayLoadError.value))
watch(state, (next) => {
  if (next && gatewayLoadStatus.value === 'ready') {
    permissionSavedRefreshFailed.value = false
  }
})
function retryGatewayLoad() {
  permissionSavedRefreshFailed.value = false
  void gatewayResources.refresh()
}
async function toggleToolPermission({ key, enabled }) {
  if (permissionSavingKey.value || busy.value) return
  permissionSavingKey.value = key
  permissionSavedRefreshFailed.value = false
  error.value = ''
  try {
    await gatewayResources.setToolPermission(key, enabled)
  } catch (err) {
    const msg = String(err?.message ?? err ?? '')
    if (msg === 'SAVED_REFRESH_FAILED') {
      permissionSavedRefreshFailed.value = true
    } else {
      error.value = msg
    }
  } finally {
    permissionSavingKey.value = ''
  }
}
function openCategoryModal(category, event) {
  allowedModalTriggerEl = event?.currentTarget ?? null
  allowedModalCategory.value = category
}
function closeCategoryModal() {
  allowedModalCategory.value = ''
  const trigger = allowedModalTriggerEl
  allowedModalTriggerEl = null
  nextTick(() => {
    if (trigger && document.contains(trigger)) trigger.focus()
    else summaryRowRef.value?.focus?.()
  })
}
async function denyAllowedResource(resource) {
  if (!resource?.id) return
  await gatewayResources.setResourceEnabled(resource.id, false)
}
function editAllowedResource(resource) {
  if (!resource?.id) return
  allowedModalCategory.value = ''
  emit('edit-resource', resource)
}
function hideToken() {
  tokenRevealSeq++
  tokenVisible.value = false
  token.value = ''
}
function selectTab(key) {
  hideToken()
  confirmRotation.value = false
  rotated.value = false
  error.value = ''
  tab.value = key
  query.value = ''
}
function onTabKeydown(event) {
  const i = tabs.indexOf(tab.value)
  const next = ({
    ArrowLeft: tabs[(i - 1 + tabs.length) % tabs.length],
    ArrowRight: tabs[(i + 1) % tabs.length],
    Home: tabs[0],
    End: tabs[tabs.length - 1],
  })[event.key]
  if (next) { event.preventDefault(); selectTab(next); document.getElementById('remote-tab-' + next)?.focus() }
}
watch(() => state.value?.running, (running) => {
  if (!running) hideToken()
})
onMounted(() => window.addEventListener('blur', hideToken))
onBeforeUnmount(() => {
  hideToken()
  window.removeEventListener('blur', hideToken)
})
const copyPreview = computed(() => JSON.stringify({
  mcpServers: {
    'loris-tunnel': {
      type: 'http',
      url: mcpURL.value,
      headers: { Authorization: 'Bearer <TOKEN>' },
    },
  },
}, null, 2))
const policies = computed(() => state.value?.policies ?? [])
function policyName(row) {
  return row?.name ?? '—'
}
const readonlyGroups = computed(() => state.value?.readonlyGroups ?? [])
const dbReadonlyGroups = computed(() => state.value?.dbReadonlyGroups ?? [])
const activeReadonlyGroups = computed(() => editor.value?.form?.type === 'sql' ? dbReadonlyGroups.value : readonlyGroups.value)
const isReadonlyGroupPolicy = computed(() => editor.value?.kind === 'policies' && ((editor.value.form.type === 'ssh' && editor.value.form.mode === 'readonly') || editor.value.form.type === 'sql'))
function policyMode(row) {
  if (row.mode === 'allowlist') return tr('allowlistLegacy')
  if (row.type === 'ssh' && row.mode === 'readonly') return tr('sshReadonly')
  return tr(row.mode)
}
function policyHighRisk(row) {
  return highRiskCommandsIn((row.customCategories ?? []).flatMap(category => category.commands ?? []))
}
function highRiskTitle(row) {
  return t('gateway.highRiskWarning', { commands: policyHighRisk(row).join(', ') })
}
function groupEnabled(id) { return editor.value?.form.enabledGroups.includes(id) }
function toggleGroup(id) {
  if (!editor.value || editor.value.viewOnly) return
  const groups = editor.value.form.enabledGroups
  editor.value.form.enabledGroups = groups.includes(id) ? groups.filter(g => g !== id) : [...groups, id]
}
const filteredPolicies = computed(() => policies.value.filter(row => policyName(row).toLowerCase().includes(query.value.trim().toLowerCase())))
const defaultsError = computed(() => state.value?.defaultsError ?? '')
function formatDefaultsError(message) {
  const diagnostic = formatGatewayDiagnostic(message, t)
  if (diagnostic) return diagnostic.summary
  const key = { INVALID_TARGET: 'invalidTarget', RESOURCE_CHANGED: 'changed', VERIFICATION_EXPIRED: 'changed',
    JUMPER_FAILED: 'jumpFailed', EXECUTION_TIMEOUT: 'timedOut', PASSWORD_REQUIRED: 'enterPassword',
    PRESET_READONLY: 'presetReadonlyError', POLICY_MODE_UNSUPPORTED: 'allowlistRemoved',
    INVALID_COMMAND_NAME: 'categoryInvalidCommand',
    EMPTY_CATEGORY: 'categoryEmptyCommands', DUPLICATE_CATEGORY_NAME: 'categoryDuplicateName',
    TOO_MANY_COMMANDS: 'categoryTooManyCommands', TOO_MANY_CATEGORIES: 'tooManyCategories',
    INVALID_CATEGORY_NAME: 'categoryNameInvalid', CATEGORY_NOT_FOUND: 'policyChangedReload',
    INVALID_CATEGORY_ID: 'policyChangedReload', DUPLICATE_CATEGORY_ID: 'policyChangedReload',
    'policy name already exists': 'duplicatePolicyName', 'policy name is required (max 100 bytes)': 'policyNameRequired',
    'SSH jumper missing, ambiguous or requires credentials': 'invalidTarget',
    'associated SSH local tunnel is missing or invalid': 'invalidTarget', 'associated SSH jumper is missing': 'invalidTarget',
    'invalid jumper': 'invalidTarget', 'jumper identity changed': 'changed', 'invalid security policy': 'selectPolicy',
    'security policy is missing or incompatible': 'selectPolicy', 'connection verification required': 'unverified',
    'password is required': 'enterPassword', 'password required for changed target': 'enterPassword',
    'invalid independent connection': 'invalidTarget', 'invalid database CLI path': 'badPath',
    'dynamic targets require an independent SSH connection with jumpers': 'invalidTarget',
    'invalid SSH authentication': 'invalidTarget', 'invalid target port': 'invalidTarget',
    'invalid target scope': 'errInvalidTargetScope', 'invalid target mode': 'errInvalidTargetMode',
    'resource name already exists': 'duplicateName', CLI_NOT_INSTALLED: 'cliNotInstalled', CLI_CREDENTIAL_UNSUPPORTED: 'cliCredentialUnsupported',
    CONNECTION_FAILED: 'cliConnectionFailed', CLI_INVALID_OUTPUT: 'cliInvalidOutput',
    TARGET_HOST_REQUIRED: 'errTargetHostRequired', TARGET_HOST_NOT_ALLOWED: 'errTargetHostNotAllowed',
    INVALID_TARGET_HOST: 'errInvalidTargetHost', TARGET_NOT_ALLOWED: 'errTargetNotAllowed',
    ANY_TARGET_CONFIRMATION_REQUIRED: 'errAnyTargetConfirmation', DYNAMIC_PASSWORD_UNSUPPORTED: 'errDynamicPasswordUnsupported',
    INVALID_TARGET_SCOPE: 'errInvalidTargetScope', INVALID_TARGET_MODE: 'errInvalidTargetMode',
    HOST_KEY_CHANGED: 'errHostKeyChanged',
    VAULT_DENIED: 'mcpErrVaultDenied',
    VAULT_UNAVAILABLE: 'mcpErrVaultUnavailable',
    PORT_IN_USE: 'mcpErrPortInUse',
    MCP_START_FAILED: 'mcpErrStartFailed',
    MCP_RESTART_FAILED: 'rotationRestartFailed',
    MCP_LISTENER_STOPPED: 'mcpErrListenerStopped',
    SAVE_FAILED: 'mcpErrSaveFailed',
    'save credential failed': 'saveCredentialFailed' }[message]
  return key ? tr(key) : message
}
const policyRefs = (id) => (state.value?.resources ?? []).filter(row => row.policyId === id).length
const setupPrompt = (url, authorization) => t('gateway.setupPrompt', { url, authorization })
const prompt = computed(() => setupPrompt(mcpURL.value, 'Bearer <TOKEN>'))

// Initialize the port field from the first valid shared snapshot. While the
// user is editing, newer snapshots update the baseline without overwriting the
// typed value; a successful save commits the new baseline.
watch(() => state.value?.mcp?.port, (raw) => {
  const value = Number(raw)
  if (!Number.isInteger(value) || value < 1 || value > 65535) return
  if (!portInitialized) {
    portInitialized = true
    portBaseline.value = value
    port.value = value
    return
  }
  portBaseline.value = value
  if (!portDirty.value) port.value = value
}, { immediate: true })

function applyState(updated) {
  if (!updated) return
  if (gatewayResources.applyState(updated)) {
    gatewayLoadError.value = ''
    gatewayResources.loadStatus.value = 'ready'
  }
}
async function run(action) {
  if (busy.value) return false
  busy.value = true
  error.value = ''
  try {
    const updated = await action()
    if (updated) applyState(updated)
    return true
  } catch (err) {
    error.value = String(err?.message ?? err)
    return false
  } finally {
    busy.value = false
  }
}
async function retryPolicyDefaults() {
  if (defaultsRetryBusy.value || busy.value) return
  defaultsRetryBusy.value = true
  try {
    applyState(await backend.RetryGatewayPolicyDefaults())
  } catch (err) {
    error.value = String(err?.message ?? err)
  } finally {
    defaultsRetryBusy.value = false
  }
}
onMounted(() => { void gatewayResources.ensureLoaded() })

function cloneCategories(categories, regenerate) {
  return (categories ?? []).map(category => ({
    key: regenerate || !category.id ? 'new:' + (++categorySeq) : 'id:' + category.id,
    id: regenerate ? '' : (category.id ?? ''),
    name: category.name ?? '',
    commands: [...(category.commands ?? [])],
  }))
}
function truncateBytes(text, maxBytes) {
  let out = ''
  for (const char of text) {
    if (new TextEncoder().encode(out + char).length > maxBytes) break
    out += char
  }
  return out
}
function copyPolicyName(row) {
  const base = row?.name ?? ''
  const suffix = ' ' + tr('copySuffix')
  const suffixBytes = new TextEncoder().encode(suffix).length
  return truncateBytes(base, Math.max(0, 100 - suffixBytes)) + suffix
}
function policyFormFrom(row, { clone = false, viewOnly = false } = {}) {
  const categories = cloneCategories(row?.customCategories, clone)
  return {
    id: clone || !row ? '' : row.id,
    name: clone ? copyPolicyName(row) : (row?.name ?? ''),
    type: row?.type ?? 'ssh',
    // Legacy allowlist policies cannot be created again, so copies start as read-only.
    mode: clone && row?.mode === 'allowlist' ? 'readonly' : (row?.mode ?? 'readonly'),
    preset: viewOnly ? !!row?.preset : false,
    enabledGroups: [...(row?.enabledGroups ?? [])],
    customCommands: Object.fromEntries(Object.entries(row?.customCommands ?? {}).map(([id, commands]) => [id, [...commands]])),
    customCategories: categories,
    allowPipeline: !!row?.allowPipeline,
    allowGlob: !!row?.allowGlob,
    allowStderrMerge: !!row?.allowStderrMerge,
    sqlRules: row?.type === 'sql' ? [...(row.rules ?? [])] : [],
    rulesText: row?.rules?.join('\n') ?? '',
  }
}
function resetPolicyEditorState() {
  categoryDialog.value = null
  categoryAttempted.value = false
  pendingDeleteCategory.value = null
  pendingSharedSave.value = false
}
function viewPolicy(row) {
  resetPolicyEditorState()
  error.value = ''
  editor.value = { kind: 'policies', viewOnly: true, sourceRow: row, form: policyFormFrom(row, { viewOnly: true }) }
}
async function editPolicy(row, clone = false) {
  if (row && row.preset && !clone) return viewPolicy(row)
  resetPolicyEditorState()
  error.value = ''
  editor.value = { kind: 'policies', viewOnly: false, sourceRow: row ?? null, form: policyFormFrom(row, { clone }) }
  if (!row) await loadPolicyDefaults()
}
function copyPreset() {
  const source = editor.value?.sourceRow
  if (!source) return
  editPolicy(source, true)
}

async function loadPolicyDefaults() {
  const form = editor.value.form
  await run(async () => {
    const preset = await backend.GetGatewayPolicyDefaults(form.type)
    if (editor.value?.form !== form) return
    if (form.type === 'ssh') {
      form.enabledGroups = [...(preset.enabledGroups ?? [])]
      form.allowPipeline = !!preset.allowPipeline
      form.allowGlob = !!preset.allowGlob
      form.allowStderrMerge = !!preset.allowStderrMerge
      form.customCommands = Object.fromEntries(Object.entries(preset.customCommands ?? {}).map(([id, commands]) => [id, [...commands]]))
    } else {
      form.enabledGroups = [...(preset.enabledGroups ?? [])]
      form.sqlRules = [...(preset.rules ?? [])]
    }
  })
}

const viewOnly = computed(() => !!editor.value?.viewOnly)
const legacyAllowlist = computed(() => editor.value?.form?.mode === 'allowlist')
const policyModeOptions = computed(() => {
  const form = editor.value?.form
  if (!form) return []
  if (form.mode === 'allowlist') return [{ value: 'allowlist', label: tr('allowlistLegacy') }]
  if (form.type === 'ssh') {
    return [
      { value: 'readonly', label: tr('sshReadonly') },
      { value: 'unrestricted', label: tr('unrestricted') },
    ]
  }
  return [{ value: 'readonly', label: tr('readonly') }]
})
const sharedResources = computed(() => {
  const id = editor.value?.form?.id
  if (!id) return []
  return (state.value?.resources ?? []).filter(row => row.policyId === id)
})
const editorHighRisk = computed(() => highRiskCommandsIn(
  (editor.value?.form.customCategories ?? []).flatMap(category => category.commands ?? [])
))
const editorTitle = computed(() => {
  if (!editor.value) return ''
  const prefix = editor.value.viewOnly ? tr('view') : tr(editor.value.form.id ? 'edit' : 'new')
  return prefix + ' · ' + tr(editor.value.kind)
})
watch(() => editor.value?.form, () => { pendingSharedSave.value = false }, { deep: true })

function openCategoryDialog(category = null) {
  categoryAttempted.value = false
  categoryDialog.value = category
    ? { key: category.key, id: category.id ?? '', name: category.name, text: category.commands.join('\n') }
    : { key: '', id: '', name: '', text: '' }
  nextTick(() => document.getElementById('policy-category-name')?.focus())
}
function closeCategoryDialog() {
  categoryDialog.value = null
  categoryAttempted.value = false
}
const categoryCheck = computed(() => categoryDialog.value
  ? validateCategoryInput({
    name: categoryDialog.value.name,
    text: categoryDialog.value.text,
    categories: editor.value?.form.customCategories ?? [],
    editingKey: categoryDialog.value.key,
  })
  : null)
const categoryErrorList = computed(() => {
  if (!categoryCheck.value) return []
  const visible = categoryAttempted.value || categoryDialog.value.name.length > 0 || categoryDialog.value.text.trim().length > 0
  return visible ? categoryCheck.value.errors : []
})
function categoryErrorMessage(item) {
  if (item.type === 'nameRequired') return tr('categoryNameRequired')
  if (item.type === 'nameTooLong') return tr('categoryNameTooLong')
  if (item.type === 'duplicateName') return tr('categoryDuplicateName')
  if (item.type === 'invalidLine') return t('gateway.categoryInvalidLine', { line: item.line, value: item.value })
  if (item.type === 'empty') return tr('categoryEmptyCommands')
  if (item.type === 'tooMany') return tr('categoryTooManyCommands')
  return ''
}
function confirmCategory() {
  categoryAttempted.value = true
  const check = categoryCheck.value
  if (!check || check.errors.length) {
    const first = check?.errors?.[0]
    const nameError = first && ['nameRequired', 'nameTooLong', 'duplicateName'].includes(first.type)
    document.getElementById(nameError ? 'policy-category-name' : 'policy-category-commands')?.focus()
    return
  }
  const categories = editor.value.form.customCategories
  if (categoryDialog.value.key) {
    const index = categories.findIndex(category => category.key === categoryDialog.value.key)
    if (index >= 0) {
      categories.splice(index, 1, {
        key: categoryDialog.value.key, id: categoryDialog.value.id ?? '', name: check.name, commands: check.commands,
      })
    }
  } else {
    categories.push({ key: 'new:' + (++categorySeq), id: '', name: check.name, commands: check.commands })
  }
  closeCategoryDialog()
}
function confirmDeleteCategory() {
  const key = pendingDeleteCategory.value?.key
  if (!key) return
  editor.value.form.customCategories = editor.value.form.customCategories.filter(category => category.key !== key)
  pendingDeleteCategory.value = null
}
function categoryRiskList(category) {
  return highRiskCommandsIn(category.commands)
}

function closeEditor() {
  if (busy.value) return
  resetPolicyEditorState()
  editor.value = null
  error.value = ''
}
function editorEscape() {
  if (busy.value) return
  if (categoryDialog.value) { closeCategoryDialog(); return }
  if (pendingDeleteCategory.value) { pendingDeleteCategory.value = null; return }
  if (pendingSharedSave.value) { pendingSharedSave.value = false; return }
  closeEditor()
}

async function save() {
  if (!editor.value || editor.value.viewOnly) return
  const form = editor.value.form
  const readonlySSH = form.type === 'ssh' && form.mode === 'readonly'
  const readonlyDB = form.type === 'sql'
  const rules = readonlyDB ? [] : form.mode === 'allowlist' ? form.rulesText.split('\n').map(line => line.trim()).filter(Boolean) : []
  const payload = {
    id: form.id,
    name: form.name,
    type: form.type,
    mode: form.mode,
    rules,
    enabledGroups: (readonlySSH || readonlyDB) ? [...form.enabledGroups] : [],
    customCommands: readonlySSH ? { ...form.customCommands } : {},
    customCategories: (readonlySSH || readonlyDB)
      ? form.customCategories.map(category => ({ id: category.id || '', name: category.name, commands: [...category.commands] }))
      : [],
    allowPipeline: readonlySSH ? !!form.allowPipeline : false,
    allowGlob: readonlySSH ? !!form.allowGlob : false,
    allowStderrMerge: readonlySSH ? !!form.allowStderrMerge : false,
    preset: false,
  }
  if (form.id && sharedResources.value.length && !pendingSharedSave.value) {
    pendingSharedSave.value = true
    return
  }
  pendingSharedSave.value = false
  if (await run(() => backend.SaveGatewayPolicy(payload))) {
    resetPolicyEditorState()
    editor.value = null
  }
}

async function changePolicyType() {
  editor.value.form.mode = 'readonly'
  await loadPolicyDefaults()
}
async function changePolicyMode() {
  const form = editor.value.form
  if (form.type === 'ssh' && form.mode === 'readonly' && !form.enabledGroups.length) await loadPolicyDefaults()
}

const rowIcons = {
  view: 'bi-eye',
  edit: 'bi-sliders',
  copyPolicy: 'bi-copy',
  copyAsCustom: 'bi-copy',
  delete: 'bi-trash3',
}

function rowItems(row) {
  const keys = row.preset ? ['view', 'copyAsCustom'] : ['edit', 'copyPolicy', 'delete']
  return keys.map((key) => ({
    key,
    label: tr(key),
    icon: rowIcons[key],
    danger: key === 'delete',
    separatorBefore: key === 'delete',
    disabled: busy.value || (key === 'delete' && policyRefs(row.id) > 0),
  }))
}

function select(row, action) {
  if (action === 'delete') {
    pendingDelete.value = { kind: 'policies', row }
    return
  }
  if (action === 'view') return viewPolicy(row)
  if (action === 'copyAsCustom' || action === 'copyPolicy') return editPolicy(row, true)
  return editPolicy(row, false)
}

async function confirmDeleteItem() {
  const target = pendingDelete.value
  if (!target || busy.value) return
  pendingDelete.value = null
  await run(() => backend.DeleteGatewayPolicy(target.row.id))
}

async function readMCPConfig() {
  const json = await backend.GetGatewayMCPJSON()
  let parsed
  try {
    parsed = JSON.parse(json)
  } catch {
    throw new Error(tr('tokenUnavailable'))
  }
  const server = parsed?.mcpServers?.['loris-tunnel']
  const authorization = server?.headers?.Authorization
  if (!server?.url || typeof authorization !== 'string' || !/^Bearer \S+$/.test(authorization)) {
    throw new Error(tr('tokenUnavailable'))
  }
  return { json, url: server.url, authorization }
}
async function getToken() {
  return (await readMCPConfig()).authorization.slice(7)
}
async function revealToken() {
  if (tokenVisible.value) { hideToken(); return }
  const seq = ++tokenRevealSeq
  let fetched = ''
  const ok = await run(async () => { fetched = await getToken() })
  if (ok && seq === tokenRevealSeq && tab.value === 'mcp' && state.value?.running && document.hasFocus()) {
    token.value = fetched
    tokenVisible.value = true
  } else if (seq === tokenRevealSeq) {
    hideToken()
  }
}
async function copyToken() { return writeTextToClipboard(await getToken()) }
async function copyConfig() {
  const mode = configMode.value
  const { json, url, authorization } = await readMCPConfig()
  return writeTextToClipboard(mode === 'json' ? json : setupPrompt(url, authorization))
}
async function submitMCP(enabled) {
  const listenPort = enabled ? port.value : state.value.mcp.port
  if (!Number.isInteger(listenPort) || listenPort < 1024 || listenPort > 65535) {
    error.value = tr('invalidPort')
    return
  }
  hideToken()
  confirmRotation.value = false
  rotated.value = false
  const ok = await run(() => backend.ConfigureGatewayMCP({ port: listenPort, enabled }))
  if (ok && enabled) {
    portBaseline.value = listenPort
    port.value = listenPort
    portDirty.value = false
  } else if (!ok) {
    void gatewayResources.refresh()
  }
}
async function toggleMCP(event) {
  const enabled = Boolean(event.target.checked)
  event.target.checked = Boolean(state.value?.mcp?.enabled)
  if (busy.value || mcpStarting.value) return
  await submitMCP(enabled)
}
async function retryMCP() {
  if (busy.value || mcpStarting.value) return
  await submitMCP(true)
}

function requestRotation() {
  hideToken()
  error.value = ''
  rotated.value = false
  confirmRotation.value = !confirmRotation.value
}

async function rotate() {
  if (busy.value || !confirmRotation.value) return
  confirmRotation.value = false
  rotating.value = true
  hideToken()
  try {
    await run(async () => {
      try {
        await backend.RotateGatewayMCPToken()
      } catch (err) {
        const reason = String(err?.message ?? err)
        // The vault write precedes the listener restart.
        if (reason === 'MCP_RESTART_FAILED') {
          rotationVersion.value++
          applyState({ ...state.value, running: false, mcpError: 'MCP_RESTART_FAILED' })
          return
        }
        if (reason === 'MCP credential store unavailable') throw new Error(tr('saveCredentialFailed'))
        throw err
      }
      rotationVersion.value++
      rotated.value = true
      return backend.GetGateway()
    })
  } finally {
    rotating.value = false
  }
}
</script>

<template>
  <section class="gateway providers-page">
    <div v-if="!state && topError" class="gateway-error-banner" role="alert">
      <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
      <div class="gateway-error-banner-body">{{ formatDefaultsError(topError) }}</div>
      <button type="button" class="btn btn-sm btn-outline-danger flex-shrink-0" @click="retryGatewayLoad">{{ tr('retryDefaults') }}</button>
    </div>
    <div v-else-if="!state" class="provider-card gateway-loading-state" role="status" aria-live="polite">
      <span class="spinner-border spinner-border-sm" aria-hidden="true"></span>
      <span>{{ t('app.loading') }}</span>
    </div>
    <div v-if="state && gatewayLoadError && !error" class="gateway-error-banner" role="alert">
      <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
      <div class="gateway-error-banner-body">
        <strong>{{ t('app.tunnels.agent.stateUnknown') }}</strong>
        <span class="gateway-error-banner-detail">{{ t('app.tunnels.agent.stateUnknownHint') }}</span>
      </div>
      <button type="button" class="btn btn-sm btn-outline-danger flex-shrink-0" @click="retryGatewayLoad">{{ tr('retryDefaults') }}</button>
    </div>
    <template v-if="state">
      <div class="gateway-tabs-bar">
        <div class="provider-tabs" role="tablist" :aria-label="tr('title')" @keydown="onTabKeydown">
          <button v-for="key in tabs" :key="key" :id="'remote-tab-' + key" type="button" class="provider-tab"
            role="tab" :aria-selected="tab === key" :aria-controls="'remote-panel-' + key" :tabindex="tab === key ? 0 : -1"
            @click="selectTab(key)">{{ tr(key) }}</button>
        </div>
        <GatewayMcpHelp />
      </div>
      <div v-if="error && !editor" class="gateway-error-banner" role="alert">
        <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
        <div class="gateway-error-banner-body">{{ formatDefaultsError(error) }}</div>
        <IconActionButton button-class="tunnel-error-copy-btn" :title="t('app.common.close')" :aria-label="t('app.common.close')" icon-class="bi-x-lg" @click="error = ''" />
      </div>
      <div v-if="tab === 'policies'" id="remote-panel-policies" role="tabpanel" aria-labelledby="remote-tab-policies" class="provider-card provider-resource-card">
        <div v-if="defaultsError" class="gateway-error-banner gateway-card-error-banner" role="alert">
          <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
          <div class="gateway-error-banner-body">
            <strong>{{ tr('defaultsLoadFailed') }}</strong>
            <span class="gateway-error-banner-detail">{{ formatDefaultsError(defaultsError) }}</span>
          </div>
          <button type="button" class="btn btn-sm btn-outline-danger flex-shrink-0" :disabled="defaultsRetryBusy || busy" @click="retryPolicyDefaults">
            <span v-if="defaultsRetryBusy" class="spinner-border spinner-border-sm me-1" aria-hidden="true"></span>{{ tr('retryDefaults') }}
          </button>
        </div>
        <ProviderResourceToolbar :title="tr('policies')" :total-count="policies.length" :visible-count="filteredPolicies.length"
          :search-query="query" :search-placeholder="tr('searchPolicies')" @update-search-query="query = $event">
          <template #actions><button type="button" class="btn btn-primary provider-tool-btn" :disabled="busy" @click="editPolicy()"><i class="bi bi-plus-lg me-1" aria-hidden="true"></i>{{ tr('new') }}</button></template>
        </ProviderResourceToolbar>
        <div class="provider-table-wrap">
          <table class="table provider-table policy-list-table align-middle">
            <colgroup><col><col style="width:10%"><col style="width:16%"><col style="width:14%"><col style="width:16%"><col style="width:80px"></colgroup>
            <thead><tr><th>{{ tr('name') }}</th><th>{{ tr('type') }}</th><th>{{ tr('mode') }}</th><th>{{ tr('source') }}</th><th>{{ tr('linkedResources') }}</th><th class="text-end">{{ tr('actions') }}</th></tr></thead>
            <tbody>
              <tr v-for="row in filteredPolicies" :key="row.id" :data-policy-row="row.id">
                <td><span class="provider-name">{{ policyName(row) }}</span></td>
                <td>{{ row.type === 'ssh' ? 'SSH' : 'DB' }}</td>
                <td>
                  <div class="policy-mode-cell">
                    <span>{{ policyMode(row) }}</span>
                    <i v-if="policyHighRisk(row).length" class="bi bi-exclamation-triangle-fill policy-risk-icon" :title="highRiskTitle(row)" :aria-label="highRiskTitle(row)"></i>
                  </div>
                </td>
                <td><span class="policy-source-tag" :class="row.preset ? 'is-preset' : 'is-custom'">{{ tr(row.preset ? 'preset' : 'custom') }}</span></td>
                <td>{{ policyRefs(row.id) }}</td>
                <td class="text-end provider-actions-cell"><ProviderRowActions :menu-label="tr('actions')" :items="rowItems(row)" @select="select(row, $event)" /></td>
              </tr>
              <tr v-if="!filteredPolicies.length"><td colspan="6" class="provider-state-cell text-center">{{ query.trim() ? tr('noMatches') : tr('noPolicies') }}</td></tr>
            </tbody>
          </table>
        </div>
      </div>
      <div v-else-if="tab === 'permissions'" id="remote-panel-permissions" role="tabpanel" aria-labelledby="remote-tab-permissions">
        <McpToolPermissions
          :tool-permissions="state.toolPermissions"
          :view-tunnels-default-pending="Boolean(state.viewTunnelsDefaultPending)"
          :running="state.running"
          :load-status="gatewayLoadStatus"
          :saving-key="permissionSavingKey"
          :saved-refresh-failed="permissionSavedRefreshFailed"
          @toggle="toggleToolPermission"
          @retry-refresh="retryGatewayLoad"
        />
      </div>
      <div v-else id="remote-panel-mcp" role="tabpanel" aria-labelledby="remote-tab-mcp" class="provider-stack">
        <div v-if="defaultsError" class="gateway-error-banner mcp-policy-warning" role="alert">
          <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
          <div class="gateway-error-banner-body">{{ tr('mcpPolicyWarning') }}</div>
          <button type="button" class="btn btn-sm btn-outline-danger flex-shrink-0" @click="selectTab('policies')">{{ tr('policies') }}</button>
        </div>
        <section class="provider-card remote-mcp-card">
          <CardHeader title="MCP Server">
            <template #status>
              <span class="mcp-status" :class="mcpStatusClass" role="status">
                <span class="mcp-status-dot" aria-hidden="true"></span>{{ mcpStatusLabel }}
              </span>
            </template>
            <div class="mcp-enable-control">
              <label for="mcp-enabled" class="mb-0">{{ tr('enableMcp') }}</label>
              <div class="form-check form-switch m-0">
                <input id="mcp-enabled" class="form-check-input" type="checkbox" :checked="mcpEnabled"
                  :disabled="busy || mcpStarting" :aria-describedby="!state.running && !mcpEnabled && !mcpStarting ? 'mcp-hint' : undefined" @change="toggleMCP">
              </div>
            </div>
          </CardHeader>
          <div class="remote-mcp-fields">
            <div v-if="mcpRecoveryFailed" class="gateway-error-banner mcp-recovery-banner" data-testid="mcp-recovery-banner" role="alert">
              <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
              <div class="gateway-error-banner-body">{{ mcpRecoveryErrorText }}</div>
              <button type="button" class="btn btn-sm btn-outline-danger flex-shrink-0" data-testid="mcp-retry-btn" :disabled="busy || mcpStarting" @click="retryMCP">{{ tr('retryDefaults') }}</button>
            </div>
            <p v-else-if="!state.running && !mcpStarting" id="mcp-hint" class="text-body-secondary mb-0">{{ isMacOS ? tr('mcpStoppedHintMac') : tr('mcpStoppedHint') }}</p>
            <div class="remote-pair">
              <label class="remote-field"><span>{{ tr('listenHost') }}</span><input class="form-control form-control-sm" value="127.0.0.1" readonly aria-label="127.0.0.1"></label>
              <label class="remote-field remote-port"><span>{{ tr('port') }}</span><input v-model.number="port" type="number" min="1024" max="65535" required :disabled="state.running || busy || mcpStarting" class="form-control form-control-sm" @input="portDirty = true"></label>
            </div>
            <div ref="summaryRowRef" tabindex="-1" class="mcp-access-row" data-testid="mcp-access-summary">
              <template v-if="gatewayLoadStatus === 'error'">
                <span class="mcp-access-summary-text">{{ t('app.tunnels.agent.stateUnknown') }}</span>
                <span class="mcp-access-guide">{{ tr('mcpAccessHint') }}</span>
              </template>
              <template v-else-if="allowedSummary.total > 0">
                <i18n-t keypath="gateway.mcpAccessSummarySlots" tag="span" class="mcp-access-summary-text">
                  <template #total>{{ allowedSummary.total }}</template>
                  <template #ssh>
                    <button
                      v-if="allowedSummary.ssh > 0"
                      type="button"
                      class="btn btn-link btn-sm mcp-summary-link"
                      data-testid="summary-ssh-btn"
                      :aria-label="t('gateway.mcpAccessViewSsh', { count: allowedSummary.ssh })"
                      @click="openCategoryModal('ssh', $event)"
                    >{{ t('gateway.mcpAccessSshCount', { count: allowedSummary.ssh }) }}</button>
                    <span v-else>{{ t('gateway.mcpAccessSshCount', { count: 0 }) }}</span>
                  </template>
                  <template #database>
                    <button
                      v-if="allowedSummary.database > 0"
                      type="button"
                      class="btn btn-link btn-sm mcp-summary-link"
                      data-testid="summary-database-btn"
                      :aria-label="t('gateway.mcpAccessViewDatabase', { count: allowedSummary.database })"
                      @click="openCategoryModal('database', $event)"
                    >{{ t('gateway.mcpAccessDatabaseCount', { count: allowedSummary.database }) }}</button>
                    <span v-else>{{ t('gateway.mcpAccessDatabaseCount', { count: 0 }) }}</span>
                  </template>
                </i18n-t>
                <span class="mcp-access-guide">{{ tr('mcpAccessHint') }}</span>
              </template>
              <span v-else class="mcp-access-guide">{{ tr('mcpAccessEmpty') }}</span>
            </div>
            <p v-if="gatewayLoadStatus !== 'error' && pendingAllowedCount > 0 && !state.running" class="mcp-access-guide mb-0" data-testid="mcp-verification-pending-hint">{{ tr('mcpVerificationPendingHint') }}</p>
            <div v-if="gatewayLoadStatus !== 'error' && state.toolPermissions && visibleSummary.total > 0 && visibleSummary.visibleTotal < visibleSummary.total" class="mcp-access-restricted" data-testid="mcp-access-restricted">
              <span>{{ visibleSummary.visibleTotal === 0 ? t('gateway.toolPermissions.serviceRemoteAllDisabled', { total: visibleSummary.total }) : t('gateway.toolPermissions.serviceRemotePartial', { total: visibleSummary.total, visible: visibleSummary.visibleTotal }) }}</span>
              <button type="button" class="btn btn-link btn-sm mcp-access-perm-link" @click="selectTab('permissions')">{{ tr('permissions') }}</button>
            </div>
            <template v-if="state.running">
              <div class="remote-field"><span>{{ tr('token') }}</span><div class="remote-inline remote-token-row">
                <div class="remote-token-input">
                  <input class="form-control form-control-sm remote-mono" :value="tokenVisible ? token : '••••••••••••••••••••••'" autocapitalize="none" autocorrect="off" :type="tokenVisible ? 'text' : 'password'" readonly autocomplete="off" spellcheck="false" :aria-label="tr('token')">
                  <div class="remote-token-actions">
                    <IconActionButton button-class="btn-link remote-token-icon" :title="t(tokenVisible ? 'secret.hide' : 'secret.show')" :aria-label="t(tokenVisible ? 'secret.hide' : 'secret.show')" :aria-pressed="tokenVisible" :icon-class="tokenVisible ? 'bi-eye-slash' : 'bi-eye'" :disabled="busy" @click="revealToken"/>
                    <CopyIconButton button-class="btn-link remote-token-icon" :key="rotationVersion" :copy-action="copyToken" :disabled="busy" @error="error = $event"/>
                  </div>
                </div>
                <button type="button" class="btn btn-sm btn-outline-secondary" :disabled="busy"
                  :aria-expanded="confirmRotation" aria-controls="confirm-mcp-rotation" @click="requestRotation">
                  {{ tr(rotating ? 'rotating' : 'rotate') }}
                </button>
              </div></div>
              <div v-if="confirmRotation" id="confirm-mcp-rotation" class="rotation-confirm d-flex align-items-center flex-wrap gap-2"
                @keydown.esc="confirmRotation = false">
                <span role="alert" class="flex-grow-1">{{ tr('confirmRotate') }}</span>
                <button type="button" class="btn btn-sm btn-outline-secondary" @click="confirmRotation = false">{{ tr('cancel') }}</button>
                <button type="button" class="btn btn-sm btn-danger" :disabled="busy" @click="rotate">{{ tr('rotate') }}</button>
              </div>
              <div v-if="rotated" class="small text-success" role="status">{{ tr('rotated') }}</div>
              <div class="remote-field"><span>MCP URL</span><div class="remote-inline"><span class="remote-url">{{ mcpURL }}</span><CopyIconButton :value="mcpURL" @error="error = $event"/></div></div>
            </template>
          </div>
        </section>
        <section v-if="state.running" class="provider-card remote-mcp-card">
          <CardHeader :title="tr('agentAccess')">
            <div class="btn-group btn-group-sm" role="group" :aria-label="tr('format')">
              <button v-for="mode in ['json','prompt']" :key="mode" type="button" class="btn" :class="configMode === mode ? 'btn-primary' : 'btn-outline-secondary'" :aria-pressed="configMode === mode" @click="configMode = mode">{{ mode === 'json' ? 'JSON' : tr('agentPrompt') }}</button>
            </div>
          </CardHeader>
          <div class="remote-agent-body">
            <div class="remote-config-box">
              <div class="remote-config-toolbar"><span>{{ configMode === 'json' ? 'JSON' : 'Prompt' }}</span><CopyIconButton :key="configMode + rotationVersion" :copy-action="copyConfig" :disabled="busy" @error="error = $event"/></div>
              <pre class="remote-config-text">{{ configMode === 'json' ? copyPreview : prompt }}</pre>
            </div>
            <div class="remote-hint">{{ tr(configMode === 'json' ? 'jsonHint' : 'promptHint') }} {{ tr('guideSkillNote') }}</div>
          </div>
        </section>
      </div>
    </template>
    <AllowedResourcesModal
      :show="Boolean(allowedModalCategory)"
      :custom-title="modalAllowedTitle"
      :empty-text="modalAllowedEmpty"
      title-id="mcp-allowed-resources-title"
      :resources="modalAllowedResources"
      :policies="policies"
      :busy-ids="rowBusyIds"
      :row-errors="rowErrors"
      :format-error="formatDefaultsError"
      @close="closeCategoryModal"
      @deny="denyAllowedResource"
      @edit-resource="editAllowedResource"
    />
    <Teleport to="body">
      <div v-if="editor" class="overlay remote-dialog" role="dialog" aria-modal="true" :aria-label="tr(editor.kind)"
        @keydown.esc.stop="editorEscape">
        <div class="dialog-card dialog-large compact-dialog remote-editor" :class="{ 'remote-policy-wide': isReadonlyGroupPolicy }"><form class="remote-editor-form" @submit.prevent="save()">
          <div class="dialog-head"><h3 class="dialog-title">{{ editorTitle }}</h3></div>
          <div class="fields">
            <div v-if="error" class="gateway-error-banner" role="alert">
              <i class="bi bi-exclamation-circle gateway-error-banner-icon" aria-hidden="true"></i>
              <div class="gateway-error-banner-body">{{ formatDefaultsError(error) }}</div>
              <IconActionButton button-class="tunnel-error-copy-btn" :title="t('app.common.close')" :aria-label="t('app.common.close')" icon-class="bi-x-lg" @click="error = ''" />
            </div>
            <div v-if="editor.viewOnly" class="policy-notice" role="note">
              <i class="bi bi-lock me-1" aria-hidden="true"></i>{{ tr('presetReadonlyNotice') }}
            </div>
            <div v-if="editor.kind === 'policies'" class="policy-meta-row">
              <label class="policy-meta-field"><span>{{ tr('name') }}</span><input v-model="editor.form.name" type="text" required maxlength="100" class="form-control form-control-sm"
                :disabled="editor.viewOnly || busy" autocapitalize="none" autocorrect="off" spellcheck="false"></label>
              <div class="policy-meta-field"><span>{{ tr('type') }}</span><BootstrapSelect v-model="editor.form.type" :disabled="busy || editor.viewOnly || !!editor.form.id" @change="changePolicyType" :options="[{value:'ssh',label:'SSH'},{value:'sql',label:'DB'}]"/></div>
              <div class="policy-meta-field"><span>{{ tr('mode') }}</span><BootstrapSelect v-model="editor.form.mode" :disabled="busy || editor.viewOnly || legacyAllowlist" @change="changePolicyMode" :options="policyModeOptions"/></div>
            </div>
            <label v-else>{{ tr('name') }}<input v-model="editor.form.name" type="text" required maxlength="100" class="form-control form-control-sm"
              :disabled="editor.viewOnly || busy" autocapitalize="none" autocorrect="off" spellcheck="false"></label>
            <template v-if="editor.kind === 'policies'">
              <p v-if="legacyAllowlist" class="policy-notice policy-legacy-notice mb-0" role="note">
                <i class="bi bi-clock-history me-1" aria-hidden="true"></i>{{ tr('allowlistLegacyNotice') }}
              </p>
              <template v-if="isReadonlyGroupPolicy">
                <section class="remote-rule-card">
                  <div class="remote-rule-heading">
                    <strong>{{ tr('systemGroups') }}</strong>
                    <span>{{ t('gateway.groupsEnabled', { enabled: editor.form.enabledGroups.length, total: activeReadonlyGroups.length }) }}</span>
                    <span class="policy-preset-pill">{{ tr('preset') }}</span>
                  </div>
                  <p class="remote-hint remote-section-hint">{{ tr('systemGroupsHint') }}</p>
                  <div class="remote-rule-table-wrap">
                    <table class="remote-rule-table">
                      <thead><tr><th>{{ tr('category') }}</th><th>{{ tr('allowedCommands') }}</th><th>{{ tr('status') }}</th><th v-if="!editor.viewOnly" class="text-end">{{ tr('actions') }}</th></tr></thead>
                      <tbody><tr v-for="group in activeReadonlyGroups" :key="group.id" :data-command-group="group.id">
                        <td>{{ tr('group_' + group.id) }}</td>
                        <td class="remote-rule-commands" :class="{ 'text-body-secondary': !groupEnabled(group.id) }">
                          <span class="policy-command-count">{{ t('gateway.commandsCount', { count: group.commands.split(',').length }) }}</span>{{ group.commands }}
                          <div v-if="editor.form.customCommands[group.id]?.length" class="remote-custom-commands">+ {{ editor.form.customCommands[group.id].join(', ') }}</div>
                        </td>
                        <td><span class="status-badge" :class="groupEnabled(group.id) ? 'running' : 'stopped'">{{ tr(groupEnabled(group.id) ? 'enabled' : 'disabled') }}</span></td>
                        <td v-if="!editor.viewOnly" class="text-end"><IconActionButton :button-class="groupEnabled(group.id) ? 'btn-outline-danger' : 'btn-outline-success'"
                          :title="tr(groupEnabled(group.id) ? 'disable' : 'enable')" :aria-label="tr(groupEnabled(group.id) ? 'disable' : 'enable') + ' ' + tr('group_' + group.id)"
                          :icon-class="groupEnabled(group.id) ? 'bi-pause-fill' : 'bi-power'" :disabled="busy" @click="toggleGroup(group.id)"/></td>
                      </tr></tbody>
                    </table>
                  </div>
                </section>
                <section class="remote-rule-card remote-category-card" data-section="custom-categories">
                  <div class="remote-rule-heading">
                    <strong>{{ tr('customCategories') }}</strong>
                    <span>{{ t('gateway.categoriesCount', { count: editor.form.customCategories.length }) }}</span>
                    <button v-if="!editor.viewOnly" type="button" class="btn btn-sm btn-outline-primary ms-auto policy-add-category" data-testid="add-policy-category"
                      :disabled="busy || editor.form.customCategories.length >= 50" @click="openCategoryDialog()">
                      <i class="bi bi-plus-lg me-1" aria-hidden="true"></i>{{ tr('addCategory') }}
                    </button>
                  </div>
                  <p class="remote-hint remote-section-hint">{{ tr('customCategoriesHint') }}</p>
                  <div v-if="!editor.form.customCategories.length" class="policy-category-empty">{{ tr('noCustomCategories') }}</div>
                  <div v-else class="remote-rule-table-wrap policy-category-wrap">
                    <table class="remote-rule-table policy-category-table">
                      <thead><tr><th>{{ tr('categoryName') }}</th><th>{{ tr('categoryCommands') }}</th><th v-if="!editor.viewOnly" class="text-end">{{ tr('actions') }}</th></tr></thead>
                      <tbody>
                        <tr v-for="category in editor.form.customCategories" :key="category.key" :data-policy-category="category.key">
                          <td>{{ category.name }}</td>
                          <td class="remote-rule-commands">
                            {{ category.commands.join(', ') }}
                            <div v-if="categoryRiskList(category).length" class="policy-high-risk-inline">
                              <i class="bi bi-exclamation-triangle-fill" aria-hidden="true"></i>
                              {{ tr('highRiskShort') }} · {{ categoryRiskList(category).join(', ') }}
                            </div>
                          </td>
                          <td v-if="!editor.viewOnly" class="text-end">
                            <div class="d-flex justify-content-end gap-1">
                              <IconActionButton button-class="btn-outline-secondary" :title="tr('editCategory')" :aria-label="tr('editCategory') + ' ' + category.name" icon-class="bi-pencil" :disabled="busy" @click="openCategoryDialog(category)"/>
                              <IconActionButton button-class="btn-outline-danger" :title="tr('deleteCategory')" :aria-label="tr('deleteCategory') + ' ' + category.name" icon-class="bi-trash" :disabled="busy" @click="pendingDeleteCategory = category"/>
                            </div>
                          </td>
                        </tr>
                      </tbody>
                    </table>
                  </div>
                  <div v-if="pendingDeleteCategory" class="policy-delete-confirm" role="alertdialog" :aria-label="tr('deleteCategory')">
                    <div class="policy-delete-text">{{ t('gateway.confirmDeleteCategory', { name: pendingDeleteCategory.name, count: pendingDeleteCategory.commands.length }) }}</div>
                    <div class="policy-command-list">
                      <code v-for="cmd in pendingDeleteCategory.commands" :key="cmd" class="policy-command-chip">{{ cmd }}</code>
                    </div>
                    <div class="d-flex justify-content-end gap-2 mt-2">
                      <button type="button" class="btn btn-outline-secondary btn-sm" @click="pendingDeleteCategory = null">{{ tr('cancel') }}</button>
                      <button type="button" class="btn btn-danger btn-sm" data-testid="confirm-delete-category" @click="confirmDeleteCategory">{{ tr('delete') }}</button>
                    </div>
                  </div>
                  <div v-if="editor.form.customCategories.length" class="policy-risk-box">
                    <div><i class="bi bi-shield-exclamation me-1" aria-hidden="true"></i>{{ tr('customNotVerified') }}</div>
                    <div v-if="editorHighRisk.length" class="policy-high-risk-line" role="alert">{{ t('gateway.highRiskWarning', { commands: editorHighRisk.join(', ') }) }}</div>
                  </div>
                </section>
                <section class="remote-rule-card remote-combinations">
                  <div class="remote-rule-heading"><strong>{{ tr('commandComposition') }}</strong></div>
                  <div v-for="item in [{ key: 'allowPipeline', label: 'allowPipeline', hint: 'pipelineHint' }, { key: 'allowGlob', label: 'allowGlob', hint: 'globHint' }, { key: 'allowStderrMerge', label: 'allowStderrMerge', hint: 'stderrHint' }]" :key="item.key" class="remote-combination-row">
                    <div><span>{{ tr(item.label) }}</span><small>{{ tr(item.hint) }}</small></div>
                    <div class="form-check form-switch m-0"><input v-model="editor.form[item.key]" type="checkbox" class="form-check-input" :aria-label="tr(item.label)" :disabled="busy || editor.viewOnly"></div>
                  </div>
                </section>
                <p class="remote-hint mt-0 mb-0">{{ tr('readonlyWarning') }}</p>
              </template>
              <p v-if="editor.form.type === 'ssh' && editor.form.mode === 'unrestricted'" class="text-danger mb-0">{{ tr('unrestrictedWarning') }}</p>
              <label v-if="editor.form.type === 'ssh' && editor.form.mode === 'allowlist'">{{ tr('rules') }}<textarea v-model="editor.form.rulesText" rows="5" required :disabled="editor.viewOnly || busy"
                class="form-control form-control-sm" autocapitalize="none" autocorrect="off" spellcheck="false"></textarea></label>
            </template>
          </div>
          <div v-if="pendingSharedSave && !editor.viewOnly" class="policy-shared-confirm" role="alertdialog" aria-live="assertive">
            <div class="policy-shared-text">{{ t('gateway.confirmSharedSave', { count: sharedResources.length }) }}</div>
            <div class="policy-command-list">
              <span v-for="resource in sharedResources" :key="resource.id" class="policy-server-chip">{{ resource.name }}</span>
            </div>
            <div class="d-flex justify-content-end gap-2 mt-2">
              <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="pendingSharedSave = false">{{ tr('cancel') }}</button>
              <button type="button" class="btn btn-primary btn-sm" data-testid="confirm-shared-save" :disabled="busy" @click="save">{{ tr('confirmSharedSaveAction') }}</button>
            </div>
          </div>
          <div class="tunnel-dialog-footer remote-editor-footer">
            <template v-if="editor.viewOnly">
              <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="closeEditor">{{ tr('cancel') }}</button>
              <div class="ms-auto d-flex gap-2">
                <button type="button" class="btn btn-primary btn-sm" data-testid="copy-preset-policy" :disabled="busy" @click="copyPreset"><i class="bi bi-copy me-1" aria-hidden="true"></i>{{ tr('copyAsCustom') }}</button>
              </div>
            </template>
            <template v-else>
              <div class="ms-auto d-flex gap-2">
                <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="closeEditor">{{ tr('cancel') }}</button>
                <button class="btn btn-primary btn-sm" :disabled="busy">{{ tr('save') }}</button>
              </div>
            </template>
          </div>
        </form></div>
      </div>
      <div v-if="categoryDialog" class="policy-category-overlay" role="dialog" aria-modal="true" :aria-label="tr(categoryDialog.id ? 'editCategory' : 'addCategory')" @keydown.esc.stop="closeCategoryDialog">
        <div class="dialog-card policy-category-dialog">
          <form @submit.prevent="confirmCategory()">
            <div class="dialog-head"><h3 class="dialog-title">{{ tr(categoryDialog.id ? 'editCategory' : 'addCategory') }}</h3></div>
            <div class="policy-category-body">
              <label class="policy-category-field">
                <span>{{ tr('categoryName') }}</span>
                <input id="policy-category-name" v-model="categoryDialog.name" type="text" maxlength="50" class="form-control form-control-sm" :placeholder="tr('categoryNamePlaceholder')" autocapitalize="none" autocorrect="off" spellcheck="false">
              </label>
              <label class="policy-category-field">
                <span>{{ tr('categoryCommands') }}</span>
                <textarea id="policy-category-commands" v-model="categoryDialog.text" rows="6" class="form-control form-control-sm remote-mono" :placeholder="tr('categoryCommandsPlaceholder')" autocapitalize="none" autocorrect="off" spellcheck="false"></textarea>
              </label>
              <p class="remote-hint mb-0">{{ tr('categoryCommandsHint') }}</p>
              <p class="remote-hint mb-0">{{ tr('categoryRiskHint') }}</p>
              <div v-if="categoryErrorList.length" class="policy-category-errors" role="alert">
                <div v-for="(item, index) in categoryErrorList" :key="index" class="policy-category-error">
                  <i class="bi bi-exclamation-circle me-1" aria-hidden="true"></i>{{ categoryErrorMessage(item) }}
                </div>
              </div>
              <div v-if="categoryCheck?.highRisk?.length" class="policy-risk-box" role="status">{{ t('gateway.highRiskWarning', { commands: categoryCheck.highRisk.join(', ') }) }}</div>
              <div v-if="categoryCheck?.commands?.length && !categoryErrorList.some(item => item.type === 'invalidLine')" class="policy-category-preview">
                <span class="policy-category-preview-label">{{ tr('categoryCommands') }} · {{ categoryCheck.commands.length }}</span>
                <code v-for="cmd in categoryCheck.commands" :key="cmd" class="policy-command-chip">{{ cmd }}</code>
              </div>
            </div>
            <div class="tunnel-dialog-footer remote-editor-footer">
              <div class="ms-auto d-flex gap-2">
                <button type="button" class="btn btn-outline-secondary btn-sm" :disabled="busy" @click="closeCategoryDialog">{{ tr('cancel') }}</button>
                <button class="btn btn-primary btn-sm" data-testid="confirm-policy-category" :disabled="busy">{{ tr('confirmGroup') }}</button>
              </div>
            </div>
          </form>
        </div>
      </div>
      <div v-if="pendingDelete" class="overlay action-confirm-overlay" @keydown.esc.stop="!busy && (pendingDelete = null)">
        <div class="dialog-card compact-dialog action-confirm-dialog" role="alertdialog" aria-modal="true" aria-labelledby="gateway-delete-title" aria-describedby="gateway-delete-message">
          <div class="dialog-head">
            <h3 id="gateway-delete-title" class="dialog-title">{{ t('app.common.confirm') }}</h3>
          </div>
          <div class="dialog-body">
            <p id="gateway-delete-message" class="action-dialog-message mb-0">{{ tr('confirmDelete') }} {{ pendingDelete.row.name }}</p>
          </div>
          <div class="dialog-footer">
            <button type="button" class="btn btn-outline-secondary" :disabled="busy" @click="pendingDelete = null">{{ tr('cancel') }}</button>
            <button type="button" class="btn btn-danger" data-testid="confirm-gateway-delete" :disabled="busy" @click="confirmDeleteItem">{{ tr('delete') }}</button>
          </div>
        </div>
      </div>
    </Teleport>
  </section>
</template>

<style scoped>
.gateway .provider-resource-card { min-height: 280px; }
.gateway-tabs-bar { display: flex; align-items: center; justify-content: space-between; gap: 12px; border-bottom: 1px solid var(--lt-border); }
.gateway-tabs-bar .provider-tabs { border-bottom: 0; margin-bottom: 0; flex: 1; min-width: 0; }
.gateway-loading-state { display: flex; align-items: center; gap: 8px; padding: 16px 14px; color: var(--lt-muted); font-size: 13px; }
.gateway-error-banner { display: flex; align-items: flex-start; gap: 8px; padding: 8px 12px; border: 1px solid var(--lt-danger-border); border-radius: var(--lt-radius-md); background: var(--lt-danger-bg); color: var(--lt-danger-ink); font-size: 13px; line-height: 1.45; }
.gateway-card-error-banner { margin: 10px 14px 0; align-items: center; }
.gateway-error-banner-icon { flex: none; margin-top: 2px; font-size: 14px; line-height: 1; }
.gateway-error-banner-body { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.gateway-error-banner-detail { display: block; margin-top: 2px; font-size: 12px; opacity: 0.9; }
.gateway-error-banner :deep(.icon-btn) { width: 24px; min-width: 24px; height: 24px; padding: 0; }
.gateway-error-banner :deep(.action-icon) { font-size: 12px; }
.gateway .provider-table td { overflow-wrap: anywhere; }
.gateway .provider-table .provider-actions-cell { overflow: visible; }
.policy-mode-cell { display: flex; align-items: center; gap: 5px; }
.policy-risk-icon { color: var(--lt-warning-ink); font-size: 12px; }
.policy-meta-row { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) minmax(0, 1fr); gap: 10px; align-items: end; }
.fields .policy-meta-field { display: grid; grid-template-columns: minmax(0, 1fr); gap: 4px; align-items: center; min-width: 0; font-size: 13px; color: var(--lt-muted); }
.policy-meta-field > span { font-size: 12px; line-height: 1.4; }
@media (max-width: 560px) { .policy-meta-row { grid-template-columns: minmax(0, 1fr); } }
.policy-source-tag { display: inline-flex; align-items: center; padding: 1px 7px; border: 1px solid var(--lt-border); border-radius: 999px; font-size: 11px; line-height: 18px; white-space: nowrap; color: var(--lt-muted); background: var(--lt-surface-soft); }
.policy-source-tag.is-preset { color: var(--lt-ink); }
.policy-source-tag.is-custom { border-color: var(--lt-warning-border); color: var(--lt-warning-ink); background: var(--lt-warning-bg); }
.remote-mcp-card { padding: 12px 14px; }
.remote-mcp-card :deep(.lt-card-header) { margin: 0; padding: 0 0 10px; border-bottom: 1px solid var(--lt-border); }
.mcp-enable-control { display:flex; align-items:center; gap:8px; font-size:13px; line-height:20px; }
.mcp-enable-control .form-switch { flex-shrink:0; }
.mcp-status { display:inline-flex; align-items:center; gap:6px; font-size:12px; color:var(--lt-muted); }
.mcp-status-dot { width:6px; height:6px; border-radius:50%; background:currentColor; }
.mcp-status.running .mcp-status-dot { background:var(--lt-positive-ink); }
.mcp-status.starting .mcp-status-dot { background:var(--lt-warning-ink, #d97706); }
.mcp-status.failed { color:var(--lt-danger-ink, #dc2626); }
.mcp-status.failed .mcp-status-dot { background:var(--lt-danger-ink, #dc2626); }
.mcp-recovery-banner { margin:0; }
.remote-mcp-fields { display: grid; gap: 10px; padding-top: 12px; }
.mcp-policy-warning { align-items: center; }
.mcp-access-row { display: flex; align-items: baseline; justify-content: space-between; flex-wrap: wrap; gap: 4px 12px; font-size: 13px; line-height: 1.45; outline: none; }
.mcp-access-summary-text { color: var(--lt-ink); }
.mcp-summary-link { padding: 0; font-size: inherit; line-height: inherit; vertical-align: baseline; color: var(--lt-accent-ink); text-decoration: none; }
.mcp-summary-link:hover, .mcp-summary-link:focus-visible { text-decoration: underline; }
.mcp-access-guide { color: var(--lt-muted); font-size: 12px; }
.mcp-access-restricted { display: flex; align-items: baseline; flex-wrap: wrap; gap: 4px 8px; font-size: 12px; color: var(--lt-warning-ink); }
.mcp-access-perm-link { padding: 0; font-size: 12px; line-height: inherit; color: var(--lt-accent-ink); text-decoration: none; }
.mcp-access-perm-link:hover, .mcp-access-perm-link:focus-visible { text-decoration: underline; }
.remote-pair { display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, 1fr); gap: 16px; }
.remote-field { display: grid; grid-template-columns: 90px minmax(0, 1fr); align-items: center; gap: 8px; min-width: 0; }
.remote-field > span:first-child { color: var(--lt-muted); font-size: 13px; }
.remote-port { grid-template-columns: 56px minmax(0, 1fr); }
.remote-inline { display: flex; align-items: center; gap: 8px; min-width: 0; }
.remote-inline input { min-width: 0; }
.remote-inline > button { flex-shrink: 0; white-space: nowrap; }
.rotation-confirm { background: var(--lt-surface-soft); border: 1px solid var(--lt-border); border-radius: 4px; padding: 8px 10px; font-size: 13px; }
.remote-token-input { position: relative; flex: 1; min-width: 0; }
.remote-token-input .form-control { padding-right: 4.75rem; }
.remote-token-input .form-control::-ms-reveal { display: none; }
.remote-token-actions { position: absolute; right: 0.25rem; top: 50%; transform: translateY(-50%); display: flex; align-items: center; gap: 0; }
.remote-token-actions :deep(.remote-token-icon) { border: 0; background: transparent; color: var(--bs-secondary-color); text-decoration: none; }
.remote-token-actions :deep(.remote-token-icon:hover) { color: var(--lt-ink); }
.remote-url { flex: 1; overflow-wrap: anywhere; color: var(--lt-ink); font-size: 13px; }
.remote-agent-body { padding-top: 12px; }
.remote-config-box { border: 1px solid var(--lt-border); background: var(--lt-surface-soft); border-radius: var(--lt-radius-sm, 4px); overflow: hidden; }
.remote-config-toolbar { display: flex; align-items: center; justify-content: space-between; padding: 4px 10px; color: var(--lt-muted); font-size: 12px; }
.remote-config-text { height: 220px; margin: 0; padding: 4px 10px 10px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; color: var(--lt-ink); font-size: 12px; line-height: 1.55; }
.remote-hint { margin-top: 8px; font-size: 12px; color: var(--lt-muted); }
.remote-mono { font-family: monospace; }
.remote-editor { width: min(680px, 94vw); }
.remote-policy-wide { width: min(860px, 94vw); }
.remote-rule-card { min-width: 0; border: 1px solid var(--lt-border); border-radius: var(--lt-radius-md); overflow: hidden; }
.remote-rule-heading { display: flex; align-items: center; gap: 8px; padding: 8px 10px; font-size: 13px; }
.remote-rule-heading span { font-size: 12px; color: var(--lt-muted); }
.remote-section-hint { margin: 0; padding: 0 10px 8px; }
.policy-preset-pill { padding: 1px 6px; border: 1px solid var(--lt-border); border-radius: 999px; line-height: 16px; }
.remote-rule-table-wrap { max-height: 328px; overflow: auto; }
/* Keep the top border with the sticky header so WebKit covers the scrolling rows. */
.remote-rule-table { border-collapse: separate; border-spacing: 0; width: 100%; min-width: 530px; font-size: 12px; }
.remote-rule-table th { position: sticky; top: 0; z-index: 1; color: var(--lt-muted); background: var(--lt-surface-soft); font-weight: 500; }
.remote-rule-table th, .remote-rule-table td { padding: 5px 10px; border-top: 1px solid var(--lt-border); vertical-align: middle; }
.remote-rule-table th:first-child, .remote-rule-table td:first-child { width: 118px; white-space: nowrap; }
.remote-rule-table th:nth-child(3), .remote-rule-table td:nth-child(3) { width: 76px; white-space: nowrap; }
.remote-rule-table th:last-child, .remote-rule-table td:last-child { width: 85px; }
.remote-custom-commands { color: var(--bs-primary); overflow-wrap: anywhere; }
.remote-rule-table :deep(.icon-btn) { width: 28px; height: 28px; min-width: 28px; }
.remote-rule-commands { overflow-wrap: anywhere; }
.policy-command-count { display: inline-block; margin-right: 6px; padding: 0 5px; border: 1px solid var(--lt-border); border-radius: 4px; font-size: 11px; line-height: 16px; color: var(--lt-muted); }
.policy-add-category { height: 26px; padding: 0 8px; display: inline-flex; align-items: center; font-size: 12px; white-space: nowrap; }
.policy-category-empty { padding: 10px; border-top: 1px solid var(--lt-border); font-size: 12px; color: var(--lt-muted); }
.policy-category-table { min-width: 420px; }
.policy-category-table th:first-child, .policy-category-table td:first-child { width: 30%; white-space: normal; }
.policy-category-table th:nth-child(3), .policy-category-table td:nth-child(3) { width: 78px; }
.policy-high-risk-inline { margin-top: 3px; font-size: 11px; color: var(--lt-warning-ink); }
.policy-delete-confirm { margin: 8px 10px 10px; padding: 8px 10px; border: 1px solid var(--lt-warning-border); border-radius: var(--lt-radius-sm); background: var(--lt-warning-bg); font-size: 12px; }
.policy-delete-text { color: var(--lt-ink); }
.policy-command-list { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 6px; }
.policy-command-chip, .policy-server-chip { display: inline-block; padding: 1px 6px; border: 1px solid var(--lt-border); border-radius: 4px; background: var(--lt-surface); font-size: 11px; line-height: 18px; overflow-wrap: anywhere; }
.policy-command-chip { font-family: monospace; }
.policy-server-chip { font-size: 12px; }
.policy-risk-box { margin: 8px 10px 10px; padding: 7px 9px; border: 1px solid var(--lt-warning-border); border-radius: var(--lt-radius-sm); background: var(--lt-warning-bg); color: var(--lt-warning-ink); font-size: 12px; line-height: 1.5; }
.policy-high-risk-line { margin-top: 4px; font-weight: 600; }
.policy-notice { padding: 8px 10px; border: 1px solid var(--lt-border); border-radius: var(--lt-radius-sm); background: var(--lt-surface-soft); color: var(--lt-muted); font-size: 12px; line-height: 1.5; }
.remote-combination-row { display: flex; align-items: center; gap: 10px; justify-content: space-between; padding: 7px 10px; border-top: 1px solid var(--lt-border); font-size: 13px; }
.remote-combination-row small { display: block; color: var(--lt-muted); font-size: 11px; }
.remote-combination-row .form-check { flex-shrink: 0; }
.remote-editor-form { display: flex; flex-direction: column; min-height: 0; max-height: 90vh; }
.fields { display: grid; grid-auto-rows: max-content; gap: 12px; overflow-y: auto; padding: 14px 1rem 16px; min-height: 0; }
.fields label { display: grid; grid-template-columns: 112px minmax(0, 1fr); align-items: center; gap: 8px; font-size: 13px; color: var(--lt-muted); min-width: 0; }
.fields label:has(textarea) { align-items: start; padding-top: 0; }
.fields label > textarea { min-width: 0; }
.fields input:not([type=checkbox]), .fields select { min-width: 0; }
.short-fields { display: flex; flex-wrap: wrap; gap: 10px 16px; }
.short-fields label { grid-template-columns: auto 5rem; }
.short-fields label:first-child { grid-template-columns: 112px 5rem; }
.remote-editor-footer { display: flex; align-items: center; }
.policy-shared-confirm { margin: 0 1rem 10px; padding: 9px 11px; border: 1px solid var(--lt-warning-border); border-radius: var(--lt-radius-sm); background: var(--lt-warning-bg); font-size: 12px; }
.policy-shared-text { color: var(--lt-ink); line-height: 1.5; }
.policy-category-overlay { position: fixed; inset: 0; z-index: 1100; display: grid; place-items: center; padding: 16px; background: var(--lt-overlay-bg); }
.policy-category-dialog { width: min(520px, 94vw); max-height: 90vh; display: flex; flex-direction: column; overflow: hidden; }
.policy-category-dialog form { display: flex; flex-direction: column; min-height: 0; }
.policy-category-body { display: grid; grid-auto-rows: max-content; gap: 10px; padding: 12px 16px 14px; overflow-y: auto; min-height: 0; }
.policy-category-field { display: grid; gap: 4px; font-size: 13px; color: var(--lt-muted); }
.policy-category-field > span { color: var(--lt-ink); font-weight: 600; }
.policy-category-field textarea { resize: vertical; min-height: 112px; }
.policy-category-field .form-control, .policy-category-field .form-control:focus { background: var(--lt-input-bg); color: var(--lt-ink); border-color: var(--lt-input-border); }
.policy-category-field .form-control:focus { border-color: var(--lt-input-focus-border); box-shadow: 0 0 0 0.2rem var(--lt-input-focus-ring); }
.fields input:not([type=checkbox]):focus, .fields textarea:focus { background: var(--lt-input-bg); color: var(--lt-ink); }
.policy-category-errors { display: grid; gap: 4px; padding: 7px 9px; border: 1px solid var(--lt-danger-ink); border-radius: var(--lt-radius-sm); color: var(--lt-danger-ink); font-size: 12px; line-height: 1.45; }
.policy-category-preview { display: flex; flex-wrap: wrap; align-items: center; gap: 4px; padding-top: 2px; }
.policy-category-preview-label { margin-right: 4px; font-size: 12px; color: var(--lt-muted); }
.policy-category-body .policy-risk-box { margin: 0; }
@media(max-width: 760px) { .remote-pair { grid-template-columns: 1fr; } .remote-port { grid-template-columns: 90px minmax(0, 1fr); } }
</style>
