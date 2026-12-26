import { computed, ref } from 'vue'
import * as backend from '../../wailsjs/go/main/App'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import {
  buildAgentStatsByJumperId,
  isDynamicResource,
} from '../utils/gateway-resources'

// Application-level gateway snapshot. The module owns a single instance so
// that the providers page, tunnel list and gateway page all read and write the
// same authoritative state even before the gateway page was ever opened.

const state = ref(null)
const loadStatus = ref('idle')
const loadError = ref('')
const rowBusyIds = ref(new Set())
const rowErrors = ref({})
const expandedErrorIds = ref(new Set())

let requestSeq = 0
let appliedSeq = 0
let inflight = null
let eventStop = null
let pendingOperations = 0
let batchOperations = 0
let batchNeedsRefresh = false

function errorText(err) {
  return String(err?.message ?? err ?? '')
}

function applyState(updated, ticket = ++requestSeq) {
  if (!updated || typeof updated !== 'object') return false
  if (ticket < appliedSeq) return false
  appliedSeq = ticket
  state.value = updated
  const validIds = new Set((updated.resources ?? []).map(row => String(row.id)))
  const nextErrors = Object.fromEntries(
    Object.entries(rowErrors.value).filter(([id]) => validIds.has(String(id))),
  )
  if (Object.keys(nextErrors).length !== Object.keys(rowErrors.value).length) rowErrors.value = nextErrors
  const nextExpanded = new Set([...expandedErrorIds.value].filter(id => validIds.has(String(id))))
  if (nextExpanded.size !== expandedErrorIds.value.size) expandedErrorIds.value = nextExpanded
  return true
}

function ensureLoaded(options = {}) {
  const force = !!options.force
  if (inflight) {
    if (!force) return inflight
    return inflight.then(() => ensureLoaded({ force: true }))
  }
  if (!force && loadStatus.value === 'ready') return Promise.resolve(true)
  const ticket = ++requestSeq
  if (!state.value) loadStatus.value = 'loading'
  loadError.value = ''
  const request = (async () => {
    try {
      const updated = await backend.GetGateway()
      if (ticket !== requestSeq) return false
      applyState(updated, ticket)
      loadStatus.value = 'ready'
      loadError.value = ''
      return true
    } catch (err) {
      if (ticket !== requestSeq) return false
      loadStatus.value = 'error'
      loadError.value = errorText(err)
      return false
    } finally {
      if (inflight === request) inflight = null
    }
  })()
  inflight = request
  return request
}

function refresh() {
  return ensureLoaded({ force: true })
}

function beginOperation() {
  pendingOperations++
  batchOperations++
}

function endOperation({ refreshAfter = false } = {}) {
  pendingOperations = Math.max(0, pendingOperations - 1)
  if (refreshAfter) batchNeedsRefresh = true
  if (pendingOperations > 0) return
  const shouldRefresh = batchNeedsRefresh || batchOperations > 1
  batchOperations = 0
  batchNeedsRefresh = false
  if (shouldRefresh) void ensureLoaded({ force: true })
}

async function mutate(action) {
  const ticket = ++requestSeq
  const updated = await action()
  if (applyState(updated, ticket)) {
    loadStatus.value = 'ready'
    loadError.value = ''
  }
  return updated
}

function setRowBusy(id, active) {
  const key = String(id)
  const next = new Set(rowBusyIds.value)
  if (active) next.add(key)
  else next.delete(key)
  rowBusyIds.value = next
}

function isRowBusy(id) {
  return rowBusyIds.value.has(String(id))
}

function setRowError(id, message) {
  const key = String(id)
  rowErrors.value = { ...rowErrors.value, [key]: message }
  const next = new Set(expandedErrorIds.value)
  next.add(key)
  expandedErrorIds.value = next
}

function clearRowError(id) {
  const key = String(id)
  if (key in rowErrors.value) {
    const nextErrors = { ...rowErrors.value }
    delete nextErrors[key]
    rowErrors.value = nextErrors
  }
  if (expandedErrorIds.value.has(key)) {
    const next = new Set(expandedErrorIds.value)
    next.delete(key)
    expandedErrorIds.value = next
  }
}

function toggleRowError(id) {
  const key = String(id)
  const next = new Set(expandedErrorIds.value)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  expandedErrorIds.value = next
}

function resourceById(id) {
  const key = String(id)
  return (state.value?.resources ?? []).find(row => String(row.id) === key) ?? null
}

async function setResourceEnabled(id, enabled) {
  const key = String(id)
  if (!key || rowBusyIds.value.has(key)) return false
  const row = resourceById(id)
  if (!row) return false
  clearRowError(key)
  setRowBusy(key, true)
  beginOperation()
  let ok = false
  try {
    if (enabled && !row.verified && !isDynamicResource(row)) {
      // Fixed targets must pass verification before access can be granted.
      await mutate(() => backend.TestGatewayResource(row.id))
    }
    await mutate(() => backend.EnableGatewayResource(row.id, enabled))
    ok = true
  } catch (err) {
    setRowError(key, errorText(err))
  } finally {
    setRowBusy(key, false)
    endOperation({ refreshAfter: !ok })
  }
  return ok
}

function toggleResource(row) {
  if (!row?.id) return Promise.resolve(false)
  return setResourceEnabled(row.id, !row.enabled)
}

async function testResource(id) {
  const key = String(id)
  if (!key || rowBusyIds.value.has(key)) return false
  clearRowError(key)
  setRowBusy(key, true)
  beginOperation()
  let ok = false
  try {
    await mutate(() => backend.TestGatewayResource(id))
    ok = true
  } catch (err) {
    setRowError(key, errorText(err))
  } finally {
    setRowBusy(key, false)
    endOperation({ refreshAfter: !ok })
  }
  return ok
}

async function saveResource(input) {
  beginOperation()
  let ok = false
  try {
    const updated = await mutate(() => backend.SaveGatewayResource(input))
    ok = true
    return updated
  } finally {
    endOperation({ refreshAfter: !ok })
  }
}

async function removeResource(id) {
  const key = String(id)
  if (!key || rowBusyIds.value.has(key)) return false
  clearRowError(key)
  setRowBusy(key, true)
  beginOperation()
  let ok = false
  try {
    await mutate(() => backend.DeleteGatewayResource(id))
    ok = true
  } catch (err) {
    setRowError(key, errorText(err))
  } finally {
    setRowBusy(key, false)
    endOperation({ refreshAfter: !ok })
  }
  return ok
}

async function resolveDuplicateTunnelAgents(input) {
  beginOperation()
  let ok = false
  try {
    const updated = await mutate(() => backend.ResolveDuplicateTunnelAgents(input))
    ok = true
    return updated
  } finally {
    endOperation({ refreshAfter: !ok })
  }
}

async function setToolPermission(key, enabled) {
  beginOperation()
  let ok = false
  try {
    const updated = await mutate(() => backend.SetGatewayToolPermission(key, enabled))
    ok = true
    return updated
  } finally {
    endOperation({ refreshAfter: !ok })
  }
}

function startGatewayEvents() {
  if (eventStop) return
  if (typeof EventsOn !== 'function') return
  const stopCreated = EventsOn('gateway:ssh-created', () => {
    void ensureLoaded({ force: true })
  })
  const stopState = EventsOn('gateway:state-changed', () => {
    void ensureLoaded({ force: true })
  })
  eventStop = () => {
    if (typeof stopCreated === 'function') stopCreated()
    if (typeof stopState === 'function') stopState()
  }
}

function stopGatewayEvents() {
  if (typeof eventStop === 'function') eventStop()
  eventStop = null
}

const agentStatsByJumperId = computed(() => buildAgentStatsByJumperId(state.value?.resources ?? []))
const gatewayLoadState = computed(() => {
  if (loadStatus.value === 'ready') return 'ready'
  if (loadStatus.value === 'error') return 'error'
  return 'loading'
})

export function useGatewayResources() {
  return {
    state,
    loadStatus,
    loadError,
    gatewayLoadState,
    rowBusyIds,
    rowErrors,
    expandedErrorIds,
    agentStatsByJumperId,
    applyState,
    ensureLoaded,
    refresh,
    setRowBusy,
    isRowBusy,
    setRowError,
    clearRowError,
    toggleRowError,
    setResourceEnabled,
    toggleResource,
    testResource,
    saveResource,
    removeResource,
    resolveDuplicateTunnelAgents,
    setToolPermission,
    resourceById,
    startGatewayEvents,
    stopGatewayEvents,
  }
}
