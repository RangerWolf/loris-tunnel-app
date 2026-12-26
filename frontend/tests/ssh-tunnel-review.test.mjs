import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'
import { test } from 'node:test'
import {
  agentFormFieldsChanged,
  buildAgentPrecheckInput,
  buildAgentResourceInput,
  buildServerResourceInput,
  databaseCredentialContext,
  defaultAgentForm,
  defaultServerForm,
  draftSignature,
  serverCredentialContext,
  tunnelMetadataChanged,
  tunnelNetworkChanged,
  tunnelRouteChanged,
  validateAgentForm,
  validateServerInput,
} from '../src/utils/gateway-agent-draft.js'
import {
  batchRowSignature,
  defaultBatchLocalRow,
  defaultBatchServerRow,
  validateBatchLocalRow,
  validateBatchServerRow,
} from '../src/utils/gateway-batch.js'
import {
  boundDatabaseResourcesForTunnel,
  buildAgentStatsByJumperId,
  buildResourcesByTunnelId,
  isBindingProblem,
  resolvableSshLocalTunnels,
  splitGatewayResources,
} from '../src/utils/gateway-resources.js'

const source = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
const translator = (key) => key
const normalizeJumperIdList = (ids) => {
  const out = []
  const seen = new Set()
  for (const value of Array.isArray(ids) ? ids : []) {
    const id = Number(value)
    if (!Number.isSafeInteger(id) || id <= 0 || seen.has(id)) continue
    seen.add(id)
    out.push(id)
  }
  return out
}
const t = (key, params = {}) => (params && Object.keys(params).length ? `${key}:${JSON.stringify(params)}` : key)

const jumpers = [
  { id: 1, name: 'jumper-a', syncId: 'sync-a', host: '10.0.0.1', port: 22, user: 'ops' },
  { id: 2, name: 'jumper-b', syncId: 'sync-b', host: '10.0.0.2', port: 22, user: 'ops' },
  { id: 3, name: 'jumper-c', host: '10.0.0.3', port: 22, user: 'ops', needsCredentials: true },
]
const policies = [
  { id: 'ssh-ro', name: 'SSH Read-Only', type: 'ssh', mode: 'readonly' },
  { id: 'sql-ro', name: 'SQL Read-Only', type: 'sql', mode: 'readonly' },
]
const batchOpts = { t: translator, nameLimit: 20, nameUnits: (text) => String(text || '').length }

function slice(startMarker, endMarker) {
  const start = source.indexOf(startMarker)
  const end = source.indexOf(endMarker, start)
  assert.ok(start >= 0 && end > start, `cannot slice ${startMarker}`)
  return source.slice(start, end)
}

test('new server drafts enable host verification while saved rows keep their value', () => {
  const fresh = defaultServerForm()
  assert.equal(fresh.bypassHostVerification, false)
  assert.equal(fresh.passphrase, '')
  assert.equal(fresh.password, '')
  const editor = readFileSync(new URL('../src/components/pages/GatewayConnectionEditor.vue', import.meta.url), 'utf8')
  assert.match(editor, /bypassHostVerification:\s*row \? row\.bypassHostVerification === true : false/)
  assert.match(editor, /bypassHostVerification:\s*!db\.value && form\.value\.bypassHostVerification/)
  assert.match(source, /serverKeyCheck\.value = reply \?\? \{ status: 'CONNECTION_FAILED' \}/)
})

test('server payload keeps login password and local key passphrase separate', () => {
  const base = {
    name: 'ops-server',
    server: {
      ...defaultServerForm(),
      jumperId: 1,
      targetHost: '10.0.0.9',
      targetPort: 22,
      username: 'root',
      keyPath: '/home/ops/.ssh/id_ed25519',
      policyId: 'ssh-ro',
    },
  }
  const localKey = buildServerResourceInput({
    ...base,
    server: { ...base.server, authType: 'ssh_key', keySource: 'local', password: 'old-login', passphrase: 'key-phrase' },
  }, jumpers)
  assert.equal(localKey.password, 'key-phrase')
  assert.equal(localKey.keySource, 'local')
  assert.equal(localKey.bypassHostVerification, false)

  const jumperKey = buildServerResourceInput({
    ...base,
    server: { ...base.server, authType: 'ssh_key', keySource: 'jumper', password: 'old-login', passphrase: 'key-phrase' },
  }, jumpers)
  assert.equal(jumperKey.password, '')
  assert.equal(jumperKey.keySource, 'jumper')

  const agentKey = buildServerResourceInput({
    ...base,
    server: { ...base.server, authType: 'ssh_agent', password: 'old-login', passphrase: 'key-phrase' },
  }, jumpers)
  assert.equal(agentKey.password, '')
  assert.equal(agentKey.keySource, '')
  assert.equal(agentKey.keyPath, '')

  const passwordAuth = buildServerResourceInput({
    ...base,
    server: { ...base.server, authType: 'password', password: 'login-secret', passphrase: 'key-phrase' },
  }, jumpers)
  assert.equal(passwordAuth.password, 'login-secret')
  assert.equal(passwordAuth.keyPath, '')

  const confirmed = buildServerResourceInput({
    ...base,
    server: { ...base.server, bypassHostVerification: true },
  }, jumpers)
  assert.equal(confirmed.bypassHostVerification, true)
})

test('server validation rejects missing-credential jumpers and dynamic passwords', () => {
  const fixed = buildServerResourceInput({
    name: 'ops-server',
    server: {
      ...defaultServerForm(),
      jumperId: 1,
      targetHost: '10.0.0.9',
      targetPort: 22,
      username: 'root',
      keyPath: '/home/ops/.ssh/id_ed25519',
      policyId: 'ssh-ro',
    },
  }, jumpers)
  const opts = { jumpers, t: translator, nameLimit: 20 }
  assert.equal(validateServerInput({ ...fixed, jumperIds: [3] }, opts), 'app.modals.tunnel.jumperUnavailable')
  assert.equal(validateServerInput({ ...fixed, jumperIds: [1, 2] }, opts), 'app.modals.tunnel.serverJumperRequired')
  assert.equal(
    validateServerInput({ ...fixed, sshTargetMode: 'dynamic', authType: 'password', password: 'x' }, opts),
    'gateway.errDynamicPasswordUnsupported',
  )
  assert.equal(validateServerInput({ ...fixed, authType: 'password', password: '' }, opts), 'app.modals.tunnel.serverPasswordRequired')
  assert.equal(validateServerInput({ ...fixed, keyPath: '' }, opts), 'app.modals.tunnel.serverKeyRequired')
  assert.match(source, /if \(!jumper \|\| jumper\.needsCredentials\) \{\s*serverKeyCheck\.value = \{ status: t\('app\.modals\.tunnel\.jumperUnavailable'\) \}/)
})

test('database account rules allow empty passwords and optional usernames per engine', () => {
  const form = (agent) => ({ name: 'db', remotePort: 3306, agent: { ...defaultAgentForm(), ...agent } })
  // MySQL accepts an empty password but still requires a username.
  assert.equal(validateAgentForm(form({ type: 'mysql', username: 'reader', policyId: 'sql-ro' }), { t: translator }), '')
  assert.equal(validateAgentForm(form({ type: 'mysql', username: '', policyId: 'sql-ro' }), { t: translator }), 'app.modals.tunnel.agentUsernameRequired')
  // Redis/Elasticsearch/MongoDB may connect without a username or password.
  for (const type of ['redis', 'elasticsearch', 'mongodb']) {
    assert.equal(validateAgentForm(form({ type, username: '', password: '', policyId: 'sql-ro' }), { t: translator }), '', type)
  }
  assert.equal(validateAgentForm(form({ type: 'mysql', username: 'reader' }), { t: translator }), 'app.modals.tunnel.agentPolicyRequired')

  const local = (agentOverrides = {}) => {
    const row = defaultBatchLocalRow('row-1')
    Object.assign(row, {
      name: 'batch-db',
      localHost: '127.0.0.1',
      localPort: 23306,
      remoteHost: 'db.internal',
      remotePort: 3306,
    })
    row.agent = {
      ...row.agent,
      enabled: true,
      type: 'mysql',
      username: 'reader',
      password: '',
      policyId: 'sql-ro',
      ...agentOverrides,
    }
    return row
  }
  const ctx = { chain: [1], jumpers, tunnels: [], rows: [], t: translator, nameLimit: 20, nameUnits: (v) => String(v || '').length }
  assert.equal(validateBatchLocalRow(local(), { ...ctx, rows: [local()] }), '')
  assert.equal(validateBatchLocalRow(local({ type: 'redis', username: '' }), ctx), '')
  assert.equal(validateBatchLocalRow(local({ type: 'mongodb', username: '' }), ctx), '')
  assert.equal(validateBatchLocalRow(local({ type: 'mysql', username: '' }), ctx), 'app.modals.tunnel.agentUsernameRequired')
})

test('batch server validation uses the raw chain and rejects unusable jumpers', () => {
  const server = defaultBatchServerRow('row-s', 'ssh-ro')
  Object.assign(server, { name: 'ops-server' })
  server.server = {
    ...server.server,
    jumperId: 1,
    targetHost: '10.0.0.9',
    targetPort: 22,
    username: 'root',
    keyPath: '/home/ops/.ssh/id_ed25519',
  }
  const ctx = { jumpers, resources: [], rows: [server], t: translator, nameLimit: 20, nameUnits: (v) => String(v || '').length }
  assert.equal(validateBatchServerRow(server, { ...ctx, chain: [1] }), '')
  assert.equal(validateBatchServerRow(server, { ...ctx, chain: [1, 1] }), 'app.modals.tunnel.serverJumperRequired')
  assert.equal(validateBatchServerRow(server, { ...ctx, chain: [1, 2] }), 'app.modals.tunnel.serverJumperRequired')
  assert.equal(validateBatchServerRow(server, { ...ctx, chain: [3] }), 'app.batchAdd.jumperUnavailable')
  assert.equal(server.server.bypassHostVerification, false)
  const sourceText = readFileSync(new URL('../src/components/modals/SSHBatchModal.vue', import.meta.url), 'utf8')
  assert.match(sourceText, /if \(input\.jumperIds\?\.length !== 1\) \{\s*row\.keyCheck = \{ status: t\('app\.modals\.tunnel\.serverJumperRequired'\) \}/)
  assert.match(sourceText, /if \(!jumper \|\| jumper\.needsCredentials\) \{\s*row\.keyCheck = \{ status: t\('app\.batchAdd\.jumperUnavailable'\) \}/)
})

test('row signatures are hashed and never retain plaintext credentials', () => {
  const row = defaultBatchLocalRow('row-1')
  Object.assign(row, {
    name: 'batch-db',
    localHost: '127.0.0.1',
    localPort: 23306,
    remoteHost: 'db.internal',
    remotePort: 3306,
  })
  row.agent = { ...row.agent, enabled: true, username: 'reader', password: 'secret-password', policyId: 'sql-ro', type: 'mysql' }
  const sig = batchRowSignature(row, [1], jumpers)
  assert.match(sig, /^[0-9a-f]{16}$/)
  assert.equal(sig.includes('secret-password'), false)
  const other = batchRowSignature({ ...row, agent: { ...row.agent, password: 'another-secret' } }, [1], jumpers)
  assert.notEqual(sig, other)
  assert.equal(other.includes('another-secret'), false)
  assert.notEqual(sig, batchRowSignature(row, [1, 2], jumpers))

  const server = defaultBatchServerRow('row-s', 'ssh-ro')
  server.name = 'ops-server'
  server.server = {
    ...server.server,
    jumperId: 1,
    targetHost: '10.0.0.9',
    targetPort: 22,
    username: 'root',
    keyPath: '/home/ops/.ssh/id_ed25519',
    password: 'ssh-password',
  }
  const serverSig = batchRowSignature(server, [1], jumpers)
  assert.match(serverSig, /^[0-9a-f]{16}$/)
  assert.equal(serverSig.includes('ssh-password'), false)
})

test('invalid bindings leave the tunnel list and never count as allowed agents', () => {
  const fixtureJumpers = [
    { id: 1, name: 'A' },
    { id: 2, name: 'B', needsCredentials: true },
    { id: 3, name: 'C' },
  ]
  const fixtureTunnels = [
    { id: 10, name: 'T1', provider: 'ssh', mode: 'local', jumperIds: [1], remoteHost: 'db.internal', remotePort: 3306 },
    { id: 11, name: 'T2', provider: 'ssh', mode: 'local', jumperIds: [2], remoteHost: 'db.internal', remotePort: 3306 },
    { id: 12, name: 'T3', provider: 'ssh', mode: 'local', jumperIds: [1, 1], remoteHost: 'db.internal', remotePort: 3306 },
    { id: 13, name: 'T4', provider: 'ssh', mode: 'local', jumperIds: [1], remoteHost: '', remotePort: 0 },
    { id: 14, name: 'CF', provider: 'cloudflare', mode: 'auto', jumperIds: [], remoteHost: '', remotePort: 0 },
  ]
  const resources = [
    { id: 'R1', name: 'valid-db', type: 'mysql', targetMode: '', tunnelId: 10, jumperIds: [1], enabled: true, verified: true, problem: '' },
    { id: 'R2', name: 'zero-tunnel', type: 'mysql', targetMode: '', tunnelId: 0, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid' },
    { id: 'R3', name: 'missing-tunnel', type: 'mysql', targetMode: '', tunnelId: 99, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid' },
    { id: 'R4', name: 'needs-credentials', type: 'mysql', targetMode: '', tunnelId: 11, jumperIds: [2], enabled: false, verified: false, problem: 'associated SSH jumper is missing or requires credentials' },
    { id: 'R5', name: 'duplicate-hop', type: 'mysql', targetMode: '', tunnelId: 12, jumperIds: [1], enabled: false, verified: false, problem: 'duplicate jumper in tunnel' },
    { id: 'R6', name: 'no-target', type: 'mysql', targetMode: '', tunnelId: 13, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid' },
    { id: 'R7', name: 'ssh-server', type: 'ssh', targetMode: 'direct', targetHost: '10.0.0.9', targetPort: 22, jumperIds: [1], enabled: true, verified: true, problem: '' },
    { id: 'R8', name: 'bound-ssh', type: 'ssh', targetMode: '', tunnelId: 10, jumperIds: [1], enabled: false, verified: false, problem: '' },
    { id: 'R9', name: 'direct-db', type: 'mysql', targetMode: 'direct', targetHost: 'old.internal', targetPort: 3306, jumperIds: [1], enabled: false, verified: false, problem: 'connection verification required' },
    { id: 'R10', name: 'broken-binding', type: 'mysql', targetMode: '', tunnelId: 10, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid' },
    { id: 'R11', name: 'unverified-db', type: 'mysql', targetMode: '', tunnelId: 10, jumperIds: [1], enabled: true, verified: false, problem: 'connection verification required' },
    { id: 'R12', name: 'cf-tunnel-db', type: 'mysql', targetMode: '', tunnelId: 14, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid' },
  ]
  assert.equal(isBindingProblem('associated SSH jumper is missing or requires credentials'), true)
  assert.equal(isBindingProblem('connection verification required'), false)

  const resolvable = resolvableSshLocalTunnels(fixtureTunnels, fixtureJumpers)
  assert.deepEqual([...resolvable.keys()], [10])

  const split = splitGatewayResources(resources, { tunnels: fixtureTunnels, jumpers: fixtureJumpers })
  assert.deepEqual(split.servers.map((r) => r.id), ['R7'])
  assert.deepEqual(split.databases.map((r) => r.id).sort(), ['R1', 'R11'])
  assert.deepEqual(
    split.legacy.map((r) => r.id).sort(),
    ['R10', 'R12', 'R2', 'R3', 'R4', 'R5', 'R6', 'R8', 'R9'].sort(),
  )
  // Every resource has exactly one management entry.
  assert.equal(split.servers.length + split.databases.length + split.legacy.length, resources.length)

  const byTunnel = buildResourcesByTunnelId(resources, { tunnels: fixtureTunnels, jumpers: fixtureJumpers })
  assert.deepEqual([...byTunnel.keys()], [10])
  assert.deepEqual(byTunnel.get(10).map((r) => r.id).sort(), ['R1', 'R11'])

  const stats = buildAgentStatsByJumperId(resources)
  // R1 (valid bound database) and R7 (standalone SSH server) are the only
  // allowed entries; invalid, problem and denied resources never inflate the
  // provider's "Agent 已开" count.
  assert.equal(stats.get(1).total, 2)
  assert.deepEqual(stats.get(1).resourceIds, ['R1', 'R7'])
  assert.equal(stats.get(2), undefined)
})

test('captureSSHModeDraft drops secrets but keeps non-sensitive fields', () => {
  const block = slice('function captureSSHModeDraft(mode)', '\nfunction clearAgentVerification()')
  const ctx = {
    SSH_MODES: new Set(['local', 'remote', 'dynamic', 'server']),
    tunnelForm: {
      jumperIds: [1, 2],
      nextJumperId: 3,
      appendNewJumper: true,
      localHost: '127.0.0.1',
      localPort: 13306,
      remoteHost: 'db.internal',
      remotePort: 3306,
      agent: { ...defaultAgentForm(), enabled: true, username: 'reader', password: 'agent-secret', policyId: 'sql-ro', type: 'mysql' },
      server: {
        ...defaultServerForm(),
        jumperId: 1,
        targetHost: '10.0.0.9',
        username: 'root',
        password: 'server-secret',
        passphrase: 'key-secret',
        targetMode: 'dynamic',
        targetScope: 'any',
        anyTargetConfirmed: true,
        policyId: 'ssh-ro',
      },
    },
    normalizeJumperIdList,
    defaultAgentForm,
    defaultServerForm,
  }
  const draft = runInNewContext(`${block}; captureSSHModeDraft('server')`, ctx)
  assert.deepEqual(draft.jumperIds, [1, 2])
  assert.equal(draft.remoteHost, 'db.internal')
  assert.equal(draft.agent.username, 'reader')
  assert.equal(draft.agent.password, '')
  assert.equal(draft.server.targetHost, '10.0.0.9')
  assert.equal(draft.server.password, '')
  assert.equal(draft.server.passphrase, '')
  assert.equal(draft.server.anyTargetConfirmed, false)
  assert.equal(JSON.stringify(draft).includes('secret'), false)
})

test('editing an existing tunnel can never switch to server creation mode', async () => {
  const block = slice('async function persistTunnel()', '\nasync function toggleTunnel(tunnel)')
  const ctx = {
    tunnelSubmitting: { value: false },
    tunnelTest: { status: 'idle' },
    agentTest: { status: 'idle' },
    tunnelFormEpoch: 0,
    agentDraftVersion: 0,
    document: { getElementById: () => null },
    t: (key) => key,
    tunnelForm: { provider: 'ssh', mode: 'server', name: 'existing', frpProxyName: '' },
    pendingAgentConfig: { value: null },
    editingTunnelId: { value: 7 },
    tunnelValidationError: { value: '' },
  }
  const persistTunnel = runInNewContext(`${block}; persistTunnel`, ctx)
  await persistTunnel()
  assert.equal(ctx.tunnelValidationError.value, 'app.modals.tunnel.serverModeCreateOnly')
})

test('save guards reject double submit and submitting while tests are running', async () => {
  const block = slice('async function persistTunnel()', '\nasync function toggleTunnel(tunnel)')
  const busy = runInNewContext(`${block}; persistTunnel`, {
    tunnelSubmitting: { value: true },
    tunnelTest: { status: 'idle' },
    agentTest: { status: 'idle' },
    tunnelValidationError: { value: 'untouched' },
  })
  await busy()
  const testing = runInNewContext(`${block}; persistTunnel`, {
    tunnelSubmitting: { value: false },
    tunnelTest: { status: 'testing' },
    agentTest: { status: 'idle' },
    tunnelValidationError: { value: 'untouched' },
  })
  await testing()
  const agentTesting = runInNewContext(`${block}; persistTunnel`, {
    tunnelSubmitting: { value: false },
    tunnelTest: { status: 'idle' },
    agentTest: { status: 'testing' },
    tunnelValidationError: { value: 'untouched' },
  })
  await agentTesting()
  assert.match(source, /if \(tunnelSubmitting\.value\) return\s*if \(tunnelTest\.status === 'testing' \|\| agentTest\?\.status === 'testing'\) return/)
})

test('tunnelMatchesPayload compares saved SSH fields including local and dynamic settings', () => {
  const block = slice('function tunnelMatchesPayload(tunnel, payload)', '\nasync function persistTunnel()')
  const matches = runInNewContext(`${block}; tunnelMatchesPayload`, {
    tunnelProvider: (tunnel) => tunnel?.provider || 'ssh',
    normalizeJumperIdList,
  })
  const tunnel = {
    name: 'db', provider: 'ssh', mode: 'local', jumperIds: [1, 2],
    remoteHost: 'db.internal', remotePort: 3306,
  }
  const payload = {
    name: 'db', provider: 'ssh', mode: 'local', jumperIds: [1, 2],
    remoteHost: 'db.internal', remotePort: 3306,
  }
  assert.equal(matches(tunnel, payload), true)
  assert.equal(matches(tunnel, { ...payload, jumperIds: [2, 1] }), false)
  assert.equal(matches(tunnel, { ...payload, remoteHost: 'other.internal' }), false)
  assert.equal(matches(tunnel, { ...payload, remotePort: 3307 }), false)
  for (const field of [{ localPort: 19001 }, { localHost: '127.0.0.1' }, { description: 'new' }, { groupId: 1 }, { autoStart: true }]) {
    assert.equal(matches(tunnel, { ...payload, ...field }), false)
  }
  assert.equal(matches({ ...tunnel, mode: 'dynamic', remoteHost: '', remotePort: 0 }, {
    name: 'db', provider: 'ssh', mode: 'dynamic', jumperIds: [1, 2],
  }), true)
  assert.equal(matches(tunnel, { ...payload, name: 'other' }), false)
})

test('uncertain CreateTunnel replies are reconciled before reporting or retrying', async () => {
  const matchBlock = slice('function tunnelMatchesPayload(tunnel, payload)', '\nasync function persistTunnel()')
  const persistBlock = slice('async function persistTunnel()', '\nasync function toggleTunnel(tunnel)')
  const created = []
  let createCalls = 0
  let loadCalls = 0
  const payload = {
    name: 'recover-tunnel', provider: 'ssh', mode: 'local', jumperIds: [1],
    localHost: '127.0.0.1', localPort: 10022, remoteHost: 'db.internal', remotePort: 3306,
  }
  const ctx = {
    tunnelSubmitting: { value: false },
    tunnelTest: { status: 'idle' },
    agentTest: { status: 'idle' },
    tunnelFormEpoch: 0,
    agentDraftVersion: 0,
    document: { getElementById: () => null },
    t: (key) => key,
    tunnelForm: {
      provider: 'ssh', mode: 'local', name: 'recover-tunnel', frpProxyName: '',
      jumperIds: [1], appendNewJumper: false, localHost: '127.0.0.1', localPort: 10022,
      remoteHost: 'db.internal', remotePort: 3306, description: '',
      agent: { enabled: false }, server: defaultServerForm(),
    },
    normalizeJumperIdList,
    resetInlineJumperValidation() {},
    tunnelValidationError: { value: '' },
    validateAgentForm: () => '',
    editingTunnelId: { value: null },
    editingTunnelBaseline: { value: null },
    editingAgentBaseline: { value: null },
    editingTunnelDuplicates: { value: [] },
    agentFormFieldsChanged,
    tunnelRouteChanged,
    tunnelNetworkChanged,
    tunnelMetadataChanged,
    boundDatabaseResourcesForTunnel,
    tunnels: { value: [] },
    buildTunnelPayload: () => payload,
    devTunnelServiceOwner: () => null,
    cloudflareHostnameOwner: () => null,
    nameUnits: (value) => String(value).length,
    TUNNEL_LIMITS: { name: 20 },
    isValidTargetHost: () => true,
    devTunnelExpirationError: () => '',
    devTunnelNameError: () => '',
    normalizeDevTunnelName: (value) => value,
    devTunnelNameOwner: () => null,
    devTunnelNameTakenRemotely: () => false,
    isValidHostname: () => true,
    logEvent() {},
    async CreateTunnel(input) {
      createCalls += 1
      created.push({ ...input, id: 501 })
      throw new Error('Call to main.App.CreateTunnel timed out. Request ID: local-test')
    },
    async GetState() {
      loadCalls += 1
      return { tunnels: created.map((item) => ({ ...item })) }
    },
    async loadStateFromBackend() {
      loadCalls += 1
      ctx.tunnels.value = created.map((item) => ({ ...item }))
    },
    showTunnelModal: { value: true },
    clearTunnelSensitiveDrafts() {},
    errorMessage: (err) => err?.message || String(err),
    pendingAgentConfig: { value: null },
    agentSaveError: { value: '' },
    refreshTunnelAfterAgentSave: async () => {},
    runAgentConfigStage: async () => true,
  }
  ctx.tunnelProvider = (tunnel) => tunnel?.provider || 'ssh'
  const persistTunnel = runInNewContext(`${matchBlock}\n${persistBlock}; persistTunnel`, ctx)
  await persistTunnel()
  assert.equal(createCalls, 1)
  assert.equal(loadCalls, 2)
  assert.equal(ctx.showTunnelModal.value, false)
  assert.equal(ctx.tunnelValidationError.value, '')

  // A definitive update rejection should leave the editor open and surface the error.
  ctx.editingTunnelId.value = 501
  ctx.showTunnelModal.value = true
  ctx.buildTunnelPayload = () => ({ ...payload, localPort: 19001 })
  ctx.UpdateTunnel = async () => { throw new Error('tunnel is running, stop it before editing') }
  ctx.UpdateTunnelSmart = async (id, p) => ({ tunnel: await ctx.UpdateTunnel(id, p), action: 'updated_stopped' })
  await persistTunnel()
  assert.equal(loadCalls, 2)
  assert.equal(ctx.showTunnelModal.value, true)
  assert.match(ctx.tunnelValidationError.value, /stop it before editing/)
  assert.equal(ctx.tunnels.value[0].localPort, 10022)
})

test('staged save carries the original target and credentials across jumper and tunnel writes', async () => {
  const persistBlock = slice('async function persistTunnel()', '\nasync function toggleTunnel(tunnel)')
  const routeBlock = slice('function tunnelRouteSnapshot()', '\nasync function checkTunnelServerKey()')
  const form = {
    provider: 'ssh', mode: 'local', name: 'orders', jumperIds: [1], appendNewJumper: true,
    localHost: '127.0.0.1', localPort: 10022, remoteHost: 'a.internal', remotePort: 3306,
    agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', password: 'fake-original' },
  }
  let forwarded
  let submitted
  const ctx = {
    tunnelForm: form,
    t,
    tunnelFormEpoch: 0,
    tunnelSubmitting: { value: false },
    tunnelTest: { status: 'idle' },
    agentTest: { status: 'idle' },
    agentPrechecked: false,
    applyingInlineJumper: false,
    document: { getElementById: () => null },
    normalizeJumperIdList,
    resetInlineJumperValidation() {},
    tunnelValidationError: { value: '' },
    validateAgentForm: () => '',
    editingTunnelId: { value: null },
    editingTunnelBaseline: { value: null },
    editingAgentBaseline: { value: null },
    editingTunnelDuplicates: { value: [] },
    agentFormFieldsChanged,
    tunnelRouteChanged,
    tunnelNetworkChanged,
    tunnelMetadataChanged,
    boundDatabaseResourcesForTunnel,
    tunnels: { value: [] },
    jumpers: { value: [{ id: 1 }] },
    inlineJumperForm: {},
    buildJumperPayload: () => ({}),
    validateJumperPayload: () => '',
    getNextTunnelJumperCandidate: () => '',
    buildTunnelPayload: () => {
      const { agent, appendNewJumper, ...payload } = form
      return { ...payload }
    },
    nameUnits: (name) => name.length,
    TUNNEL_LIMITS: { name: 20 },
    logEvent() {},
    errorMessage: (error) => error.message,
    pendingAgentConfig: { value: null },
    agentSaveError: { value: '' },
    async CreateJumper() {
      form.agent.password = '' // A form reset during the asynchronous write.
      return { id: 2, name: 'second-hop' }
    },
    async CreateTunnel(payload) {
      forwarded = payload
      form.remoteHost = 'b.internal'
      form.agent.password = 'fake-other-target'
      return { ...payload, id: 9 }
    },
    async refreshTunnelAfterAgentSave() {},
    async runAgentConfigStage(id, submission) {
      submitted = { id, ...submission }
    },
  }
  const persistTunnel = runInNewContext(`${routeBlock}\n${persistBlock}; persistTunnel`, ctx)
  await persistTunnel()
  assert.equal(ctx.tunnelValidationError.value, '')
  assert.equal(forwarded.remoteHost, 'a.internal')
  assert.deepEqual(Array.from(forwarded.jumperIds), [1, 2])
  assert.equal(submitted.id, 9)
  assert.equal(submitted.route.targetHost, 'a.internal')
  assert.equal(submitted.form.remoteHost, 'a.internal')
  assert.equal(submitted.form.agent.password === 'fake-original', true)
})

test('agent test for a changed route pre-checks only the new target', async () => {
  const routeBlock = slice('function tunnelRouteSnapshot()', '\nasync function checkTunnelServerKey()')
  const testBlock = slice('async function testTunnelAgent()', '\nasync function detectTunnelAgentCli()')
  const calls = []
  const ctx = {
    tunnelFormEpoch: 0,
    agentDraftVersion: 0,
    tunnelValidationError: { value: '' },
    tunnelForm: {
      name: 'orders', provider: 'ssh', mode: 'local',
      remoteHost: 'b.internal', remotePort: 3307, jumperIds: [1, 2], appendNewJumper: false,
      agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', username: 'reader', password: 'pw', policyId: 'sql-ro' },
      server: defaultServerForm(),
    },
    pendingAgentConfig: { value: null },
    editingTunnelId: { value: 7 },
    tunnels: { value: [{ id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] }] },
    editingTunnelBaseline: { value: { id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] } },
    editingAgentBaseline: { value: null },
    agentFormFieldsChanged,
    boundDatabaseResourcesForTunnel,
    gatewayState: { value: { resources: [] } },
    jumpers: { value: jumpers },
    agentTest: { status: 'idle', message: '', token: '', signature: '' },
    agentPrechecked: false,
    normalizeJumperIdList,
    validateAgentForm: (form, opts) => validateAgentForm(form, opts),
    t,
    buildAgentResourceInput,
    buildAgentPrecheckInput,
    async TestGatewayConnectionDraft(input) {
      calls.push(input)
      return { verificationToken: 'precheck-token' }
    },
    formatAgentError: (message) => message,
  }
  const { testTunnelAgent, tunnelRouteSnapshot } = runInNewContext(
    `${routeBlock}\n${testBlock}; ({ testTunnelAgent, tunnelRouteSnapshot })`,
    ctx,
  )
  await testTunnelAgent()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].targetMode, 'direct')
  assert.equal(calls[0].tunnelId, 0)
  assert.equal(calls[0].targetHost, 'b.internal')
  assert.equal(calls[0].targetPort, 3307)
  assert.deepEqual(calls[0].jumperIds, [1, 2])
  assert.equal(calls[0].password, 'pw')
  assert.equal(ctx.agentTest.status, 'success')
  assert.equal(ctx.agentTest.token, '')
  assert.match(ctx.agentTest.message, /agentPrecheckPassed/)
  assert.match(ctx.agentTest.message, /b\.internal:3307/)
  assert.equal(ctx.agentPrechecked, true)
  assert.deepEqual(JSON.parse(JSON.stringify(tunnelRouteSnapshot())), { targetHost: 'b.internal', targetPort: 3307, jumperIds: [1, 2] })
})

test('unchanged route uses a bound draft token and clears it when the target changes', async () => {
  const routeBlock = slice('function tunnelRouteSnapshot()', '\nasync function checkTunnelServerKey()')
  const testBlock = slice('async function testTunnelAgent()', '\nasync function detectTunnelAgentCli()')
  const calls = []
  const ctx = {
    tunnelFormEpoch: 0,
    agentDraftVersion: 0,
    tunnelValidationError: { value: '' },
    tunnelForm: {
      name: 'orders', provider: 'ssh', mode: 'local',
      remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1], appendNewJumper: false,
      agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', username: 'reader', password: 'pw', policyId: 'sql-ro' },
      server: defaultServerForm(),
    },
    pendingAgentConfig: { value: null },
    editingTunnelId: { value: 7 },
    tunnels: { value: [{ id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] }] },
    editingTunnelBaseline: { value: { id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] } },
    editingAgentBaseline: { value: null },
    agentFormFieldsChanged,
    boundDatabaseResourcesForTunnel,
    gatewayState: { value: { resources: [] } },
    jumpers: { value: jumpers },
    agentTest: { status: 'idle', message: '', token: '', signature: '' },
    agentPrechecked: false,
    normalizeJumperIdList,
    validateAgentForm: (form, opts) => validateAgentForm(form, opts),
    t,
    buildAgentResourceInput,
    buildAgentPrecheckInput,
    draftSignature,
    async TestGatewayConnectionDraft(input) {
      calls.push(input)
      return { verificationToken: 'bound-token' }
    },
    formatAgentError: (message) => message,
  }
  const testTunnelAgent = runInNewContext(`${routeBlock}\n${testBlock}; testTunnelAgent`, ctx)
  await testTunnelAgent()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].targetMode, '')
  assert.equal(calls[0].tunnelId, 7)
  assert.deepEqual(calls[0].jumperIds, [])
  assert.equal(ctx.agentTest.token, 'bound-token')
  assert.equal(ctx.agentTest.status, 'success')
  assert.equal(ctx.agentPrechecked, false)

  // Editing the route invalidates the token and only pre-checks the new target.
  ctx.tunnelForm.remoteHost = 'b.internal'
  await testTunnelAgent()
  assert.equal(calls.length, 2)
  assert.equal(calls[1].targetMode, 'direct')
  assert.equal(calls[1].targetHost, 'b.internal')
  assert.equal(ctx.agentTest.token, '')
  assert.equal(ctx.agentPrechecked, true)
})

for (const change of ['edit', 'reopen']) test(`slow agent test replies never overwrite a draft after ${change}`, async () => {
  const routeBlock = slice('function tunnelRouteSnapshot()', '\nasync function checkTunnelServerKey()')
  const testBlock = slice('async function testTunnelAgent()', '\nasync function detectTunnelAgentCli()')
  let resolveRequest
  const ctx = {
    tunnelFormEpoch: 0,
    agentDraftVersion: 0,
    tunnelValidationError: { value: '' },
    tunnelForm: {
      name: 'old', provider: 'ssh', mode: 'local',
      remoteHost: 'old.internal', remotePort: 3306, jumperIds: [1], appendNewJumper: false,
      agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', username: 'reader', password: 'pw', policyId: 'sql-ro' },
      server: defaultServerForm(),
    },
    pendingAgentConfig: { value: null },
    editingTunnelId: { value: 7 },
    tunnels: { value: [{ id: 7, name: 'old', provider: 'ssh', mode: 'local', remoteHost: 'old.internal', remotePort: 3306, jumperIds: [1] }] },
    gatewayState: { value: { resources: [] } },
    jumpers: { value: jumpers },
    agentTest: { status: 'idle', message: '', token: '', signature: '' },
    agentPrechecked: false,
    normalizeJumperIdList,
    validateAgentForm: (form, opts) => validateAgentForm(form, opts),
    t,
    buildAgentResourceInput,
    buildAgentPrecheckInput,
    TestGatewayConnectionDraft: () => new Promise((resolve) => { resolveRequest = resolve }),
    formatAgentError: (message) => message,
  }
  const testTunnelAgent = runInNewContext(`${routeBlock}\n${testBlock}; testTunnelAgent`, ctx)
  const pending = testTunnelAgent()
  if (change === 'reopen') ctx.tunnelFormEpoch += 1
  else ctx.agentDraftVersion += 1
  ctx.agentTest = { status: 'idle', message: '', token: '', signature: '' }
  ctx.tunnelForm.remoteHost = 'new.internal'
  resolveRequest({ verificationToken: 'late-token' })
  await pending
  assert.equal(ctx.agentTest.status, 'idle')
  assert.equal(ctx.agentTest.token, '')
  assert.equal(ctx.agentPrechecked, false)
})

test('agent config retry requires the saved route snapshot and re-tests after consuming a token', async () => {
  const routeBlock = slice('function tunnelRouteSnapshot()', '\nasync function checkTunnelServerKey()')
  const retryBlock = slice('async function retryAgentConfig()', '\nasync function keepTunnelOnly()')
  const ctx = {
    tunnelSubmitting: { value: false },
    pendingAgentConfig: {
      value: {
        tunnelId: 7,
        name: 'orders',
        resourceId: '',
        snapshot: { targetHost: 'a.internal', targetPort: 3306, jumperIds: [1] },
      },
    },
    editingTunnelId: { value: 7 },
    tunnelForm: {
      name: 'orders', provider: 'ssh', mode: 'local',
      remoteHost: 'b.internal', remotePort: 3306, jumperIds: [1],
      agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', username: 'reader', password: 'pw', policyId: 'sql-ro' },
    },
    tunnels: { value: [{ id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] }] },
    normalizeJumperIdList,
    validateAgentForm: (form, opts) => validateAgentForm(form, opts),
    t,
    agentSaveError: { value: '' },
    runAgentConfigStage: async () => { throw new Error('must not run') },
  }
  const retryAgentConfig = runInNewContext(`${routeBlock}\n${retryBlock}; retryAgentConfig`, ctx)
  await retryAgentConfig()
  assert.match(ctx.agentSaveError.value, /agentRetryContextChanged/)
  assert.equal(ctx.tunnelSubmitting.value, false)
})

test('runAgentConfigStage consumes one-shot tokens and retries by verifying the final binding again', async () => {
  const stageBlock = slice('async function runAgentConfigStage(tunnelId,', '\nasync function retryAgentConfig()')
  const saves = []
  const tests = []
  let failSave = true
  const ctx = {
    tunnelFormEpoch: 0,
    agentDraftVersion: 0,
    tunnelForm: {
      name: 'orders', provider: 'ssh', mode: 'local',
      remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1],
      agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', username: 'reader', password: 'pw', policyId: 'sql-ro' },
    },
    tunnels: { value: [{ id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] }] },
    editingTunnelBaseline: { value: { id: 7, name: 'orders', provider: 'ssh', mode: 'local', remoteHost: 'a.internal', remotePort: 3306, jumperIds: [1] } },
    editingAgentBaseline: { value: null },
    agentFormFieldsChanged,
    boundDatabaseResourcesForTunnel,
    gatewayState: { value: { resources: [] } },
    agentSaveError: { value: '' },
    agentTest: { status: 'idle', message: '', token: '', signature: '' },
    agentPrechecked: false,
    pendingAgentConfig: { value: { tunnelId: 7 } },
    configMessage: { value: '' },
    showTunnelModal: { value: true },
    tunnelValidationError: { value: '' },
    normalizeJumperIdList,
    buildAgentResourceInput,
    draftSignature,
    t,
    async TestGatewayConnectionDraft(input) {
      tests.push(input)
      return { verificationToken: 'fresh-token' }
    },
    gatewayResources: {
      async saveResource(input) {
        saves.push(input)
        if (failSave) {
          failSave = false
          throw new Error('CONNECTION_FAILED')
        }
        return { resources: [{ id: 'res-7', tunnelId: 7, type: 'mysql', targetMode: '' }] }
      },
      rowErrors: { value: {} },
      async setResourceEnabled() {
        return true
      },
    },
    async loadStateFromBackend() {},
    async gatewayResourcesRefresh() {},
    clearTunnelSensitiveDrafts() { ctx.sensitiveCleared = (ctx.sensitiveCleared || 0) + 1 },
    formatAgentError: (message) => message,
  }
  // Point the stage's refresh call at the mock above.
  ctx.gatewayResources.refresh = async () => {}
  const runAgentConfigStage = runInNewContext(`${slice('function tunnelRouteSnapshot()', '\nasync function checkTunnelServerKey()')}\n${stageBlock}; runAgentConfigStage`, ctx)

  const bound = buildAgentResourceInput(ctx.tunnelForm, 7, { tunnels: ctx.tunnels.value, resources: [] })
  ctx.agentTest.token = 'old-token'
  ctx.agentTest.signature = draftSignature(bound)
  const first = await runAgentConfigStage(7)
  assert.equal(first, false)
  assert.equal(saves.length, 1)
  assert.equal(saves[0].verificationToken, 'old-token')
  assert.equal(tests.length, 0)
  assert.equal(ctx.agentTest.token, '')
  assert.equal(ctx.agentTest.signature, '')
  assert.equal(ctx.agentPrechecked, true)
  assert.match(ctx.agentSaveError.value, /CONNECTION_FAILED/)
  assert.equal(ctx.pendingAgentConfig.value.tunnelId, 7)
  assert.deepEqual(JSON.parse(JSON.stringify(ctx.pendingAgentConfig.value.snapshot)), {
    targetHost: 'a.internal', targetPort: 3306, jumperIds: [1],
  })

  // Retry: the old token is never resent; a fresh draft test is performed.
  const second = await runAgentConfigStage(7)
  assert.equal(second, true)
  assert.equal(saves.length, 2)
  assert.equal(saves[1].verificationToken, 'fresh-token')
  assert.equal(tests.length, 1)
  assert.equal(tests[0].verificationToken, '')
  assert.equal(ctx.agentTest.token, '')
  assert.equal(ctx.agentPrechecked, false)
  assert.equal(ctx.pendingAgentConfig.value, null)
  assert.equal(ctx.showTunnelModal.value, false)
  assert.equal(ctx.sensitiveCleared, 1)
  assert.match(ctx.agentTest.message, /agentAllowedSaved/)
})

test('credential identities depend on the target and account, independent of the display name', () => {
  const form = {
    name: 'orders', remoteHost: 'a.internal', remotePort: 3306,
    agent: { ...defaultAgentForm(), enabled: true, type: 'mysql', username: 'reader' },
  }
  const db = databaseCredentialContext(form, [1])
  assert.equal(databaseCredentialContext({ ...form, name: 'renamed' }, [1]), db)
  assert.notEqual(databaseCredentialContext({ ...form, remoteHost: 'b.internal' }, [1]), db)
  assert.notEqual(databaseCredentialContext({ ...form, agent: { ...form.agent, username: 'writer' } }, [1]), db)
  assert.notEqual(databaseCredentialContext(form, [2]), db)
  const server = { ...defaultServerForm(), authType: 'ssh_key', keyPath: '/tmp/fake' }
  assert.notEqual(serverCredentialContext({ ...server, authType: 'ssh_agent' }, [1]), serverCredentialContext(server, [1]))
})

test('App exposes credential, server mode and gateway refresh wiring', () => {
  assert.match(source, /if \(editingTunnelId\.value\) \{\s*\/\/ Server mode only exists for newly created connections/)
  assert.match(source, /tunnelValidationError\.value = t\('app\.modals\.tunnel\.serverModeCreateOnly'\)/)
  assert.match(source, /const tunnelRouteLocked = computed\(\(\) => !!pendingAgentConfig\.value\)/)
  assert.match(source, /if \(tunnelSubmitting\.value\) return\s*if \(tunnelTest\.status === 'testing' \|\| agentTest\?\.status === 'testing'\) return/)
  assert.match(source, /if \(epoch !== tunnelFormEpoch \|\| version !== agentDraftVersion\) return/)
  assert.match(source, /syncGatewayRouteSnapshot\(\)/)
  assert.match(source, /void gatewayResources\.refresh\(\)/)
  assert.match(source, /const tunnelRouteLocked = computed/)
})
