<script setup>
import BootstrapSelect from '../common/BootstrapSelect.vue'
import { devTunnelReconnectText } from '../../utils/devtunnel-reconnect'
import { frpState, frpAddress } from '../../utils/frp'
import { latencyTitle, formatLatencyLabel } from '../../utils/tunnel-latency'
import { tunnelMatchesQuery } from '../../utils/tunnel-search'
import {
  gatewayPolicyName,
  normalizeJumperIds,
  resourceAgentState,
  resourceTargetSummary,
  resourcesForTunnel,
} from '../../utils/gateway-resources'
import IconActionButton from '../common/IconActionButton.vue'
import CopyIconButton from '../common/CopyIconButton.vue'
import SoftActionButton from '../common/SoftActionButton.vue'
import TooltipText from '../common/TooltipText.vue'
import { Dropdown } from 'bootstrap'
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

const props = defineProps({
  pendingTunnelActions: {
    type: Map,
    required: true
  },
  tunnels: {
    type: Array,
    required: true
  },
  groups: {
    type: Array,
    default: () => []
  },
  hideEmptyUngrouped: {
    type: Boolean,
    default: true
  },
  searchQuery: {
    type: String,
    default: ''
  },
  modeOptions: {
    type: Array,
    required: true
  },
  tunnelAiDebugStates: {
    type: Object,
    required: true
  },
  aiDebugEnabled: {
    type: Boolean,
    default: false
  },
  getTunnelJumperLabel: {
    type: Function,
    required: true
  },
  describeDevTunnel: {
    type: Function,
    default: null
  },
  describeCloudflare: {
    type: Function,
    default: null
  },
  resourcesByTunnelId: {
    type: Object,
    default: () => new Map()
  },
  sshResources: {
    type: Array,
    default: () => []
  },
  legacyResources: {
    type: Array,
    default: () => []
  },
  gatewayLoadState: {
    type: String,
    default: 'ready'
  },
  rowBusyIds: {
    type: Object,
    default: () => new Set()
  },
  rowErrors: {
    type: Object,
    default: () => ({})
  },
  jumpers: {
    type: Array,
    default: () => []
  },
  formatError: {
    type: Function,
    default: null
  },
  policies: {
    type: Array,
    default: () => []
  },
  initialStatusFilter: {
    type: String,
    default: 'all'
  },
  initialAgentFilter: {
    type: String,
    default: 'all'
  },
  initialGroupViewMode: {
    type: String,
    default: 'groups'
  }
})

const emit = defineEmits([
  'toggle-tunnel',
  'copy-tunnel',
  'edit-tunnel',
  'delete-tunnel',
  'update-search-query',
  'ai-debug',
  'manage-groups',
  'rename-group',
  'delete-group',
  'move-tunnel-to-group',
  'open-url',
  'open-provider',
  'edit-resource',
  'set-resource-enabled',
  'remove-resource',
  'test-resource',
  'configure-agent',
  'rebind-resource',
  'retry-gateway'
])
const { t } = useI18n()

const UNGROUPED_SECTION_KEY = 'ungrouped'
const COLLAPSED_GROUPS_STORAGE_KEY = 'lt.tunnel-groups.collapsed'

const rootRef = ref(null)
const localSearchQuery = ref(props.searchQuery)
const statusFilter = ref(props.initialStatusFilter || 'all')
const providerFilter = ref('all')
const agentFilter = ref(props.initialAgentFilter || 'all')
const providerOptions = computed(() => [
  { value: 'all', label: t('app.tunnels.allProviders') },
  { value: 'ssh', label: t('app.providers.ssh') },
  { value: 'devtunnel', label: t('app.providers.devtunnel') },
  { value: 'frp', label: 'FRP' },
  { value: 'cloudflare', label: t('app.providers.cloudflare') },
])
const groupViewMode = ref(props.initialGroupViewMode || 'groups')
const groupViewOptions = computed(() => [
  { value: 'groups', label: t('app.overview.myGroups') },
  { value: 'jumper', label: t('app.tunnels.groupByJumper') },
  { value: 'none', label: t('app.overview.none') },
])
const expandedErrorIds = ref(new Set())
const expandedAgentKeys = ref(new Set())
const collapsedSectionKeys = ref(new Set())
const ACTION_DROPDOWN_READY_ATTR = 'data-lt-action-dropdown-ready'

function tunnelProviderName(tunnel) {
  return tunnel?.provider || 'ssh'
}

function isResourceBusy(id) {
  const key = String(id)
  const set = props.rowBusyIds
  if (set instanceof Set) return set.has(key)
  return Boolean(set?.[key])
}

function resourceRowError(id) {
  const raw = props.rowErrors?.[String(id)] || ''
  if (!raw) return ''
  return typeof props.formatError === 'function' ? props.formatError(raw) : raw
}

function jumperChainLabel(row) {
  const ids = Array.isArray(row?.jumperIds) ? row.jumperIds : []
  if (!ids.length) return '—'
  const names = ids.map((id) => props.jumpers.find((jumper) => Number(jumper.id) === Number(id))?.name || `#${id}`)
  return names.join(' → ')
}

function rowJumperLabel(row) {
  if (row.kind === 'tunnel') {
    if (row.provider === 'devtunnel') return devTunnelInfo(row.tunnel).connection || '—'
    if (row.provider === 'cloudflare') return cloudflareInfo(row.tunnel).connection || '—'
    if (row.provider === 'frp') return frpState.servers.find((s) => s.id === row.tunnel.frp?.serverId)?.name || t('app.frp.missingServer')
    return props.getTunnelJumperLabel(row.tunnel) || '—'
  }
  return jumperChainLabel(row)
}

function resourceSearchTerms(row) {
  const resource = row.resource
  const summary = resourceTargetSummary(resource)
  return [
    resource?.name,
    resource?.username,
    resource?.type,
    resource?.database,
    summary?.address,
    summary?.host,
    summary?.port,
    summary?.scope,
    rowJumperLabel(row),
  ]
}

function resourceMatchesQuery(row, query) {
  const q = String(query || '').trim().toLowerCase()
  if (!q) return true
  return resourceSearchTerms(row).some((value) => String(value || '').toLowerCase().includes(q))
}

const tunnelRows = computed(() => props.tunnels.map((tunnel) => ({
  kind: 'tunnel',
  key: `tunnel:${tunnel.id}`,
  tunnel,
  resources: resourcesForTunnel(props.resourcesByTunnelId, tunnel.id),
  jumperIds: normalizeJumperIds(tunnel.jumperIds),
  provider: tunnelProviderName(tunnel),
})))

const serverRows = computed(() => props.sshResources.map((resource) => ({
  kind: 'server',
  key: `resource:${resource.id}`,
  resource,
  resources: [resource],
  jumperIds: normalizeJumperIds(resource.jumperIds),
  provider: 'ssh',
})))

const legacyRows = computed(() => props.legacyResources.map((resource) => ({
  kind: 'legacy',
  key: `legacy:${resource.id}`,
  resource,
  resources: [resource],
  jumperIds: normalizeJumperIds(resource.jumperIds),
  provider: 'ssh',
})))

const baseRows = computed(() => {
  const query = localSearchQuery.value.trim().toLowerCase()
  const rows = []
  for (const row of tunnelRows.value) {
    if (providerFilter.value !== 'all' && row.provider !== providerFilter.value) continue
    if (query) {
      const route = getRouteLines(row.tunnel)
      if (!tunnelMatchesQuery(row.tunnel, query, {
        jumperLabel: rowJumperLabel(row),
        routeUrl: route.url || route.bottom,
      })) continue
    }
    rows.push(row)
  }
  for (const row of [...serverRows.value, ...legacyRows.value]) {
    if (providerFilter.value !== 'all' && row.provider !== providerFilter.value) continue
    if (query && !resourceMatchesQuery(row, query)) continue
    rows.push(row)
  }
  return rows
})

function isTunnelBusy(tunnel) {
  if (props.pendingTunnelActions.has(tunnel.id)) return true
  return tunnel.status === 'busy' || tunnel.status === 'reconnecting'
}

function matchesStatusFilter(row) {
  if (statusFilter.value === 'all') return true
  if (row.kind !== 'tunnel') return false
  if (statusFilter.value === 'busy') return isTunnelBusy(row.tunnel)
  if (statusFilter.value === 'error') return isListedError(row.tunnel.status)
  return row.tunnel.status === statusFilter.value
}

function matchesAgentFilter(row) {
  if (agentFilter.value === 'all') return true
  if (agentFilter.value === 'servers') return row.kind === 'server'
  const linked = (row.resources || []).length > 0
  if (agentFilter.value === 'linked') return linked
  if (agentFilter.value === 'unlinked') return !linked
  if (!linked) return false
  const state = agentDisplay(row).state
  if (agentFilter.value === 'unverified') return state === 'unverified' || state === 'verifying'
  return state === agentFilter.value
}

const matchingRows = computed(() => baseRows.value.filter((row) => matchesStatusFilter(row) && matchesAgentFilter(row)))

const statusOptions = computed(() => {
  const rows = baseRows.value.filter(matchesAgentFilter)
  const tunnels = rows.filter((row) => row.kind === 'tunnel')
  return [
    { value: 'all', label: `${t('app.overview.all')} (${rows.length})` },
    { value: 'running', label: `${t('app.tunnels.status.running')} (${tunnels.filter((row) => row.tunnel.status === 'running').length})` },
    { value: 'error', label: `${t('app.tunnels.status.error')} (${tunnels.filter((row) => isListedError(row.tunnel.status)).length})` },
    { value: 'stopped', label: `${t('app.tunnels.status.stopped')} (${tunnels.filter((row) => row.tunnel.status === 'stopped').length})` },
    { value: 'busy', label: `${t('app.tunnels.filter.busy')} (${tunnels.filter((row) => isTunnelBusy(row.tunnel)).length})` },
  ]
})

const agentOptions = computed(() => {
  const rows = baseRows.value.filter(matchesStatusFilter)
  const linkedRows = rows.filter((row) => (row.resources || []).length > 0)
  const countState = (predicate) => linkedRows.filter((row) => predicate(agentDisplay(row).state)).length
  return [
    { value: 'all', label: `${t('app.overview.all')} (${rows.length})` },
    { value: 'linked', label: `${t('app.tunnels.agent.linked')} (${linkedRows.length})` },
    { value: 'unlinked', label: `${t('app.tunnels.agent.unlinked')} (${rows.length - linkedRows.length})` },
    { value: 'allowed', label: `${t('app.tunnels.agent.allowed')} (${countState((state) => state === 'allowed')})` },
    { value: 'denied', label: `${t('app.tunnels.agent.denied')} (${countState((state) => state === 'denied')})` },
    { value: 'unverified', label: `${t('app.tunnels.agent.unverified')} (${countState((state) => state === 'unverified' || state === 'verifying')})` },
    { value: 'problem', label: `${t('app.tunnels.agent.problem')} (${countState((state) => state === 'problem')})` },
    { value: 'servers', label: `${t('app.tunnels.filter.servers')} (${rows.filter((row) => row.kind === 'server').length})` },
  ]
})

const showGroupedView = computed(() => {
  if (groupViewMode.value === 'jumper') return true
  return groupViewMode.value === 'groups' && Array.isArray(props.groups) && props.groups.length > 0
})

const validGroupIds = computed(() => new Set(props.groups.map((group) => Number(group.id))))

const isSearching = computed(() =>
  Boolean(localSearchQuery.value.trim()) ||
  statusFilter.value !== 'all' ||
  providerFilter.value !== 'all' ||
  agentFilter.value !== 'all'
)

const tunnelSections = computed(() => {
  if (!showGroupedView.value) return []

  if (groupViewMode.value === 'jumper') {
    const buckets = new Map()
    for (const row of matchingRows.value) {
      const chainKey = row.jumperIds.length ? row.jumperIds.join('-') : 'none'
      if (!buckets.has(chainKey)) {
        const name = row.jumperIds.length ? rowJumperLabel(row) : t('app.tunnels.jumperGroup.unlinked')
        buckets.set(chainKey, {
          key: `jumper-${chainKey}`,
          groupId: 0,
          name,
          tunnels: [],
          isUngrouped: false,
          isJumper: true,
        })
      }
      buckets.get(chainKey).tunnels.push(row)
    }
    return [...buckets.values()]
  }

  const grouped = new Map()
  for (const group of props.groups) {
    grouped.set(Number(group.id), [])
  }

  const ungrouped = []
  const legacy = []
  for (const row of matchingRows.value) {
    if (row.kind === 'legacy') {
      legacy.push(row)
      continue
    }
    const groupId = row.kind === 'server'
      ? Math.max(0, Number(row.resource?.groupId) || 0)
      : resolveTunnelGroupId(row.tunnel)
    if (groupId > 0) {
      const bucket = grouped.get(groupId)
      if (bucket) bucket.push(row)
      else ungrouped.push(row)
    } else {
      ungrouped.push(row)
    }
  }

  const sections = []
  for (const group of props.groups) {
    const items = grouped.get(Number(group.id)) || []
    if (isSearching.value && items.length === 0) continue
    sections.push({
      key: String(group.id),
      groupId: Number(group.id),
      name: group.name,
      tunnels: items,
      isUngrouped: false
    })
  }

  if (ungrouped.length > 0 || (!isSearching.value && !props.hideEmptyUngrouped)) {
    sections.push({
      key: UNGROUPED_SECTION_KEY,
      groupId: 0,
      name: t('app.tunnels.groups.ungrouped'),
      tunnels: ungrouped,
      isUngrouped: true
    })
  }

  if (legacy.length > 0) {
    sections.push({
      key: 'legacy-connections',
      groupId: 0,
      name: t('app.tunnels.legacy.label'),
      tunnels: legacy,
      isUngrouped: true,
      isLegacy: true
    })
  }

  return sections
})

function rowEntry(row) {
  if (row.kind === 'tunnel') {
    return { kind: 'tunnel', key: row.key, row, tunnel: row.tunnel }
  }
  return { kind: row.kind, key: row.key, row, resource: row.resource }
}

function rowExpansions(row) {
  const entries = []
  if (row.kind === 'tunnel' && isErrorExpanded(row.tunnel.id) && canToggleErrorDetails(row.tunnel)) {
    entries.push({ kind: 'error', key: `error-${row.tunnel.id}`, tunnel: row.tunnel })
  }
  if (isAgentExpanded(row.key) && row.resources.length > 0) {
    entries.push({ kind: 'agent', key: `agent-${row.key}`, row })
  }
  return entries
}

const visibleEntries = computed(() => {
  if (matchingRows.value.length === 0) {
    return [{ kind: 'empty', key: 'empty' }]
  }

  if (!showGroupedView.value) {
    return matchingRows.value.flatMap((row) => [rowEntry(row), ...rowExpansions(row)])
  }

  const entries = []
  for (const section of tunnelSections.value) {
    entries.push({ kind: 'group', key: `group-${section.key}`, section })
    if (isSectionCollapsed(section.key)) continue
    for (const row of section.tunnels) {
      entries.push(rowEntry(row))
      entries.push(...rowExpansions(row))
    }
  }
  return entries
})

watch(() => props.searchQuery, (newValue) => {
  localSearchQuery.value = newValue
})

watch(localSearchQuery, (newValue) => {
  emit('update-search-query', newValue)
  if (!newValue.trim()) return
  const next = new Set(collapsedSectionKeys.value)
  tunnelSections.value.forEach((section) => {
    if (section.tunnels.length > 0) {
      next.delete(section.key)
    }
  })
  collapsedSectionKeys.value = next
})


watch(
  () => props.tunnels,
  (nextTunnels) => {
    const validErrorIds = new Set(
      nextTunnels
        .filter((tunnel) => canToggleErrorDetails(tunnel))
        .map((tunnel) => tunnel.id)
    )
    expandedErrorIds.value = new Set([...expandedErrorIds.value].filter((id) => validErrorIds.has(id)))

  },
  { deep: true }
)


onMounted(() => {
  loadCollapsedSections()
})

function loadCollapsedSections() {
  if (typeof window === 'undefined') return
  try {
    const raw = window.localStorage.getItem(COLLAPSED_GROUPS_STORAGE_KEY)
    if (!raw) return
    const parsed = JSON.parse(raw)
    if (Array.isArray(parsed)) {
      collapsedSectionKeys.value = new Set(parsed.map((item) => String(item)))
    }
  } catch (_) {
    collapsedSectionKeys.value = new Set()
  }
}

function persistCollapsedSections() {
  if (typeof window === 'undefined') return
  window.localStorage.setItem(COLLAPSED_GROUPS_STORAGE_KEY, JSON.stringify([...collapsedSectionKeys.value]))
}

function resolveTunnelGroupId(tunnel) {
  const groupId = Number(tunnel?.groupId) || 0
  if (groupId > 0 && validGroupIds.value.has(groupId)) return groupId
  return 0
}

function isSectionCollapsed(sectionKey) {
  return collapsedSectionKeys.value.has(sectionKey)
}

function toggleSectionCollapsed(sectionKey) {
  const next = new Set(collapsedSectionKeys.value)
  if (next.has(sectionKey)) {
    next.delete(sectionKey)
  } else {
    next.add(sectionKey)
  }
  collapsedSectionKeys.value = next
  persistCollapsedSections()
}

function canManageSection(section) {
  return Boolean(section) && !section.isUngrouped && !section.isServers && !section.isLegacy && !section.isJumper
}

function getMoveGroupOptions(tunnel) {
  const currentGroupId = resolveTunnelGroupId(tunnel)
  const options = props.groups
    .filter((group) => Number(group.id) !== currentGroupId)
    .map((group) => ({
      groupId: Number(group.id),
      label: group.name
    }))
  if (currentGroupId !== 0) {
    options.unshift({
      groupId: 0,
      label: t('app.tunnels.groups.ungrouped')
    })
  }
  return options
}

function onGroupActionSelect(event, action, section) {
  hideActionDropdown(event)
  if (action === 'rename') {
    emit('rename-group', { id: section.groupId, name: section.name })
    return
  }
  if (action === 'delete') {
    emit('delete-group', { id: section.groupId, name: section.name })
  }
}

function getModeLabel(modeValue) {
  const key = `app.options.mode.${modeValue}`
  const translated = t(key)
  if (translated && translated !== key) return translated
  return props.modeOptions.find((mode) => mode.value === modeValue)?.label || modeValue
}

function providerLabel(tunnel) {
  const provider = tunnelProviderName(tunnel)
  const key = `app.providers.${provider}`
  const translated = t(key)
  return translated && translated !== key ? translated : provider
}

function tunnelTypeLabel(tunnel) {
  const mode = getModeLabel(tunnel?.mode).replace(/\s*\([^)]*\)\s*$/, '')
  return `${providerLabel(tunnel)} - ${mode}`
}

function serverTypeLabel() {
  const mode = getModeLabel('server').replace(/\s*\([^)]*\)\s*$/, '')
  return `${t('app.providers.ssh')} - ${mode}`
}

function displayedStatus(tunnel) {
  if (props.pendingTunnelActions.has(tunnel.id)) return 'busy'
  return tunnel?.status
}

function isListedError(status) {
  return status === 'error' || status === 'auth_required' || status === 'needs_setup'
}

function providerSetupAction(tunnel) {
  if (tunnel?.status === 'auth_required') return 'app.tunnels.status.auth_required'
  if (tunnel?.status === 'needs_setup') return 'app.tunnels.status.needs_setup'
  return ''
}

function primaryActionTitleKey(tunnel) {
  if (props.pendingTunnelActions.has(tunnel.id)) return 'app.tunnels.actions.busy'
  return getPrimaryActionTitle(displayedStatus(tunnel))
}

function getPrimaryActionButtonClass(status) {
  if (status === 'running' || status === 'reconnecting') return 'btn-outline-danger'
  if (status === 'busy') return 'btn-outline-secondary'
  if (status === 'error') return 'btn-outline-warning'
  return 'btn-outline-success'
}

function getPrimaryActionTitle(status) {
  if (status === 'running' || status === 'reconnecting') return 'app.tunnels.actions.stop'
  if (status === 'busy') return 'app.tunnels.actions.busy'
  if (status === 'error') return 'app.tunnels.actions.retry'
  return 'app.tunnels.actions.start'
}

function getPrimaryActionIcon(status) {
  if (status === 'running' || status === 'reconnecting') return 'bi-pause-fill'
  if (status === 'busy') return 'bi-arrow-repeat spin'
  if (status === 'error') return 'bi-arrow-repeat'
  return 'bi-power'
}

function getMenuToggleButtonClass(status) {
  if (status === 'running' || status === 'reconnecting') return 'btn-outline-danger'
  if (status === 'busy') return 'btn-outline-secondary'
  if (status === 'error') return 'btn-outline-warning'
  return 'btn-outline-success'
}

function getStatusLabelKey(status) {
  if (status === 'reconnecting') return 'app.tunnels.status.reconnecting'
  switch (status) {
    case 'running':
      return 'app.tunnels.status.running'
    case 'stopped':
      return 'app.tunnels.status.stopped'
    case 'busy':
      return 'app.tunnels.status.busy'
    case 'error':
      return 'app.tunnels.status.error'
    case 'needs_setup':
      return 'app.tunnels.status.needs_setup'
    case 'auth_required':
      return 'app.tunnels.status.auth_required'
    default:
      return ''
  }
}

function devTunnelInfo(tunnel) {
  if (typeof props.describeDevTunnel === 'function') return props.describeDevTunnel(tunnel)
  const id = String(tunnel?.devTunnel?.tunnelId || '').trim()
  const url = String(tunnel?.publicUrl || '').split(',')[0].trim()
  return {
    connection: id || t('app.tunnels.connection.pendingCreate'),
    routeBottom: url || t(['running', 'busy'].includes(tunnel?.status) ? 'app.tunnels.waitingForUrl' : 'app.tunnels.publicUrlAfterStart'),
    routeTitle: url,
    url,
  }
}

function cloudflareInfo(tunnel) {
  if (typeof props.describeCloudflare === 'function') return props.describeCloudflare(tunnel)
  const id = String(tunnel?.cloudflare?.tunnelId || '').trim()
  const url = String(tunnel?.cloudflare?.hostname || '').trim() ? `https://${String(tunnel.cloudflare.hostname).trim()}` : ''
  return {
    connection: id || t('app.tunnels.connection.pendingCreate'),
    connectionTitle: id,
    routeBottom: url,
    routeTitle: url,
    url,
  }
}

function getRouteLines(tunnel) {
  const local = `${tunnel.localHost}:${tunnel.localPort}`
  if (tunnelProviderName(tunnel) === 'frp') {
    const server = frpState.servers.find(s => s.id === tunnel.frp?.serverId)
    const address = tunnel.publicUrl || frpAddress(server, tunnel.mode, tunnel.frp?.remotePort, tunnel.frp?.domain)
    return {
      top: local,
      bottom: address || t('app.frp.missingServer'),
      title: address,
      url: tunnel.status === 'running' && tunnel.mode === 'http' ? address : '',
    }
  }
  if (tunnelProviderName(tunnel) === 'cloudflare') {
    const info = cloudflareInfo(tunnel)
    return {
      top: local,
      bottom: info.routeBottom || t('app.cloudflare.publicUrlPending'),
      title: info.routeTitle || info.routeBottom,
      url: info.url,
    }
  }
  if (tunnelProviderName(tunnel) === 'devtunnel') {
    const info = devTunnelInfo(tunnel)
    const waiting = tunnel.status === 'running' || tunnel.status === 'busy'
    return {
      top: local,
      bottom: info.routeBottom || (waiting ? t('app.tunnels.waitingForUrl') : t('app.tunnels.publicUrlAfterStart')),
      title: info.routeTitle || info.routeBottom,
      url: info.url,
    }
  }
  const remote = `${tunnel.remoteHost}:${tunnel.remotePort}`
  if (tunnel.mode === 'dynamic') {
    return {
      top: local,
      bottom: 'SOCKS5'
    }
  }
  if (tunnel.mode === 'remote') {
    return {
      top: remote,
      bottom: local
    }
  }
  return {
    top: local,
    bottom: remote
  }
}

function getRouteTop(tunnel) {
  return getRouteLines(tunnel).top
}

function getRouteBottom(tunnel) {
  return getRouteLines(tunnel).bottom
}

function getTunnelLatencyTitle(tunnel) {
  return latencyTitle(tunnel, t)
}

function runningLatencyText(tunnel) {
  const provider = tunnelProviderName(tunnel)
  if (provider === 'ssh') {
    return Number(tunnel?.latencyMs) > 0 ? formatLatencyLabel(tunnel.latencyMs) : ''
  }
  if (tunnel?.latencyState === 'ok' && Number(tunnel?.latencyMs) > 0) return formatLatencyLabel(tunnel.latencyMs)
  return ''
}

function statusDisplay(tunnel) {
  const pending = props.pendingTunnelActions.get(tunnel.id)
  if (pending) {
    const label = pending === 'stop' ? t('app.tunnels.status.stopping') : t('app.tunnels.status.connecting')
    return { dotClass: 'busy', label, title: label }
  }
  if (tunnel.status === 'busy') {
    const label = t('app.tunnels.status.connecting')
    return { dotClass: 'busy', label, title: label }
  }
  if (tunnel.status === 'reconnecting') {
    const label = t('app.tunnels.status.reconnecting')
    const detail = errorDetailText(tunnel)
    return { dotClass: 'busy', label, title: detail ? `${label}\n${detail}` : label }
  }
  if (tunnel.status === 'running') {
    const latency = runningLatencyText(tunnel)
    const label = latency || t('app.tunnels.status.running')
    const title = `${t('app.tunnels.status.running')}\n${getTunnelLatencyTitle(tunnel)}`
    return { dotClass: 'running', label, title }
  }
  if (tunnel.status === 'stopped') {
    const label = t('app.tunnels.status.stopped')
    return { dotClass: 'stopped', label, title: label }
  }
  if (tunnel.status === 'auth_required' || tunnel.status === 'error') {
    const label = t('app.tunnels.status.error')
    return { dotClass: 'error', label, title: errorDetailText(tunnel) || label }
  }
  if (tunnel.status === 'needs_setup') {
    const label = t('app.tunnels.status.needs_setup')
    return { dotClass: 'busy', label, title: errorDetailText(tunnel) || label }
  }
  const fallback = getStatusLabelKey(tunnel.status)
  const label = fallback ? t(fallback) : String(tunnel.status || '—')
  return { dotClass: '', label, title: label }
}

function resourceTypeText(resource) {
  if (resource?.type === 'ssh') return t('gateway.server')
  const engine = resource?.type || 'database'
  const label = {
    mysql: 'MySQL',
    postgres: 'PostgreSQL',
    clickhouse: 'ClickHouse',
    doris: 'Doris',
    redis: 'Redis',
    elasticsearch: 'Elasticsearch',
    mongodb: 'MongoDB',
  }[engine] || engine
  return `${t('gateway.database')} · ${label}`
}

function policyLabel(resource) {
  return gatewayPolicyName(props.policies || [], resource?.policyId) || ''
}

function resourceTargetText(resource) {
  const summary = resourceTargetSummary(resource)
  if (summary.dynamic) {
    const scope = summary.scope === 'any'
      ? t('app.tunnels.agent.scopeAny')
      : t('app.tunnels.agent.scopeWhitelist', { ranges: summary.scope || '—' })
    const port = summary.port ? ` :${summary.port}` : ''
    return `${t('app.tunnels.agent.targetDynamic')}${port} · ${scope}`
  }
  return summary.address || summary.host || '—'
}

function resourceRouteTop(resource) {
  const summary = resourceTargetSummary(resource)
  if (summary.dynamic) {
    return `${t('app.tunnels.agent.targetDynamic')}${summary.port ? ` :${summary.port}` : ''}`
  }
  return summary.address || summary.host || '—'
}

function resourceRouteBottom(resource) {
  const summary = resourceTargetSummary(resource)
  if (summary.dynamic) {
    return summary.scope === 'any'
      ? t('app.tunnels.agent.scopeAny')
      : t('app.tunnels.agent.scopeWhitelist', { ranges: summary.scope || '—' })
  }
  return resource?.username || '—'
}

function resourceState(resource) {
  if (isResourceBusy(resource.id)) return 'verifying'
  return resourceAgentState(resource)
}

function resourceStateLabel(state) {
  const key = {
    allowed: 'allowed',
    denied: 'denied',
    unverified: 'unverified',
    verifying: 'verifying',
    problem: 'problem',
  }[state]
  return key ? t(`app.tunnels.agent.${key}`) : '—'
}

function resourceDotClass(resource) {
  const state = resourceState(resource)
  return {
    allowed: 'running',
    denied: 'stopped',
    unverified: 'busy',
    verifying: 'busy',
    problem: 'error',
  }[state] || ''
}

function agentDisplay(row) {
  const list = row.resources || []
  const applicable = row.kind === 'tunnel' && tunnelProviderName(row.tunnel) === 'ssh' && (row.tunnel.mode || 'local') === 'local'
  if (row.kind === 'tunnel') {
    if (!applicable) {
      return { state: 'none', label: '—', dotClass: '', allowed: 0, total: 0, applicable: false, title: '' }
    }
    if (props.gatewayLoadState === 'loading') {
      return { state: 'loading', label: '…', dotClass: '', allowed: 0, total: 0, applicable: true, title: '' }
    }
    if (!list.length) {
      return { state: 'unconfigured', label: t('app.tunnels.agent.unconfigured'), dotClass: '', allowed: 0, total: 0, applicable: true, title: '' }
    }
    if (list.length > 1) {
      return { state: 'conflict', label: t('app.tunnels.agent.needsAttention'), dotClass: 'busy', allowed: 0, total: list.length, applicable: true, title: '' }
    }
    const singleState = resourceState(list[0])
    const dotClass = {
      allowed: 'running',
      denied: 'stopped',
      unverified: 'busy',
      verifying: 'busy',
      problem: 'error',
    }[singleState] || ''
    return {
      state: singleState,
      label: resourceStateLabel(singleState),
      dotClass,
      allowed: singleState === 'allowed' ? 1 : 0,
      total: 1,
      applicable: true,
      title: '',
    }
  }
  if (!list.length) {
    return { state: 'none', label: '—', dotClass: '', allowed: 0, total: 0, applicable: false, title: '' }
  }
  const states = list.map((resource) => resourceState(resource))
  const allowed = states.filter((state) => state === 'allowed').length
  const busy = states.includes('verifying')
  const hasProblem = states.includes('problem')
  const hasUnverified = states.includes('unverified')
  let state = 'denied'
  if (allowed > 0) state = 'allowed'
  else if (hasProblem) state = 'problem'
  else if (hasUnverified) state = 'unverified'
  if (busy && allowed < list.length) state = 'verifying'
  const label = resourceStateLabel(state)
  const dotClass = {
    allowed: 'running',
    denied: 'stopped',
    unverified: 'busy',
    verifying: 'busy',
    problem: 'error',
  }[state] || ''
  return { state, label, dotClass, allowed, total: list.length, applicable: true, title: '' }
}

function isAgentExpanded(rowKey) {
  return expandedAgentKeys.value.has(rowKey)
}

function toggleAgentDetails(row) {
  if (!row?.resources?.length) return
  const next = new Set(expandedAgentKeys.value)
  if (next.has(row.key)) next.delete(row.key)
  else next.add(row.key)
  expandedAgentKeys.value = next
}

function agentDetailName(row) {
  if (row.kind === 'tunnel') return row.tunnel.name
  return row.resource?.name || ''
}

function agentCellAria(row) {
  const info = agentDisplay(row)
  const action = isAgentExpanded(row.key) ? t('app.tunnels.agent.collapseDetail') : t('app.tunnels.agent.expandDetail')
  return `${t('app.tunnels.table.agent')} ${info.label} ${action}`
}

function setResourceEnabled(resource, enabled) {
  if (!resource?.id || isResourceBusy(resource.id)) return
  emit('set-resource-enabled', { id: String(resource.id), enabled: Boolean(enabled) })
}

function editResource(resource) {
  if (!resource?.id) return
  emit('edit-resource', resource)
}

function removeResource(resource) {
  if (!resource?.id || isResourceBusy(resource.id)) return
  emit('remove-resource', resource)
}

function testResource(resource) {
  if (!resource?.id || isResourceBusy(resource.id)) return
  emit('test-resource', resource)
}

function canConfigureAgent(tunnel) {
  return tunnelProviderName(tunnel) === 'ssh' && tunnel?.mode === 'local'
}

function errorDetailText(tunnel) {
  if (tunnel?.provider === 'devtunnel' && tunnel.status === 'reconnecting' && tunnel.reconnect) return devTunnelReconnectText(tunnel.reconnect, t)
  const text = String(tunnel?.lastError || '').trim()
  if (tunnel?.status === 'auth_required' && tunnel.provider === 'devtunnel') {
    return [t('app.tunnels.devTunnelAuthError'), text].filter(Boolean).join('\n')
  }
  if (text) return text
  if (tunnel?.status === 'auth_required') return t('app.tunnels.status.auth_required')
  if (tunnel?.status === 'needs_setup') return t('app.tunnels.status.needs_setup')
  if (tunnel?.status === 'reconnecting') return t('app.tunnels.reconnect.label')
  return ''
}

function canToggleErrorDetails(tunnel) {
  const status = tunnel?.status
  return (isListedError(status) || status === 'reconnecting') && Boolean(errorDetailText(tunnel))
}

function isErrorExpanded(tunnelId) {
  return expandedErrorIds.value.has(tunnelId)
}

function toggleErrorDetails(tunnel) {
  if (!canToggleErrorDetails(tunnel)) return
  const next = new Set(expandedErrorIds.value)
  if (next.has(tunnel.id)) {
    next.delete(tunnel.id)
  } else {
    next.add(tunnel.id)
  }
  expandedErrorIds.value = next
}

function getErrorToggleLabelKey(tunnel) {
  if (!canToggleErrorDetails(tunnel)) return ''
  return isErrorExpanded(tunnel.id) ? 'app.tunnels.actions.collapseError' : 'app.tunnels.actions.expandError'
}

function getTunnelAiDebugState(tunnelId) {
  return props.tunnelAiDebugStates?.[tunnelId] || { status: 'idle', error: '', result: null }
}

function getAIDebugActionLabel(tunnelId) {
  const state = getTunnelAiDebugState(tunnelId)
  if (state.status === 'analyzing') return t('app.aiDebug.analyzing')
  if (state.status === 'success' || state.status === 'error') return t('app.aiDebug.viewResult')
  return t('app.aiDebug.action')
}

// Merge/replace a Popper modifier by name to avoid duplicate modifier entries.
function upsertPopperModifier(modifiers, modifier) {
  const next = Array.isArray(modifiers) ? [...modifiers] : []
  const index = next.findIndex((item) => item?.name === modifier.name)
  if (index >= 0) {
    next[index] = modifier
  } else {
    next.push(modifier)
  }
  return next
}

// Use fixed positioning + viewport overflow guard so row menus stay visible
// inside scrollable table containers.
function getActionDropdownInstance(toggleEl) {
  const existing = Dropdown.getInstance(toggleEl)
  const isReady = toggleEl.getAttribute(ACTION_DROPDOWN_READY_ATTR) === '1'
  if (existing && isReady) {
    return existing
  }
  if (existing) {
    existing.dispose()
  }

  const instance = new Dropdown(toggleEl, {
    popperConfig(defaultBsPopperConfig) {
      const base = defaultBsPopperConfig || {}
      let modifiers = Array.isArray(base.modifiers) ? [...base.modifiers] : []
      modifiers = upsertPopperModifier(modifiers, {
        name: 'flip',
        enabled: true,
        options: {
          fallbackPlacements: ['top-end', 'top-start', 'bottom-start']
        }
      })
      modifiers = upsertPopperModifier(modifiers, {
        name: 'computeStyles',
        options: {
          adaptive: false
        }
      })
      modifiers = upsertPopperModifier(modifiers, {
        name: 'preventOverflow',
        options: {
          boundary: 'viewport',
          padding: 8
        }
      })
      return {
        ...base,
        placement: 'bottom-end',
        strategy: 'fixed',
        modifiers
      }
    }
  })
  toggleEl.setAttribute(ACTION_DROPDOWN_READY_ATTR, '1')
  return instance
}

// Keep only one row action menu open at a time for cleaner interaction.
function toggleActionDropdown(event) {
  const current = event?.currentTarget
  if (!(current instanceof HTMLElement)) return

  const root = rootRef.value
  if (root) {
    const openedMenus = root.querySelectorAll('.tunnel-action-menu .dropdown-menu.show')
    openedMenus.forEach((menu) => {
      const parent = menu.closest('.tunnel-action-menu')
      if (!parent || parent.contains(current)) return
      const toggle = parent.querySelector('.dropdown-toggle')
      if (toggle instanceof HTMLElement) {
        getActionDropdownInstance(toggle).hide()
      }
    })
  }

  getActionDropdownInstance(current).toggle()
}

function hideActionDropdown(event) {
  const current = event?.currentTarget
  if (!(current instanceof HTMLElement)) return
  const menu = current.closest('.tunnel-action-menu')
  if (!menu) return
  const toggle = menu.querySelector('.dropdown-toggle')
  if (!(toggle instanceof HTMLElement)) return
  getActionDropdownInstance(toggle).hide()
}

// Close dropdown first, then execute the selected action callback.
function onActionSelect(event, action, tunnel, payload = null) {
  hideActionDropdown(event)
  if (action === 'configure-agent') {
    emit('configure-agent', tunnel)
    return
  }
  if (action === 'edit') {
    emit('edit-tunnel', tunnel)
    return
  }
  if (action === 'copy') {
    emit('copy-tunnel', tunnel)
    return
  }
  if (action === 'move') {
    emit('move-tunnel-to-group', { tunnel, groupId: payload })
    return
  }
  if (action === 'provider') {
    emit('open-provider', tunnel?.provider || 'devtunnel')
    return
  }
  emit('delete-tunnel', tunnel)
}

function onResourceActionSelect(event, action, resource) {
  hideActionDropdown(event)
  if (action === 'edit') {
    emit('edit-resource', resource)
    return
  }
  if (action === 'rebind') {
    emit('rebind-resource', resource)
    return
  }
  emit('remove-resource', resource)
}

function onLegacyView(event, row) {
  hideActionDropdown(event)
  toggleAgentDetails(row)
}

function onLegacyRevoke(event, resource) {
  hideActionDropdown(event)
  setResourceEnabled(resource, false)
}
</script>

<template>
  <section ref="rootRef" class="page-fade panel-card">
    <div class="panel-head lt-tunnels-heading">
      <h2 class="panel-title mb-0">{{ $t('app.tunnels.title') }}</h2>
      <div class="panel-head-actions">
        <SoftActionButton @click="emit('manage-groups')">
          <i class="bi bi-folder2 me-1" />
          {{ $t('app.tunnels.groups.manage') }}
        </SoftActionButton>
        <div class="search-box">
        <div class="input-group input-group-sm">
          <span class="input-group-text">
            <i class="bi bi-search"></i>
          </span>
          <input
            v-model="localSearchQuery"
            type="text"
            class="form-control"
            autocapitalize="none"
            autocorrect="off"
            spellcheck="false"
            :placeholder="$t('app.common.searchPlaceholder')"
            aria-label="Search tunnels"
          />
          <button
            class="btn btn-outline-secondary"
            :class="{ invisible: !localSearchQuery }"
            type="button"
            @click="localSearchQuery = ''"
            :aria-label="$t('app.common.clearSearch')"
            :disabled="!localSearchQuery"
          >
            <i class="bi bi-x"></i>
          </button>
        </div>
        </div>
      </div>
    </div>
    <div class="lt-tunnels-toolbar">
      <div class="lt-tunnel-filters">
        <label class="lt-group-view">
          <span>{{ $t('app.tunnels.table.status') }}</span>
          <BootstrapSelect v-model="statusFilter" size="sm" menu-fit-content :aria-label="$t('app.overview.filterStatus')" :options="statusOptions" />
        </label>
        <label class="lt-group-view">
          <span>{{ $t('app.tunnels.providerFilter') }}</span>
          <BootstrapSelect v-model="providerFilter" size="sm" menu-fit-content :aria-label="$t('app.tunnels.providerFilter')" :options="providerOptions" />
        </label>
        <label class="lt-group-view">
          <span>{{ $t('app.tunnels.table.agent') }}</span>
          <BootstrapSelect v-model="agentFilter" size="sm" menu-fit-content :aria-label="$t('app.tunnels.agent.filterLabel')" :options="agentOptions" />
        </label>
        <label class="lt-group-view lt-group-view-right">
          <span>{{ $t('app.overview.groupBy') }}</span>
          <BootstrapSelect v-model="groupViewMode" size="sm" menu-fit-content :aria-label="$t('app.overview.groupBy')" :options="groupViewOptions" />
        </label>
      </div>
    </div>
    <div v-if="gatewayLoadState === 'error'" class="gateway-error-banner lt-gateway-unknown" role="alert">
      <i class="bi bi-exclamation-triangle gateway-error-banner-icon" aria-hidden="true"></i>
      <div class="gateway-error-banner-body">{{ $t('app.tunnels.agent.stateUnknownHint') }}</div>
      <button type="button" class="btn btn-sm btn-outline-danger lt-gateway-retry" @click="emit('retry-gateway')">
        {{ $t('app.tunnels.agent.stateUnknown') }}
      </button>
    </div>
    <div class="table-responsive page-table-wrap tunnels-table-wrap">
      <table class="table align-middle mb-0 tunnels-table">
        <thead>
          <tr>
            <th class="tunnel-name-cell">{{ $t('app.tunnels.table.name') }}</th>
            <th class="tunnel-route-cell">{{ $t('app.tunnels.table.route') }}</th>
            <th class="tunnel-jumper-cell">{{ $t('app.tunnels.table.jumper') }}</th>
            <th class="tunnel-status-cell">{{ $t('app.tunnels.table.status') }}</th>
            <th class="tunnel-agent-cell">{{ $t('app.tunnels.table.agent') }}</th>
            <th class="text-end tunnels-action-cell">{{ $t('app.tunnels.table.action') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="visibleEntries[0]?.kind === 'empty'">
            <td colspan="6" class="text-muted py-4">{{ $t('app.tunnels.noTunnels') }}</td>
          </tr>
          <template v-for="entry in visibleEntries" :key="entry.key">
            <tr
              v-if="entry.kind === 'group'"
              class="tunnel-group-row"
              :class="{ 'is-collapsed': isSectionCollapsed(entry.section.key) }"
              @click="toggleSectionCollapsed(entry.section.key)"
            >
              <td colspan="6">
                <div class="tunnel-group-row-inner">
                  <button
                    type="button"
                    class="btn btn-sm btn-link tunnel-group-toggle p-0"
                    :aria-expanded="!isSectionCollapsed(entry.section.key)"
                    :aria-label="entry.section.name"
                    @click.stop="toggleSectionCollapsed(entry.section.key)"
                  >
                    <i class="bi" :class="isSectionCollapsed(entry.section.key) ? 'bi-chevron-right' : 'bi-chevron-down'" />
                  </button>
                  <span class="tunnel-group-name">{{ entry.section.name }}</span>
                  <span class="tunnel-group-count text-muted">({{ entry.section.tunnels.length }})</span>
                    <div v-if="canManageSection(entry.section)" class="tunnel-group-actions ms-auto" @click.stop>
                    <div class="btn-group btn-group-sm tunnel-action-menu tunnel-group-menu" role="group">
                      <button
                        type="button"
                        class="btn icon-btn action-menu-toggle dropdown-toggle"
                        data-bs-toggle="dropdown"
                        aria-expanded="false"
                        :title="$t('app.tunnels.actions.more')"
                        :aria-label="$t('app.tunnels.actions.more')"
                        @click.stop.prevent="toggleActionDropdown($event)"
                      >
                        <i class="bi bi-three-dots action-icon" />
                      </button>
                      <ul class="dropdown-menu dropdown-menu-end">
                        <li>
                          <button
                            type="button"
                            class="dropdown-item d-flex align-items-center gap-2"
                            @click="onGroupActionSelect($event, 'rename', entry.section)"
                          >
                            <i class="bi bi-pencil opacity-75" />
                            <span>{{ $t('app.tunnels.groups.rename') }}</span>
                          </button>
                        </li>
                        <li><hr class="dropdown-divider" /></li>
                        <li>
                          <button
                            type="button"
                            class="dropdown-item d-flex align-items-center gap-2 text-danger"
                            @click="onGroupActionSelect($event, 'delete', entry.section)"
                          >
                            <i class="bi bi-trash3" />
                            <span>{{ $t('app.tunnels.groups.delete') }}</span>
                          </button>
                        </li>
                      </ul>
                    </div>
                  </div>
                </div>
              </td>
            </tr>
            <tr v-else-if="entry.kind === 'tunnel'">
              <td class="fw-semibold tunnel-name-cell">
                <span class="lt-tunnel-name">
                  <TooltipText :text="entry.tunnel.name" class-name="cell-ellipsis" />
                </span>
                <span class="lt-tunnel-secondary lt-tunnel-type-sub">{{ tunnelTypeLabel(entry.tunnel) }}</span>
              </td>
              <td class="text-muted tunnel-route-cell">
                <div class="tunnel-route-wrap">
                  <TooltipText :text="getRouteTop(entry.tunnel)" class-name="cell-ellipsis route-line" />
                  <span class="route-line route-line-secondary d-flex align-items-center min-w-0">
                    <TooltipText :text="getRouteBottom(entry.tunnel)" :title="getRouteLines(entry.tunnel).title" class-name="cell-ellipsis" />
                  </span>
                </div>
              </td>
              <td class="tunnel-jumper-cell">
                <TooltipText v-if="tunnelProviderName(entry.tunnel) === 'devtunnel'" :text="devTunnelInfo(entry.tunnel).connection" :title="devTunnelInfo(entry.tunnel).connectionTitle || devTunnelInfo(entry.tunnel).connection" class-name="cell-ellipsis" />
                <TooltipText v-else-if="tunnelProviderName(entry.tunnel) === 'cloudflare'" :text="cloudflareInfo(entry.tunnel).connection" :title="cloudflareInfo(entry.tunnel).connectionTitle || cloudflareInfo(entry.tunnel).connection" class-name="cell-ellipsis" />
                <TooltipText v-else-if="tunnelProviderName(entry.tunnel) === 'frp'" :text="frpState.servers.find(s => s.id === entry.tunnel.frp?.serverId)?.name || $t('app.frp.missingServer')" class-name="cell-ellipsis" />
                <TooltipText v-else :text="getTunnelJumperLabel(entry.tunnel)" class-name="cell-ellipsis" />
              </td>
              <td class="tunnel-status-cell">
                <button
                  v-if="canToggleErrorDetails(entry.tunnel)"
                  type="button"
                  class="lt-row-status lt-row-status-btn"
                  :title="statusDisplay(entry.tunnel).title"
                  :aria-label="$t(getErrorToggleLabelKey(entry.tunnel))"
                  :aria-expanded="isErrorExpanded(entry.tunnel.id)"
                  @click="toggleErrorDetails(entry.tunnel)"
                >
                  <span class="lt-status-dot" :class="statusDisplay(entry.tunnel).dotClass" aria-hidden="true" />
                  <span class="lt-row-status-text">{{ statusDisplay(entry.tunnel).label }}</span>
                  <i class="bi lt-row-status-toggle" :class="isErrorExpanded(entry.tunnel.id) ? 'bi-chevron-up' : 'bi-chevron-down'" aria-hidden="true" />
                </button>
                <span v-else class="lt-row-status" :title="statusDisplay(entry.tunnel).title">
                  <span class="lt-status-dot" :class="statusDisplay(entry.tunnel).dotClass" aria-hidden="true" />
                  <span class="lt-row-status-text">{{ statusDisplay(entry.tunnel).label }}</span>
                </span>
              </td>
              <td class="tunnel-agent-cell">
                <button
                  v-if="gatewayLoadState === 'error' && agentDisplay(entry.row).applicable"
                  type="button"
                  class="lt-agent-status is-problem"
                  :title="$t('app.tunnels.agent.stateUnknownHint')"
                  @click="emit('retry-gateway')"
                >
                  <span class="lt-status-dot error" aria-hidden="true" />
                  <span class="lt-agent-status-text">{{ $t('app.tunnels.agent.stateUnknown') }}</span>
                </button>
                <span v-else-if="agentDisplay(entry.row).state === 'loading'" class="text-muted">…</span>
                <button
                  v-else-if="agentDisplay(entry.row).state !== 'none'"
                  type="button"
                  class="lt-agent-status"
                  :class="`is-${agentDisplay(entry.row).state}`"
                  :aria-label="agentDisplay(entry.row).label"
                  @click="emit('configure-agent', entry.tunnel)"
                >
                  <span v-if="agentDisplay(entry.row).dotClass" class="lt-status-dot" :class="agentDisplay(entry.row).dotClass" aria-hidden="true" />
                  <span class="lt-agent-status-text">{{ agentDisplay(entry.row).label }}</span>
                </button>
                <span v-else class="text-muted">—</span>
              </td>
              <td class="text-end tunnels-action-cell">
                <div class="btn-group btn-group-sm action-btn-group tunnel-action-menu" role="group" aria-label="Tunnel Actions">
                  <IconActionButton
                    :button-class="getPrimaryActionButtonClass(displayedStatus(entry.tunnel))"
                    :title="$t(primaryActionTitleKey(entry.tunnel))"
                    :aria-label="$t(primaryActionTitleKey(entry.tunnel))"
                    :icon-class="getPrimaryActionIcon(displayedStatus(entry.tunnel))"
                    :disabled="entry.tunnel.status === 'busy' || pendingTunnelActions.has(entry.tunnel.id)"
                    @click="$emit('toggle-tunnel', entry.tunnel)"
                  />
                  <button
                    type="button"
                    class="btn icon-btn action-menu-toggle dropdown-toggle dropdown-toggle-split"
                    :class="getMenuToggleButtonClass(entry.tunnel.status)"
                    data-bs-toggle="dropdown"
                    aria-expanded="false"
                    :title="$t('app.tunnels.actions.more')"
                    :aria-label="$t('app.tunnels.actions.more')"
                    @click.stop.prevent="toggleActionDropdown($event)"
                  >
                    <i class="bi bi-three-dots action-icon" />
                    <span class="visually-hidden">{{ $t('app.tunnels.actions.more') }}</span>
                  </button>
                  <ul class="dropdown-menu dropdown-menu-end">
                    <li v-if="providerSetupAction(entry.tunnel)">
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        @click="onActionSelect($event, 'provider', entry.tunnel)"
                      >
                        <i class="bi bi-box-arrow-up-right opacity-75" />
                        <span>{{ $t(providerSetupAction(entry.tunnel)) }}</span>
                      </button>
                    </li>
                    <li v-if="providerSetupAction(entry.tunnel)"><hr class="dropdown-divider" /></li>
                    <li v-if="canConfigureAgent(entry.tunnel)">
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        @click="onActionSelect($event, 'configure-agent', entry.tunnel)"
                      >
                        <i class="bi bi-database-add opacity-75" />
                        <span>{{ $t('app.tunnels.actions.configureAgent') }}</span>
                      </button>
                    </li>
                    <li>
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        :disabled="entry.tunnel.status === 'busy' || pendingTunnelActions.has(entry.tunnel.id)"
                        @click="onActionSelect($event, 'edit', entry.tunnel)"
                      >
                        <i class="bi bi-sliders opacity-75" />
                        <span>{{ $t('app.tunnels.actions.edit') }}</span>
                      </button>
                    </li>
                    <li>
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        @click="onActionSelect($event, 'copy', entry.tunnel)"
                      >
                        <i class="bi bi-copy opacity-75" />
                        <span>{{ $t('app.tunnels.actions.copy') }}</span>
                      </button>
                    </li>
                    <li v-if="groups.length > 0 && getMoveGroupOptions(entry.tunnel).length > 0">
                      <hr class="dropdown-divider" />
                    </li>
                    <template v-if="groups.length > 0 && getMoveGroupOptions(entry.tunnel).length > 0">
                      <li class="tunnel-move-group-block">
                        <div class="tunnel-move-group-title">
                          <i class="bi bi-folder2 opacity-75" aria-hidden="true" />
                          <span>{{ $t('app.tunnels.groups.moveTo') }}</span>
                        </div>
                        <button
                          v-for="option in getMoveGroupOptions(entry.tunnel)"
                          :key="`move-${entry.tunnel.id}-${option.groupId}`"
                          type="button"
                          class="dropdown-item tunnel-move-group-option"
                          :disabled="entry.tunnel.status === 'busy' || pendingTunnelActions.has(entry.tunnel.id)"
                          :title="option.label"
                          @click="onActionSelect($event, 'move', entry.tunnel, option.groupId)"
                        >
                          <span class="tunnel-move-group-option-label">{{ option.label }}</span>
                        </button>
                      </li>
                    </template>
                    <li><hr class="dropdown-divider" /></li>
                    <li>
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2 text-danger"
                        :disabled="entry.tunnel.status === 'busy' || pendingTunnelActions.has(entry.tunnel.id)"
                        @click="onActionSelect($event, 'delete', entry.tunnel)"
                      >
                        <i class="bi bi-trash3" />
                        <span>{{ $t('app.tunnels.actions.delete') }}</span>
                      </button>
                    </li>
                  </ul>
                </div>
              </td>
            </tr>
            <tr v-else-if="entry.kind === 'server' || entry.kind === 'legacy'">
              <td class="fw-semibold tunnel-name-cell">
                <span class="lt-tunnel-name">
                  <TooltipText :text="entry.resource.name" class-name="cell-ellipsis" />
                </span>
                <span class="lt-tunnel-secondary lt-tunnel-type-sub">
                  <template v-if="entry.kind === 'server'">{{ serverTypeLabel() }}</template>
                  <template v-else>{{ $t('app.tunnels.legacy.label') }} · {{ $t('app.tunnels.legacy.repair') }}</template>
                </span>
                <span
                  v-if="entry.kind === 'legacy' && entry.resource.problem"
                  class="lt-tunnel-secondary lt-tunnel-problem-sub"
                  :title="entry.resource.problem"
                >{{ entry.resource.problem }}</span>
              </td>
              <td class="text-muted tunnel-route-cell">
                <div class="tunnel-route-wrap">
                  <TooltipText :text="resourceRouteTop(entry.resource)" class-name="cell-ellipsis route-line" />
                  <span class="route-line route-line-secondary d-flex align-items-center min-w-0">
                    <TooltipText :text="resourceRouteBottom(entry.resource)" :title="resourceTargetText(entry.resource)" class-name="cell-ellipsis" />
                  </span>
                </div>
              </td>
              <td class="tunnel-jumper-cell">
                <TooltipText :text="rowJumperLabel(entry.row)" :title="rowJumperLabel(entry.row)" class-name="cell-ellipsis" />
              </td>
              <td class="tunnel-status-cell">
                <span class="text-muted">—</span>
              </td>
              <td class="tunnel-agent-cell">
                <button
                  v-if="gatewayLoadState === 'error'"
                  type="button"
                  class="lt-agent-status is-problem"
                  :title="$t('app.tunnels.agent.stateUnknownHint')"
                  @click="emit('retry-gateway')"
                >
                  <span class="lt-status-dot error" aria-hidden="true" />
                  <span class="lt-agent-status-text">{{ $t('app.tunnels.agent.stateUnknown') }}</span>
                </button>
                <button
                  v-else
                  type="button"
                  class="lt-agent-status"
                  :class="`is-${agentDisplay(entry.row).state}`"
                  :title="agentDisplay(entry.row).title"
                  :aria-label="agentCellAria(entry.row)"
                  :aria-expanded="isAgentExpanded(entry.row.key)"
                  @click="toggleAgentDetails(entry.row)"
                >
                  <span class="lt-status-dot" :class="agentDisplay(entry.row).dotClass" aria-hidden="true" />
                  <span class="lt-agent-status-text">{{ agentDisplay(entry.row).label }}</span>
                  <i class="bi" :class="isAgentExpanded(entry.row.key) ? 'bi-chevron-up' : 'bi-chevron-down'" aria-hidden="true" />
                </button>
              </td>
              <td class="text-end tunnels-action-cell">
                <div class="btn-group btn-group-sm action-btn-group tunnel-action-menu" role="group" aria-label="Tunnel Actions">
                  <button
                    type="button"
                    class="btn icon-btn action-menu-toggle dropdown-toggle"
                    data-bs-toggle="dropdown"
                    aria-expanded="false"
                    :title="$t('app.tunnels.actions.more')"
                    :aria-label="$t('app.tunnels.actions.more')"
                    @click.stop.prevent="toggleActionDropdown($event)"
                  >
                    <i class="bi bi-three-dots action-icon" />
                    <span class="visually-hidden">{{ $t('app.tunnels.actions.more') }}</span>
                  </button>
                  <ul class="dropdown-menu dropdown-menu-end">
                    <li v-if="entry.kind === 'legacy'">
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        @click="onLegacyView($event, entry.row)"
                      >
                        <i class="bi bi-eye opacity-75" />
                        <span>{{ $t('app.tunnels.legacy.view') }}</span>
                      </button>
                    </li>
                    <li v-if="entry.kind !== 'legacy' || (entry.resource.targetMode === 'direct' && entry.resource.type !== 'ssh')">
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        @click="onResourceActionSelect($event, 'edit', entry.resource)"
                      >
                        <i class="bi bi-sliders opacity-75" />
                        <span>{{ $t('app.tunnels.actions.edit') }}</span>
                      </button>
                    </li>
                    <li v-if="entry.kind === 'legacy' && entry.resource.targetMode === 'direct' && entry.resource.type !== 'ssh'">
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        @click="onResourceActionSelect($event, 'rebind', entry.resource)"
                      >
                        <i class="bi bi-link-45deg opacity-75" />
                        <span>{{ $t('app.batchAdd.rebindTitle') }}</span>
                      </button>
                    </li>
                    <li v-if="entry.kind === 'legacy' && entry.resource.enabled">
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2"
                        :disabled="isResourceBusy(entry.resource.id)"
                        @click="onLegacyRevoke($event, entry.resource)"
                      >
                        <i class="bi bi-shield-x opacity-75" />
                        <span>{{ $t('app.tunnels.legacy.revoke') }}</span>
                      </button>
                    </li>
                    <li><hr class="dropdown-divider" /></li>
                    <li>
                      <button
                        type="button"
                        class="dropdown-item d-flex align-items-center gap-2 text-danger"
                        :disabled="isResourceBusy(entry.resource.id)"
                        @click="onResourceActionSelect($event, 'delete', entry.resource)"
                      >
                        <i class="bi bi-trash3" />
                        <span>{{ $t('app.tunnels.actions.delete') }}</span>
                      </button>
                    </li>
                  </ul>
                </div>
              </td>
            </tr>
            <tr v-else-if="entry.kind === 'agent'" class="tunnel-agent-detail-row">
              <td colspan="6">
                <div class="tunnel-agent-detail">
                  <div class="tunnel-agent-detail-head">
                    <span class="tunnel-agent-detail-title">{{ $t('app.tunnels.agent.detailTitle') }}</span>
                    <span class="tunnel-agent-detail-name">{{ agentDetailName(entry.row) }}</span>
                  </div>
                  <div class="tunnel-agent-accounts">
                    <div v-for="resource in entry.row.resources" :key="resource.id" class="tunnel-agent-account">
                      <div class="tunnel-agent-account-main">
                        <div class="tunnel-agent-account-title">
                          <span class="provider-name">{{ resource.name }}</span>
                          <span class="tunnel-agent-account-type">{{ resourceTypeText(resource) }}</span>
                          <span class="lt-status-dot" :class="resourceDotClass(resource)" aria-hidden="true" />
                          <span>{{ resourceStateLabel(resourceState(resource)) }}</span>
                        </div>
                        <div class="tunnel-agent-account-meta">
                          <span :title="resourceTargetText(resource)">{{ resourceTargetText(resource) }}</span>
                          <span>{{ $t('app.tunnels.agent.account') }}：{{ resource.username || '—' }}</span>
                          <span>{{ $t('app.tunnels.agent.policy') }}：{{ policyLabel(resource) || '—' }}</span>
                        </div>
                        <div v-if="resource.problem" class="tunnel-agent-account-problem" role="alert">{{ resource.problem }}</div>
                        <div v-if="resourceRowError(resource.id)" class="tunnel-agent-account-problem" role="alert">{{ resourceRowError(resource.id) }}</div>
                      </div>
                      <div class="tunnel-agent-account-actions">
                        <template v-if="resourceState(resource) === 'allowed'">
                          <button
                            type="button"
                            class="btn btn-sm btn-outline-danger"
                            :disabled="isResourceBusy(resource.id)"
                            @click="setResourceEnabled(resource, false)"
                          >
                            <span v-if="isResourceBusy(resource.id)" class="spinner-border spinner-border-sm me-1" aria-hidden="true" />
                            {{ $t('app.tunnels.agent.deny') }}
                          </button>
                        </template>
                        <template v-else-if="resourceState(resource) === 'verifying'">
                          <button type="button" class="btn btn-sm btn-outline-secondary" disabled>
                            <span class="spinner-border spinner-border-sm me-1" aria-hidden="true" />
                            {{ $t('app.tunnels.agent.verifying') }}
                          </button>
                        </template>
                        <template v-else-if="resourceState(resource) === 'denied'">
                          <button
                            type="button"
                            class="btn btn-sm btn-outline-success"
                            :disabled="isResourceBusy(resource.id)"
                            @click="setResourceEnabled(resource, true)"
                          >{{ $t('app.tunnels.agent.allow') }}</button>
                        </template>
                        <template v-else-if="resourceState(resource) === 'unverified'">
                          <button
                            type="button"
                            class="btn btn-sm btn-outline-success"
                            :disabled="isResourceBusy(resource.id)"
                            @click="setResourceEnabled(resource, true)"
                          >{{ $t('app.tunnels.agent.verifyAndAllow') }}</button>
                        </template>
                        <template v-else-if="resourceState(resource) === 'problem'">
                          <button
                            type="button"
                            class="btn btn-sm btn-outline-warning"
                            :disabled="isResourceBusy(resource.id)"
                            @click="testResource(resource)"
                          >{{ $t('app.tunnels.agent.retry') }}</button>
                        </template>
                        <button
                          v-if="entry.row.kind !== 'legacy' || (entry.row.resource?.targetMode === 'direct' && entry.row.resource?.type !== 'ssh')"
                          type="button"
                          class="btn btn-sm btn-outline-secondary"
                          @click="editResource(resource)"
                        >{{ $t('app.tunnels.agent.edit') }}</button>
                        <button
                          v-if="entry.row.kind !== 'tunnel'"
                          type="button"
                          class="btn btn-sm btn-outline-danger"
                          :disabled="isResourceBusy(resource.id)"
                          @click="removeResource(resource)"
                        >{{ $t('app.tunnels.actions.delete') }}</button>
                      </div>
                    </div>
                  </div>
                </div>
              </td>
            </tr>
            <tr v-else-if="entry.kind === 'error'" class="tunnel-error-detail-row">
              <td colspan="6">
                <div class="tunnel-error-detail">
                  <div class="tunnel-error-detail-content">
                    <div class="tunnel-error-detail-label">{{ $t('app.tunnels.errorReason') }}</div>
                    <div class="tunnel-error-detail-message">
                      {{ errorDetailText(entry.tunnel) }}
                      <button
                        v-if="entry.tunnel.status === 'auth_required'"
                        type="button"
                        class="tunnel-error-provider-link"
                        @click="$emit('open-provider', entry.tunnel.provider || 'devtunnel')"
                      >
                        {{ $t('app.tunnels.actions.openDevTunnel') }}
                      </button>
                    </div>
                    <div v-if="aiDebugEnabled" class="mt-2">
                      <button
                        type="button"
                        class="btn btn-sm btn-outline-primary ai-debug-action-btn"
                        :disabled="getTunnelAiDebugState(entry.tunnel.id).status === 'analyzing'"
                        @click="$emit('ai-debug', entry.tunnel)"
                      >
                        <i class="bi" :class="getTunnelAiDebugState(entry.tunnel.id).status === 'analyzing' ? 'bi-hourglass-split' : 'bi-magic'" />
                        <span>{{ getAIDebugActionLabel(entry.tunnel.id) }}</span>
                      </button>
                      <div v-if="getTunnelAiDebugState(entry.tunnel.id).result?.reason" class="tunnel-error-ai-summary mt-2">
                        {{ getTunnelAiDebugState(entry.tunnel.id).result.reason }}
                      </div>
                    </div>
                  </div>
                  <CopyIconButton
                    :value="errorDetailText(entry.tunnel)"
                    :title="$t('app.tunnels.actions.copyError')"
                    button-class="tunnel-error-copy-btn"
                  />
                </div>
              </td>
            </tr>
          </template>
        </tbody>
      </table>
    </div>
  </section>
</template>
