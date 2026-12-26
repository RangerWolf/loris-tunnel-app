// Pure helpers for the gateway resource snapshot.
// One snapshot drives jumper statistics, tunnel rows and the gateway pages so
// that every surface agrees on what "Agent allowed" means.

export function isAgentVerificationPending(resource) {
  return resource?.verificationPending === true &&
    (resource?.problem ?? '') === ''
}

export function isAgentAllowed(resource) {
  return resource?.enabled === true &&
    (resource?.verified === true || resource?.verificationPending === true) &&
    (resource?.problem ?? '') === ''
}

export function normalizeJumperIds(raw) {
  const ids = []
  const seen = new Set()
  for (const value of Array.isArray(raw) ? raw : []) {
    const id = Number(value)
    if (!Number.isSafeInteger(id) || id <= 0 || seen.has(id)) continue
    seen.add(id)
    ids.push(id)
  }
  return ids
}

export function resourceJumperIds(resource) {
  return normalizeJumperIds(resource?.jumperIds)
}

export function isDirectResource(resource) {
  return resource?.targetMode === 'direct'
}

export function isStandaloneSshResource(resource) {
  return resource?.type === 'ssh' && isDirectResource(resource)
}

export function isDatabaseResource(resource) {
  return Boolean(resource) && resource.type !== 'ssh'
}

// Bound database Agent resources attached to one SSH local tunnel.
// Matches stable tunnelRef/syncId first and falls back to numeric tunnelId.
export function boundDatabaseResourcesForTunnel(resources, tunnel) {
  if (!tunnel) return []
  const tunnelId = Number(tunnel.id) || 0
  const syncId = String(tunnel.syncId || '').trim()
  const out = []
  const seen = new Set()
  for (const resource of Array.isArray(resources) ? resources : []) {
    if (!resource?.id || !isDatabaseResource(resource) || isDirectResource(resource)) continue
    const ref = String(resource.tunnelRef || '').trim()
    const matches = (ref && syncId) ? ref === syncId : (tunnelId > 0 && Number(resource.tunnelId) === tunnelId)
    if (!matches) continue
    const key = String(resource.id)
    if (seen.has(key)) continue
    seen.add(key)
    out.push(resource)
  }
  return out
}

// Unique allowed resources across the whole snapshot, preserving saved
// authorizations whose session verification is pending while MCP is stopped.
export function summarizeAllowedResources(resources) {
  const seen = new Set()
  let ssh = 0
  let database = 0
  for (const resource of Array.isArray(resources) ? resources : []) {
    if (!resource?.id || !isAgentAllowed(resource)) continue
    const id = String(resource.id)
    if (seen.has(id)) continue
    seen.add(id)
    if (resource.type === 'ssh') ssh++
    else if (isDatabaseResource(resource)) database++
  }
  return { total: ssh + database, ssh, database }
}

export function countVerificationPendingAllowedResources(resources) {
  const seen = new Set()
  let pending = 0
  for (const resource of Array.isArray(resources) ? resources : []) {
    if (!resource?.id || !isAgentAllowed(resource) || !isAgentVerificationPending(resource)) continue
    const id = String(resource.id)
    if (seen.has(id)) continue
    seen.add(id)
    pending++
  }
  return pending
}

export function allowedResourcesByCategory(resources, category) {
  const seen = new Set()
  const out = []
  for (const resource of Array.isArray(resources) ? resources : []) {
    if (!resource?.id || !isAgentAllowed(resource)) continue
    const id = String(resource.id)
    if (seen.has(id)) continue
    if (category === 'ssh' && resource.type !== 'ssh') continue
    if (category === 'database' && !isDatabaseResource(resource)) continue
    seen.add(id)
    out.push(resource)
  }
  return out
}

export function summarizeVisibleAllowedResources(resources, toolPermissions) {
  const saved = summarizeAllowedResources(resources)
  if (!toolPermissions || typeof toolPermissions !== 'object') {
    return {
      ...saved,
      visibleTotal: saved.total,
      visibleSsh: saved.ssh,
      visibleDatabase: saved.database,
    }
  }
  const visibleSsh = toolPermissions.ssh ? saved.ssh : 0
  const visibleDatabase = toolPermissions.database ? saved.database : 0
  return {
    ...saved,
    visibleTotal: visibleSsh + visibleDatabase,
    visibleSsh,
    visibleDatabase,
  }
}

// Allowed resources indexed by jumper id (outer) and resource id (inner).
// A multi-hop resource appears under every hop, but once per hop even when the
// configuration repeats an id.
export function indexAllowedByJumper(resources) {
  const result = new Map()
  for (const resource of Array.isArray(resources) ? resources : []) {
    if (!resource?.id || !isAgentAllowed(resource)) continue
    const resourceId = String(resource.id)
    for (const id of resourceJumperIds(resource)) {
      if (!result.has(id)) result.set(id, new Map())
      result.get(id).set(resourceId, resource)
    }
  }
  return result
}

export function buildAgentStatsByJumperId(resources) {
  const stats = new Map()
  const index = indexAllowedByJumper(resources)
  for (const [jumperId, entries] of index.entries()) {
    let ssh = 0
    let database = 0
    const resourceIds = []
    for (const [resourceId, resource] of entries.entries()) {
      resourceIds.push(resourceId)
      if (resource.type === 'ssh') ssh++
      else database++
    }
    stats.set(jumperId, {
      total: resourceIds.length,
      ssh,
      database,
      resourceIds,
    })
  }
  return stats
}

export function agentStatsForJumper(stats, jumperId) {
  const id = Number(jumperId)
  if (!Number.isSafeInteger(id) || id <= 0) return { total: 0, ssh: 0, database: 0, resourceIds: [] }
  if (stats instanceof Map) return stats.get(id) ?? { total: 0, ssh: 0, database: 0, resourceIds: [] }
  return stats?.[String(id)] ?? { total: 0, ssh: 0, database: 0, resourceIds: [] }
}

export function allowedResourcesForJumper(resources, jumperId) {
  const id = Number(jumperId)
  const index = indexAllowedByJumper(resources)
  return [...(index.get(id)?.values() ?? [])]
}

// Bound resources (database connections and bound SSH) indexed by the
// resolved tunnel id. Direct resources and invalid bindings never appear here
// so every resource has exactly one management entry.
export function buildResourcesByTunnelId(resources, options = {}) {
  const result = new Map()
  const { databases } = splitGatewayResources(resources, options)
  for (const resource of databases) {
    const tunnelId = Number(resource.tunnelId) || 0
    if (tunnelId <= 0) continue
    if (!result.has(tunnelId)) result.set(tunnelId, [])
    result.get(tunnelId).push(resource)
  }
  return result
}

export function resourcesForTunnel(resourcesByTunnelId, tunnelId) {
  const id = Number(tunnelId) || 0
  if (id <= 0) return []
  if (resourcesByTunnelId instanceof Map) return resourcesByTunnelId.get(id) ?? []
  return resourcesByTunnelId?.[String(id)] ?? []
}

const BINDING_PROBLEMS = new Set([
  'associated SSH local tunnel is missing or invalid',
  'associated SSH jumper is missing or requires credentials',
  'duplicate jumper in tunnel',
  'invalid connection mode',
])

export function isBindingProblem(problem) {
  return BINDING_PROBLEMS.has(String(problem ?? '').trim())
}

// Mirrors backend eligible()/resolveTunnelJumpers(): only SSH local tunnels
// with a remote target and a fully usable jumper chain can host resources.
export function resolvableSshLocalTunnels(tunnels, jumpers) {
  const result = new Map()
  const jumpersProvided = Array.isArray(jumpers)
  const jumperById = new Map()
  for (const jumper of jumpersProvided ? jumpers : []) {
    if (!jumper) continue
    const id = Number(jumper.id)
    if (Number.isSafeInteger(id) && id > 0) jumperById.set(id, jumper)
  }
  for (const tunnel of Array.isArray(tunnels) ? tunnels : []) {
    if (!tunnel) continue
    const id = Number(tunnel.id) || 0
    if (id <= 0) continue
    const provider = String(tunnel.provider || 'ssh').trim().toLowerCase() || 'ssh'
    if (provider !== 'ssh') continue
    const mode = String(tunnel.mode || 'local').trim().toLowerCase() || 'local'
    if (mode !== 'local') continue
    if (!String(tunnel.remoteHost || '').trim() || !(Number(tunnel.remotePort) > 0)) continue
    const chain = []
    const seen = new Set()
    let duplicate = false
    for (const value of Array.isArray(tunnel.jumperIds) ? tunnel.jumperIds : []) {
      const jumperId = Number(value)
      if (!Number.isSafeInteger(jumperId) || jumperId <= 0) continue
      if (seen.has(jumperId)) {
        duplicate = true
        break
      }
      seen.add(jumperId)
      chain.push(jumperId)
    }
    if (duplicate || !chain.length) continue
    if (jumpersProvided) {
      const usable = chain.every((jumperId) => {
        const jumper = jumperById.get(jumperId)
        return Boolean(jumper) && !jumper.needsCredentials
      })
      if (!usable) continue
    }
    result.set(id, tunnel)
  }
  return result
}

// Standalone SSH servers are direct SSH resources. Direct databases and any
// resource whose binding cannot be resolved are legacy entries that remain
// manageable but are not offered as new creation flows.
export function splitGatewayResources(resources, options = {}) {
  const servers = []
  const databases = []
  const legacy = []
  const resolvable = Array.isArray(options?.tunnels)
    ? resolvableSshLocalTunnels(options.tunnels, options.jumpers)
    : null
  for (const resource of Array.isArray(resources) ? resources : []) {
    if (!resource) continue
    if (isStandaloneSshResource(resource)) {
      servers.push(resource)
      continue
    }
    if (isDatabaseResource(resource) && isDirectResource(resource)) {
      legacy.push(resource)
      continue
    }
    if (resource.type === 'ssh') {
      // Bound SSH resources predate standalone servers; they have no new
      // creation flow and must stay reachable through the repair list.
      legacy.push(resource)
      continue
    }
    if (isDatabaseResource(resource)) {
      const tunnelId = Number(resource.tunnelId) || 0
      const unresolved = tunnelId <= 0 ||
        isBindingProblem(resource.problem) ||
        (resolvable !== null && !resolvable.has(tunnelId))
      if (unresolved) legacy.push(resource)
      else databases.push(resource)
      continue
    }
    legacy.push(resource)
  }
  return { servers, databases, legacy }
}

export function resourceAgentState(resource) {
  if (!resource) return 'none'
  const problem = String(resource.problem ?? '')
  if (problem === 'connection verification required') return 'unverified'
  if (problem) return 'problem'
  if (isAgentAllowed(resource)) return 'allowed'
  if (resource.verified === true || resource.verificationPending === true) return 'denied'
  return 'unverified'
}

export function aggregateAgentState(resources) {
  const list = Array.isArray(resources) ? resources : []
  if (!list.length) return { state: 'none', allowedCount: 0, total: 0, resources: [] }
  let allowedCount = 0
  let hasProblem = false
  let hasUnverified = false
  for (const resource of list) {
    const state = resourceAgentState(resource)
    if (state === 'allowed') allowedCount++
    else if (state === 'problem') hasProblem = true
    else if (state === 'unverified') hasUnverified = true
  }
  let state = 'denied'
  if (allowedCount > 0) state = 'allowed'
  else if (hasProblem) state = 'problem'
  else if (hasUnverified) state = 'unverified'
  return { state, allowedCount, total: list.length, resources: list }
}

export function isDynamicResource(resource) {
  return resource?.type === 'ssh' && resource?.sshTargetMode === 'dynamic'
}

export function resourceTypeKey(resource) {
  return resource?.type === 'ssh' ? 'server' : (resource?.type || 'database')
}

// Target summary shared by the tunnel detail rows and the allowed-resources
// dialog. Never includes credentials.
export function resourceTargetSummary(resource) {
  if (!resource) return ''
  if (isDynamicResource(resource)) {
    const port = Number(resource.targetPort) || 0
    const scope = resource.sshTargetScope === 'any'
      ? 'any'
      : (Array.isArray(resource.sshTargetCidrs) ? resource.sshTargetCidrs.join(', ') : '')
    return { dynamic: true, port, scope }
  }
  const host = resource.resolvedHost || resource.targetHost || ''
  const port = Number(resource.resolvedPort || resource.targetPort) || 0
  return { dynamic: false, host, port, address: resource.address || (host && port ? `${host}:${port}` : host) }
}

export function gatewayPolicyName(policies, policyId) {
  const found = (Array.isArray(policies) ? policies : []).find(policy => policy?.id === policyId)
  return found?.name ?? ''
}
