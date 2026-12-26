import { inferDatabaseEngine, suggestGatewayResourceName } from './gateway-tunnel.js'
import { isValidTargetHost } from './host-validation.js'

export function defaultAgentForm() {
  return {
    enabled: false,
    id: '',
    name: '',
    type: '',
    username: '',
    password: '',
    hasSavedPassword: false,
    clearPassword: false,
    policyId: '',
    database: '',
    tls: false,
    cliPath: '',
    timeoutSeconds: 120,
    maxRows: 1000,
  }
}

export function hydrateAgentFormFromResource(resource) {
  if (!resource || typeof resource !== 'object') return defaultAgentForm()
  return {
    enabled: Boolean(resource.enabled),
    id: String(resource.id || ''),
    name: String(resource.name || ''),
    type: String(resource.type || ''),
    username: String(resource.username || ''),
    password: '',
    hasSavedPassword: Boolean(resource.hasSavedPassword),
    clearPassword: false,
    policyId: String(resource.policyId || ''),
    database: String(resource.database || ''),
    tls: Boolean(resource.tls),
    cliPath: String(resource.cliPath || ''),
    timeoutSeconds: Number(resource.timeoutSeconds) || 120,
    maxRows: Number(resource.maxRows) || 1000,
  }
}

function normalizeListenHost(host) {
  const value = String(host || '').trim().toLowerCase()
  return !value || value === 'localhost' ? '127.0.0.1' : value
}

export function tunnelRouteChanged(baseline, form) {
  if (!baseline || !form) return true
  const oldIds = (Array.isArray(baseline.jumperIds) ? baseline.jumperIds : []).map(Number).filter(Boolean)
  const newIds = (Array.isArray(form.jumperIds) ? form.jumperIds : []).map(Number).filter(Boolean)
  if (form.appendNewJumper) return true
  if (String(baseline.remoteHost || '').trim() !== String(form.remoteHost || '').trim()) return true
  if (Number(baseline.remotePort || 0) !== Number(form.remotePort || 0)) return true
  if (oldIds.length !== newIds.length) return true
  for (let i = 0; i < oldIds.length; i++) {
    if (oldIds[i] !== newIds[i]) return true
  }
  return false
}

export function tunnelNetworkChanged(baseline, form) {
  if (!baseline || !form) return true
  if (normalizeListenHost(baseline.localHost) !== normalizeListenHost(form.localHost)) return true
  if (Number(baseline.localPort || 0) !== Number(form.localPort || 0)) return true
  return tunnelRouteChanged(baseline, form)
}

export function tunnelMetadataChanged(baseline, form) {
  if (!baseline || !form) return true
  return String(baseline.name || '').trim() !== String(form.name || '').trim() ||
    Number(baseline.groupId || 0) !== Number(form.groupId || 0) ||
    String(baseline.description || '').trim() !== String(form.description || '').trim() ||
    Boolean(baseline.autoStart) !== Boolean(form.autoStart)
}

export function agentFormFieldsChanged(baseline, current) {
  if (!baseline) return Boolean(current?.enabled || current?.id || current?.username || current?.password)
  return String(baseline.type || '') !== String(current?.type || '') ||
    String(baseline.username || '').trim() !== String(current?.username || '').trim() ||
    String(current?.password || '') !== '' ||
    Boolean(current?.clearPassword) ||
    String(baseline.policyId || '') !== String(current?.policyId || '') ||
    String(baseline.database || '').trim() !== String(current?.database || '').trim() ||
    Boolean(baseline.tls) !== Boolean(current?.tls) ||
    String(baseline.cliPath || '').trim() !== String(current?.cliPath || '').trim() ||
    Number(baseline.timeoutSeconds || 120) !== Number(current?.timeoutSeconds || 120) ||
    Number(baseline.maxRows || 1000) !== Number(current?.maxRows || 1000)
}

export function defaultServerForm() {
  return {
    jumperId: '',
    targetMode: 'fixed',
    targetHost: '',
    targetPort: 22,
    targetScope: 'whitelist',
    targetCidrsText: '',
    anyTargetConfirmed: false,
    testTargetHost: '',
    username: '',
    authType: 'ssh_key',
    password: '',
    passphrase: '',
    keyPath: '',
    keySource: 'local',
    bypassHostVerification: false,
    policyId: '',
  }
}

// A single jumper's syncId is forwarded only when present. New jumpers created
// before their first sync have no syncId; the backend accepts an empty list.
export function serverJumperRefs(jumperIds, jumpers) {
  const refs = []
  for (const id of Array.isArray(jumperIds) ? jumperIds : []) {
    const jumper = (Array.isArray(jumpers) ? jumpers : []).find((item) => Number(item?.id) === Number(id))
    if (jumper?.syncId) refs.push(jumper.syncId)
  }
  return refs
}

export function buildServerResourceInput(tunnelForm, jumpers) {
  const s = tunnelForm?.server || {}
  const dynamic = s.targetMode === 'dynamic'
  const jumperId = Number(s.jumperId)
  const jumperIds = Number.isSafeInteger(jumperId) && jumperId > 0 ? [jumperId] : []
  const authType = s.authType || 'ssh_key'
  const keySource = authType === 'ssh_key' ? (s.keySource === 'jumper' ? 'jumper' : 'local') : ''
  // Login passwords and local key passphrases are separate inputs. Jumper keys
  // and SSH Agent never forward a local passphrase.
  const password = authType === 'password'
    ? String(s.password || '')
    : (authType === 'ssh_key' && keySource === 'local' ? String(s.passphrase || '') : '')
  return {
    id: '',
    name: String(tunnelForm?.name || '').trim(),
    groupId: Math.max(0, Number(tunnelForm?.groupId) || 0),
    type: 'ssh',
    targetMode: 'direct',
    targetHost: dynamic ? '' : String(s.targetHost || '').trim(),
    targetPort: Number(s.targetPort) || 0,
    sshTargetMode: dynamic ? 'dynamic' : '',
    sshTargetScope: dynamic ? (s.targetScope === 'any' ? 'any' : 'whitelist') : '',
    sshTargetCidrs: dynamic && s.targetScope !== 'any'
      ? String(s.targetCidrsText || '').split(/[\n,]/).map((item) => item.trim()).filter(Boolean)
      : [],
    jumperRefs: serverJumperRefs(jumperIds, jumpers),
    jumperIds,
    tunnelId: 0,
    policyId: String(s.policyId || ''),
    enabled: false,
    username: String(s.username || '').trim(),
    authType,
    keyPath: authType === 'ssh_key' ? String(s.keyPath || '').trim() : '',
    keySource,
    bypassHostVerification: !!s.bypassHostVerification,
    database: '',
    cliPath: '',
    tls: false,
    timeoutSeconds: 30,
    maxRows: 1000,
    password,
    verificationToken: '',
    anyTargetConfirmed: dynamic && s.targetScope === 'any' && !!s.anyTargetConfirmed,
    testTargetHost: dynamic ? String(s.testTargetHost || '').trim() : '',
  }
}

export function validateServerInput(input, { jumpers = [], t, nameLimit = 20, nameUnits = (text) => String(text || '').length } = {}) {
  if (!input.name) return t('app.modals.tunnel.testRequiredFields')
  if (nameUnits(input.name) > nameLimit) {
    return 'Tunnel name must be <= 20 chars or <= 10 Chinese chars.'
  }
  if (input.jumperIds.length !== 1) return t('app.modals.tunnel.serverJumperRequired')
  const jumper = (Array.isArray(jumpers) ? jumpers : []).find((item) => Number(item?.id) === Number(input.jumperIds[0]))
  if (!jumper) return t('app.modals.tunnel.serverJumperRequired')
  if (jumper.needsCredentials) return t('app.modals.tunnel.jumperUnavailable')
  if (!Number.isInteger(input.targetPort) || input.targetPort < 1 || input.targetPort > 65535) {
    return t('app.modals.tunnel.serverPortInvalid')
  }
  if (input.sshTargetMode === 'dynamic') {
    if (input.authType === 'password') return t('gateway.errDynamicPasswordUnsupported')
    if (input.sshTargetScope === 'whitelist') {
      if (!input.sshTargetCidrs.length) return t('app.modals.tunnel.serverWhitelistRequired')
    } else if (!input.anyTargetConfirmed) {
      return t('app.modals.tunnel.serverAnyConfirmRequired')
    }
  } else {
    if (!input.targetHost) return t('app.modals.tunnel.serverHostRequired')
    if (!isValidTargetHost(input.targetHost)) return t('app.modals.tunnel.invalidTargetHost')
  }
  if (!input.username) return t('app.modals.tunnel.serverUserRequired')
  if (input.authType === 'ssh_key' && !input.keyPath) return t('app.modals.tunnel.serverKeyRequired')
  if (input.authType === 'password' && !input.password) return t('app.modals.tunnel.serverPasswordRequired')
  if (!input.policyId) return t('app.modals.tunnel.serverPolicyRequired')
  return ''
}

// Redis, Elasticsearch and MongoDB clients accept connections without a
// username (no-auth or default user). Other engines require one.
export const OPTIONAL_USERNAME_ENGINES = ['redis', 'elasticsearch', 'mongodb']

export function agentUsernameRequired(type) {
  return !OPTIONAL_USERNAME_ENGINES.includes(String(type || ''))
}

export function validateAgentForm(tunnelForm, { t } = {}) {
  const a = tunnelForm?.agent || {}
  const type = a.type || inferDatabaseEngine({ name: tunnelForm?.name, remotePort: tunnelForm?.remotePort })
  if (!type) return t('app.modals.tunnel.agentTypeRequired')
  if (!String(a.username || '').trim() && agentUsernameRequired(type)) return t('app.modals.tunnel.agentUsernameRequired')
  if (!String(a.policyId || '').trim()) return t('app.modals.tunnel.agentPolicyRequired')
  return ''
}

export function boundTunnelRoute(tunnel) {
  return {
    remoteHost: String(tunnel?.remoteHost || '').trim(),
    remotePort: Number(tunnel?.remotePort) || 0,
    jumperIds: (tunnel?.jumperIds || []).map(Number),
  }
}

export function databaseCredentialContext(form, chain) {
  const agent = form.agent
  return JSON.stringify([
    String(form.remoteHost || '').trim(), Number(form.remotePort), chain,
    agent?.type || inferDatabaseEngine(form), agent?.username?.trim(),
    agent?.database?.trim(), agent?.tls,
  ])
}

export function serverCredentialContext(server, chain) {
  return JSON.stringify([
    chain, server.targetMode, server.targetHost, server.targetPort,
    server.targetScope, server.targetCidrsText, server.username,
    server.authType, server.keySource, server.keyPath, server.bypassHostVerification,
  ])
}

export function buildAgentResourceInput(tunnelForm, tunnelId, { tunnels = [], resources = [], extra = {} } = {}) {
  const a = tunnelForm?.agent || {}
  const tunnel = (Array.isArray(tunnels) ? tunnels : []).find((item) => Number(item?.id) === Number(tunnelId))
  const type = a.type || inferDatabaseEngine({ name: tunnelForm?.name, remotePort: tunnelForm?.remotePort })
  const baseName = String(tunnelForm?.name || tunnel?.name || '').trim()
  const existingId = String(a.id || '')
  return {
    id: existingId,
    name: existingId ? String(a.name || baseName) : (a.name || suggestGatewayResourceName(baseName, resources)),
    type,
    targetMode: '',
    targetHost: '',
    targetPort: 0,
    sshTargetMode: '',
    sshTargetScope: '',
    sshTargetCidrs: [],
    jumperRefs: [],
    jumperIds: [],
    tunnelId: Number(tunnelId) || 0,
    expectedTunnelRoute: boundTunnelRoute(tunnelForm),
    policyId: String(a.policyId || ''),
    enabled: false,
    username: String(a.username || '').trim(),
    authType: '',
    keyPath: '',
    keySource: '',
    bypassHostVerification: true,
    database: String(a.database || '').trim(),
    cliPath: String(a.cliPath || '').trim(),
    tls: !!a.tls,
    timeoutSeconds: Number(a.timeoutSeconds) || 120,
    maxRows: Number(a.maxRows) || 1000,
    password: String(a.password || ''),
    clearPassword: Boolean(a.clearPassword) && !String(a.password || ''),
    verificationToken: extra.verificationToken || '',
    anyTargetConfirmed: false,
    testTargetHost: '',
  }
}

// Temporary direct draft used only to pre-check a database before its tunnel
// exists. It is never passed to SaveGatewayResource.
export function buildAgentPrecheckInput(tunnelForm, { resources = [], jumpers = [] } = {}) {
  const a = tunnelForm?.agent || {}
  const chain = []
  const seen = new Set()
  for (const value of Array.isArray(tunnelForm?.jumperIds) ? tunnelForm.jumperIds : []) {
    const id = Number(value)
    if (!Number.isSafeInteger(id) || id <= 0 || seen.has(id)) continue
    seen.add(id)
    chain.push(id)
  }
  const type = a.type || inferDatabaseEngine({ name: tunnelForm?.name, remotePort: tunnelForm?.remotePort })
  const baseName = String(tunnelForm?.name || '').trim()
  return {
    id: '',
    name: suggestGatewayResourceName(baseName || 'precheck', resources),
    type,
    targetMode: 'direct',
    targetHost: String(tunnelForm?.remoteHost || '').trim(),
    targetPort: Number(tunnelForm?.remotePort) || 0,
    sshTargetMode: '',
    sshTargetScope: '',
    sshTargetCidrs: [],
    jumperRefs: serverJumperRefs(chain, jumpers),
    jumperIds: chain,
    tunnelId: 0,
    policyId: String(a.policyId || ''),
    enabled: false,
    username: String(a.username || '').trim(),
    authType: '',
    keyPath: '',
    keySource: '',
    bypassHostVerification: true,
    database: String(a.database || '').trim(),
    cliPath: String(a.cliPath || '').trim(),
    tls: !!a.tls,
    timeoutSeconds: Number(a.timeoutSeconds) || 120,
    maxRows: Number(a.maxRows) || 1000,
    password: String(a.password || ''),
    verificationToken: '',
    anyTargetConfirmed: false,
    testTargetHost: '',
  }
}

// Signatures only need to detect edits between a test and its save. Hash the
// payload so long-lived state never holds an extra plaintext copy of secrets.
export function draftSignature(input) {
  const text = JSON.stringify({ ...input, verificationToken: '' })
  let h1 = 0x811c9dc5
  let h2 = 0x01000193
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i)
    h1 = Math.imul(h1 ^ code, 0x01000193) >>> 0
    h2 = Math.imul(h2 ^ code, 0x85ebca6b) >>> 0
  }
  return h1.toString(16).padStart(8, '0') + h2.toString(16).padStart(8, '0')
}
