import {
  buildAgentPrecheckInput,
  buildAgentResourceInput,
  buildServerResourceInput,
  defaultAgentForm,
  defaultServerForm,
  draftSignature,
  validateAgentForm,
  validateServerInput,
} from './gateway-agent-draft.js'
import { buildResourcesByTunnelId, normalizeJumperIds } from './gateway-resources.js'
import { buildDatabaseTunnelOptions, inferDatabaseEngine, suggestGatewayResourceName } from './gateway-tunnel.js'
import { isValidTargetHost } from './host-validation.js'

export function defaultBatchLocalRow(key = '') {
  return {
    key,
    kind: 'local',
    name: '',
    localHost: '127.0.0.1',
    localPort: '',
    remoteHost: '',
    remotePort: '',
    description: '',
    agent: { ...defaultAgentForm(), enabled: true },
    cliState: { status: 'idle', version: '', message: '' },
    test: { status: 'idle', message: '' },
    prechecked: false,
    tunnelSavedId: 0,
    savedTunnelName: '',
    resourceSaved: false,
    savedResourceId: '',
    error: '',
    expanded: false,
  }
}

export function defaultBatchServerRow(key = '', policyId = '') {
  return {
    key,
    kind: 'server',
    name: '',
    server: { ...defaultServerForm(), policyId },
    keyCheck: null,
    keyChecking: false,
    test: { status: 'idle', message: '' },
    token: '',
    tokenSignature: '',
    savedId: '',
    error: '',
    expanded: false,
  }
}

// Raw hop list without de-duplication. Server rows require exactly one
// original hop; validation must not collapse a repeated or multi-hop chain
// into a single value first.
export function rawBatchChain(chain = []) {
  const result = []
  for (const value of Array.isArray(chain) ? chain : []) {
    const id = Number(value)
    if (Number.isSafeInteger(id) && id > 0) result.push(id)
  }
  return result
}

export function batchChainLabel(chain, jumpers = []) {
  const names = []
  for (const id of normalizeJumperIds(chain)) {
    const jumper = (Array.isArray(jumpers) ? jumpers : []).find((item) => Number(item?.id) === Number(id))
    names.push(jumper?.name || `#${id}`)
  }
  return names.join(' → ')
}

// The shared chain is locked once any row already created a tunnel or resource.
// A remote server row requires a single-hop chain, so adding a hop is blocked
// while one exists, and adding a server is blocked for multi-hop chains.
export function batchChainLocked(rows = []) {
  return (Array.isArray(rows) ? rows : []).some((row) => !!row?.tunnelSavedId || !!row?.savedId)
}

export function batchHasServerRow(rows = []) {
  return (Array.isArray(rows) ? rows : []).some((row) => row?.kind === 'server')
}

export function batchCanAddHop(rows = [], availableCount = 0) {
  return !batchChainLocked(rows) && !batchHasServerRow(rows) && Number(availableCount) > 0
}

export function batchCanAddServer(chain = [], rows = []) {
  return !batchChainLocked(rows) && rawBatchChain(chain).length === 1
}

export function batchServerInput(row, chain, jumpers = []) {
  const raw = rawBatchChain(chain)
  return buildServerResourceInput({
    name: row?.name || '',
    server: { ...(row?.server || {}), jumperId: raw.length === 1 ? raw[0] : '' },
  }, jumpers)
}

export function buildBatchLocalTunnelPayload(row, chain) {
  return {
    name: String(row?.name || '').trim(),
    provider: 'ssh',
    groupId: 0,
    mode: 'local',
    jumperIds: normalizeJumperIds(chain),
    localHost: String(row?.localHost || '').trim(),
    localPort: Number(row?.localPort),
    remoteHost: String(row?.remoteHost || '').trim(),
    remotePort: Number(row?.remotePort),
    autoStart: false,
    status: 'stopped',
    description: String(row?.description || '').trim(),
    devTunnel: null,
    cloudflare: null,
    frp: null,
  }
}

export function batchLocalAgentForm(row, chain) {
  return {
    name: String(row?.name || '').trim(),
    remoteHost: String(row?.remoteHost || '').trim(),
    remotePort: Number(row?.remotePort),
    jumperIds: normalizeJumperIds(chain),
    agent: { ...defaultAgentForm(), ...(row?.agent || {}) },
  }
}

export function batchLocalAgentInput(row, tunnelId, chain, { tunnels = [], resources = [], extra = {} } = {}) {
  return buildAgentResourceInput(batchLocalAgentForm(row, chain), tunnelId, { tunnels, resources, extra })
}

export function batchLocalPrecheckInput(row, chain, { resources = [], jumpers = [] } = {}) {
  return buildAgentPrecheckInput(batchLocalAgentForm(row, chain), { resources, jumpers })
}

export function batchRowSignature(row, chain, jumpers = []) {
  if (row?.kind === 'server') return draftSignature(batchServerInput(row, chain, jumpers))
  const agent = { ...defaultAgentForm(), ...(row?.agent || {}) }
  return draftSignature({
    kind: 'local',
    name: String(row?.name || '').trim(),
    chain: normalizeJumperIds(chain),
    localHost: String(row?.localHost || '').trim(),
    localPort: Number(row?.localPort) || 0,
    remoteHost: String(row?.remoteHost || '').trim(),
    remotePort: Number(row?.remotePort) || 0,
    agent: { ...agent, enabled: !!agent.enabled },
  })
}

function isWildcardHost(host) {
  const value = String(host || '').trim().toLowerCase()
  return value === '' || value === '0.0.0.0' || value === '::' || value === '[::]'
}

export function localPortConflict(row, chain, { tunnels = [], rows = [], ignoreTunnelId = 0 } = {}) {
  const port = Number(row?.localPort) || 0
  if (port <= 0) return null
  const host = String(row?.localHost || '').trim().toLowerCase()
  const overlaps = (otherHost) => {
    const other = String(otherHost || '').trim().toLowerCase()
    return isWildcardHost(host) || isWildcardHost(other) || host === other
  }
  for (const tunnel of Array.isArray(tunnels) ? tunnels : []) {
    if (!tunnel || (tunnel.provider || 'ssh') !== 'ssh') continue
    if ((tunnel.mode || 'local') !== 'local') continue
    if (ignoreTunnelId > 0 && Number(tunnel.id) === Number(ignoreTunnelId)) continue
    if (Number(tunnel.localPort) !== port) continue
    if (!overlaps(tunnel.localHost)) continue
    return { type: 'tunnel', name: String(tunnel.name || '') }
  }
  for (const other of Array.isArray(rows) ? rows : []) {
    if (!other || other.key === row?.key || other.kind !== 'local') continue
    if (Number(other.localPort) !== port) continue
    if (!overlaps(other.localHost)) continue
    return { type: 'batch', name: String(other.name || '') }
  }
  return null
}

export function validateBatchLocalRow(row, {
  chain = [],
  jumpers = [],
  tunnels = [],
  rows = [],
  ignoreTunnelId = 0,
  t,
  nameLimit = 20,
  nameUnits = (text) => String(text || '').length,
} = {}) {
  const name = String(row?.name || '').trim()
  if (!name) return t('app.modals.tunnel.testRequiredFields')
  if (nameUnits(name) > nameLimit) {
    return 'Tunnel name must be <= 20 chars or <= 10 Chinese chars.'
  }
  const lower = name.toLowerCase()
  if ((Array.isArray(tunnels) ? tunnels : []).some((item) => item &&
    !(ignoreTunnelId > 0 && Number(item.id) === Number(ignoreTunnelId)) &&
    String(item.name || '').trim().toLowerCase() === lower)) {
    return t('app.batchAdd.duplicateTunnelName', { name })
  }
  for (const other of Array.isArray(rows) ? rows : []) {
    if (!other || other.key === row?.key) continue
    if (String(other.name || '').trim().toLowerCase() === lower) {
      return t('app.batchAdd.duplicateName', { name })
    }
  }
  const ids = normalizeJumperIds(chain)
  if (!ids.length) return t('app.modals.tunnel.testSelectJumper')
  if (ids.some((id) => !(Array.isArray(jumpers) ? jumpers : []).some((item) => Number(item?.id) === id))) {
    return t('app.batchAdd.jumperUnavailable')
  }
  const localHost = String(row?.localHost || '').trim()
  if (!localHost || !isValidTargetHost(localHost)) return t('app.modals.tunnel.invalidTargetHost')
  const localPort = Number(row?.localPort)
  if (!Number.isInteger(localPort) || localPort < 1 || localPort > 65535) {
    return t('app.modals.tunnel.serverPortInvalid')
  }
  const conflict = localPortConflict(row, chain, { tunnels, rows, ignoreTunnelId })
  if (conflict) {
    return conflict.type === 'batch'
      ? t('app.batchAdd.portConflictBatch', { port: localPort, name: conflict.name || '—' })
      : t('app.batchAdd.portConflict', { port: localPort, name: conflict.name || '—' })
  }
  const remoteHost = String(row?.remoteHost || '').trim()
  const remotePort = Number(row?.remotePort)
  if (!remoteHost || !Number.isInteger(remotePort) || remotePort < 1 || remotePort > 65535) {
    return t('app.modals.tunnel.testRequiredRemote')
  }
  if (!isValidTargetHost(remoteHost)) return t('app.modals.tunnel.invalidTargetHost')
  const agent = row?.agent || {}
  if (agent.enabled) {
    const error = validateAgentForm(batchLocalAgentForm(row, chain), { t })
    if (error) return error
  }
  return ''
}

export function validateBatchServerRow(row, {
  chain = [],
  jumpers = [],
  resources = [],
  rows = [],
  t,
  nameLimit = 20,
  nameUnits = (text) => String(text || '').length,
} = {}) {
  const name = String(row?.name || '').trim()
  if (!name) return t('app.modals.tunnel.testRequiredFields')
  const lower = name.toLowerCase()
  if ((Array.isArray(resources) ? resources : []).some((item) => item && String(item.name || '').trim().toLowerCase() === lower)) {
    return t('app.batchAdd.duplicateName', { name })
  }
  for (const other of Array.isArray(rows) ? rows : []) {
    if (!other || other.key === row?.key) continue
    if (String(other.name || '').trim().toLowerCase() === lower) {
      return t('app.batchAdd.duplicateName', { name })
    }
  }
  const raw = rawBatchChain(chain)
  if (raw.length !== 1) return t('app.modals.tunnel.serverJumperRequired')
  const jumper = (Array.isArray(jumpers) ? jumpers : []).find((item) => Number(item?.id) === raw[0])
  if (!jumper || jumper.needsCredentials) {
    return t('app.batchAdd.jumperUnavailable')
  }
  const input = batchServerInput(row, raw, jumpers)
  return validateServerInput(input, { jumpers, t, nameLimit, nameUnits })
}

// Batch Agent configuration lists only usable SSH Local tunnels that include
// the selected jumper in their complete chain. Ordering and type inference come
// from gateway-tunnel.js; tunnels without linked accounts come first.
export function batchAgentCandidates(tunnels = [], resources = [], jumperId) {
  const id = Number(jumperId)
  if (!Number.isSafeInteger(id) || id <= 0) return []
  const byTunnel = buildResourcesByTunnelId(resources, { tunnels })
  const options = buildDatabaseTunnelOptions(
    Array.isArray(tunnels) ? tunnels : [],
    Array.isArray(resources) ? resources : [],
  )
  const result = []
  for (const tunnel of options) {
    if (!tunnel) continue
    if ((tunnel.provider || 'ssh') !== 'ssh') continue
    if ((tunnel.mode || 'local') !== 'local') continue
    const chain = normalizeJumperIds(tunnel.jumperIds)
    if (!chain.includes(id)) continue
    const linkedResources = byTunnel.get(Number(tunnel.id)) || []
    const inferredEngine = tunnel.inferredEngine || inferDatabaseEngine(tunnel)
    result.push({
      tunnel,
      id: Number(tunnel.id),
      name: String(tunnel.name || ''),
      chain,
      chainKey: chain.join('>'),
      remoteHost: String(tunnel.remoteHost || ''),
      remotePort: Number(tunnel.remotePort) || 0,
      inferredEngine,
      linkedResources,
      linkedCount: linkedResources.length,
      configured: linkedResources.length > 0,
      status: String(tunnel.status || ''),
    })
  }
  return result
}

export function batchAgentResourceName(baseName, resources = []) {
  return suggestGatewayResourceName(baseName, resources)
}

export function agentFormFromResource(resource) {
  const base = defaultAgentForm()
  if (!resource) return { ...base, enabled: true }
  return {
    ...base,
    enabled: true,
    id: String(resource.id || ''),
    name: String(resource.name || ''),
    type: String(resource.type || ''),
    username: String(resource.username || ''),
    password: '',
    policyId: String(resource.policyId || ''),
    database: String(resource.database || ''),
    tls: !!resource.tls,
    cliPath: String(resource.cliPath || ''),
    timeoutSeconds: Number(resource.timeoutSeconds) || 120,
    maxRows: Number(resource.maxRows) || 1000,
  }
}

export function newAgentFormForTunnel(tunnel, policies = [], resources = []) {
  const sqlPolicies = (Array.isArray(policies) ? policies : []).filter((policy) => policy?.type === 'sql')
  const defaultPolicy = sqlPolicies.find((policy) => policy.mode === 'readonly') ||
    sqlPolicies.find((policy) => policy.mode === 'allowlist')
  const base = defaultAgentForm()
  return {
    ...base,
    enabled: true,
    type: inferDatabaseEngine(tunnel) || '',
    policyId: defaultPolicy?.id || '',
    name: suggestGatewayResourceName(String(tunnel?.name || ''), resources),
  }
}

// Save uses the exact same draft builders as single creation. A row that
// already created its tunnel keeps the returned id so a retry never creates a
// second tunnel; a row whose resource was saved is never submitted again.
export function buildBatchAgentInput(agentForm, tunnel, { tunnels = [], resources = [], extra = {} } = {}) {
  const tunnelId = Number(tunnel?.id ?? tunnel?.tunnelId) || 0
  const tunnelFormLike = {
    name: String(tunnel?.name || ''),
    remoteHost: String(tunnel?.remoteHost || ''),
    remotePort: Number(tunnel?.remotePort) || 0,
    jumperIds: normalizeJumperIds(tunnel?.jumperIds ?? tunnel?.chain),
    agent: { ...defaultAgentForm(), ...(agentForm || {}) },
  }
  return buildAgentResourceInput(tunnelFormLike, tunnelId, { tunnels, resources, extra })
}
