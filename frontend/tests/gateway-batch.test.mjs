import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import { createServer as createHttpServer } from 'node:http'
import { createSSRApp } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { createI18n } from 'vue-i18n'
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
} from '../src/utils/gateway-batch.js'

const root = fileURLToPath(new URL('..', import.meta.url))
const zh = JSON.parse(readFileSync(new URL('../src/locales/zh-CN.json', import.meta.url), 'utf8'))
const t = (key) => key.split('.').reduce((cur, part) => cur?.[part], zh) ?? key
const translator = (key) => key
const opts = { t: translator, nameLimit: 20, nameUnits: (text) => String(text || '').length }

const jumpers = [
  { id: 1, name: 'jumper-a', syncId: 'sync-a', host: '10.0.0.1', port: 22, user: 'ops' },
  { id: 2, name: 'jumper-b', syncId: 'sync-b', host: '10.0.0.2', port: 22, user: 'ops' },
  { id: 3, name: 'jumper-c', host: '10.0.0.3', port: 22, user: 'ops' },
]

const policies = [
  { id: 'ssh-ro', name: 'SSH 只读', type: 'ssh', mode: 'readonly' },
  { id: 'sql-ro', name: 'SQL 只读', type: 'sql', mode: 'readonly' },
]

const tunnels = [
  { id: 1, name: 'orders-db', provider: 'ssh', mode: 'local', jumperIds: [1, 2], localHost: '127.0.0.1', localPort: 13306, remoteHost: 'db.example', remotePort: 3306, status: 'stopped' },
  { id: 2, name: 'analytics-pg', provider: 'ssh', mode: 'local', jumperIds: [1], localHost: '127.0.0.1', localPort: 15432, remoteHost: 'pg.example', remotePort: 5432, status: 'stopped' },
  { id: 3, name: 'cache-redis', provider: 'ssh', mode: 'local', jumperIds: [3], localHost: '127.0.0.1', localPort: 16379, remoteHost: 'redis.example', remotePort: 6379, status: 'stopped' },
  { id: 4, name: 'remote-forward', provider: 'ssh', mode: 'remote', jumperIds: [1, 2], localHost: '127.0.0.1', localPort: 18080, remoteHost: 'web.example', remotePort: 8080, status: 'stopped' },
  { id: 5, name: 'cf-tunnel', provider: 'cloudflare', mode: 'auto', jumperIds: [], localHost: '127.0.0.1', localPort: 13000, remoteHost: '', remotePort: 0, status: 'stopped' },
]

const resources = [
  { id: 'r1', name: 'orders-reader', type: 'mysql', targetMode: '', tunnelId: 1, jumperIds: [1, 2], policyId: 'sql-ro', username: 'reader', enabled: true, verified: true },
  { id: 'r2', name: 'orders-writer', type: 'mysql', targetMode: '', tunnelId: 1, jumperIds: [1, 2], policyId: 'sql-ro', username: 'writer', enabled: false, verified: true },
  { id: 'r3', name: 'pg-reader', type: 'postgres', targetMode: '', tunnelId: 2, jumperIds: [1], policyId: 'sql-ro', username: 'reader', enabled: true, verified: true },
]

function localRow(overrides = {}, agentOverrides = {}) {
  const row = defaultBatchLocalRow('row-1')
  Object.assign(row, {
    name: 'batch-orders',
    localHost: '127.0.0.1',
    localPort: 23306,
    remoteHost: 'db.internal',
    remotePort: 3306,
    ...overrides,
  })
  row.agent = {
    ...row.agent,
    enabled: true,
    username: 'reader',
    password: 'secret',
    policyId: 'sql-ro',
    type: 'mysql',
    ...agentOverrides,
  }
  return row
}

function serverRow(overrides = {}, serverOverrides = {}) {
  const row = defaultBatchServerRow('row-s', 'ssh-ro')
  Object.assign(row, { name: 'ops-server', ...overrides })
  row.server = {
    ...row.server,
    jumperId: 1,
    targetHost: '10.0.0.9',
    targetPort: 22,
    username: 'root',
    keyPath: '/home/ops/.ssh/id_ed25519',
    policyId: 'ssh-ro',
    ...serverOverrides,
  }
  return row
}

test('batch row defaults and chain helpers enforce single-hop server rules', () => {
  const local = defaultBatchLocalRow('a')
  assert.equal(local.kind, 'local')
  assert.equal(local.agent.enabled, true)
  assert.equal(local.localHost, '127.0.0.1')
  assert.equal(local.tunnelSavedId, 0)
  const server = defaultBatchServerRow('b', 'ssh-ro')
  assert.equal(server.kind, 'server')
  assert.equal(server.server.targetMode, 'fixed')
  assert.equal(server.server.policyId, 'ssh-ro')

  assert.equal(batchChainLabel([1, 2], jumpers), 'jumper-a → jumper-b')
  assert.equal(batchChainLabel([1, 9], jumpers), 'jumper-a → #9')

  const singleLocal = [local]
  const multiLocal = [local, { ...local, key: 'c' }]
  assert.equal(batchCanAddHop(singleLocal, 2), true)
  assert.equal(batchCanAddHop(singleLocal, 0), false)
  assert.equal(batchCanAddServer([1], singleLocal), true)
  assert.equal(batchCanAddServer([1, 2], multiLocal), false)

  const withServer = [local, server]
  assert.equal(batchHasServerRow(withServer), true)
  assert.equal(batchCanAddHop(withServer, 2), false)
  assert.equal(batchCanAddServer([1], withServer), true)

  const locked = [{ ...local, tunnelSavedId: 12 }]
  assert.equal(batchChainLocked(locked), true)
  assert.equal(batchCanAddHop(locked, 2), false)
  assert.equal(batchCanAddServer([1], locked), false)
  assert.equal(batchCanAddServer([1], [{ ...server, savedId: 'saved' }]), false)
})

test('batch local validation checks names, ports, chain and agent fields', () => {
  const row = localRow()
  const ctx = { chain: [1], jumpers, tunnels, resources, rows: [row], ...opts }
  assert.equal(validateBatchLocalRow(row, ctx), '')

  const named = { ...row, key: 'row-2', name: 'batch-orders' }
  assert.equal(validateBatchLocalRow({ ...row, name: 'orders-db' }, { ...ctx, tunnels }), 'app.batchAdd.duplicateTunnelName')
  assert.equal(
    validateBatchLocalRow({ ...row, name: '' }, { ...ctx, rows: [row, named] }),
    'app.modals.tunnel.testRequiredFields',
  )
  assert.equal(
    validateBatchLocalRow(named, { ...ctx, rows: [row, named] }),
    'app.batchAdd.duplicateName',
  )

  const batchPeer = localRow({ key: 'row-peer', name: 'peer', localPort: 23306 })
  assert.equal(
    validateBatchLocalRow(row, { ...ctx, rows: [row, batchPeer] }),
    'app.batchAdd.portConflictBatch',
  )
  const tunnelConflict = { ...row, localPort: 13306 }
  assert.equal(
    validateBatchLocalRow(tunnelConflict, { ...ctx, rows: [row] }),
    'app.batchAdd.portConflict',
  )
  // A different loopback address on the same port does not conflict.
  assert.equal(validateBatchLocalRow({ ...row, localHost: '127.0.0.2', localPort: 13306 }, { ...ctx, rows: [row] }), '')

  assert.equal(validateBatchLocalRow({ ...row, localPort: 0 }, { ...ctx, rows: [row] }), 'app.modals.tunnel.serverPortInvalid')
  assert.equal(validateBatchLocalRow({ ...row, remoteHost: '' }, { ...ctx, rows: [row] }), 'app.modals.tunnel.testRequiredRemote')
  assert.equal(validateBatchLocalRow({ ...row, remoteHost: 'bad host' }, { ...ctx, rows: [row] }), 'app.modals.tunnel.invalidTargetHost')
  assert.equal(validateBatchLocalRow({ ...row, localHost: 'bad host' }, { ...ctx, rows: [row] }), 'app.modals.tunnel.invalidTargetHost')

  assert.equal(validateBatchLocalRow(row, { ...ctx, chain: [], rows: [row] }), 'app.modals.tunnel.testSelectJumper')
  assert.equal(validateBatchLocalRow(row, { ...ctx, chain: [99], rows: [row] }), 'app.batchAdd.jumperUnavailable')

  const noUser = localRow({}, { username: '' })
  assert.equal(validateBatchLocalRow(noUser, { ...ctx, rows: [noUser] }), 'app.modals.tunnel.agentUsernameRequired')
  const noPassword = localRow({}, { password: '' })
  assert.equal(validateBatchLocalRow(noPassword, { ...ctx, rows: [noPassword] }), '')
  const redisNoUser = localRow({}, { type: 'redis', username: '' })
  assert.equal(validateBatchLocalRow(redisNoUser, { ...ctx, rows: [redisNoUser] }), '')
  const noPolicy = localRow({}, { policyId: '' })
  assert.equal(validateBatchLocalRow(noPolicy, { ...ctx, rows: [noPolicy] }), 'app.modals.tunnel.agentPolicyRequired')
  const agentOff = localRow({}, { enabled: false, username: '', password: '', policyId: '' })
  assert.equal(validateBatchLocalRow(agentOff, { ...ctx, rows: [agentOff] }), '')

  // Retrying only the Agent stage must not collide with the tunnel this row
  // already created (same name and listening port).
  const ownTunnel = { ...tunnels[0], id: 20, name: 'batch-orders', localPort: 23306, localHost: '127.0.0.1' }
  const retryRow = { ...row, tunnelSavedId: 20 }
  assert.equal(
    validateBatchLocalRow(retryRow, { ...ctx, tunnels: [...tunnels, ownTunnel], rows: [retryRow] }),
    'app.batchAdd.duplicateTunnelName',
  )
  assert.equal(
    validateBatchLocalRow(retryRow, { ...ctx, tunnels: [...tunnels, ownTunnel], rows: [retryRow], ignoreTunnelId: 20 }),
    '',
  )
})

test('batch server validation enforces single jumper, policy and dynamic scope', () => {
  const row = serverRow()
  const ctx = { chain: [1], jumpers, tunnels, resources, rows: [row], ...opts }
  assert.equal(validateBatchServerRow(row, ctx), '')

  assert.equal(
    validateBatchServerRow(row, { ...ctx, chain: [1, 2], rows: [row] }),
    'app.modals.tunnel.serverJumperRequired',
  )
  assert.equal(
    validateBatchServerRow(row, { ...ctx, chain: [], rows: [row] }),
    'app.modals.tunnel.serverJumperRequired',
  )
  assert.equal(
    validateBatchServerRow({ ...row, name: 'orders-reader' }, { ...ctx, rows: [row] }),
    'app.batchAdd.duplicateName',
  )

  const dynamic = serverRow({}, { targetMode: 'dynamic', targetHost: '', targetPort: 2222, authType: 'ssh_agent' })
  const dynamicCtx = { ...ctx, rows: [dynamic] }
  assert.equal(
    validateBatchServerRow(dynamic, dynamicCtx),
    'app.modals.tunnel.serverWhitelistRequired',
  )
  assert.equal(
    validateBatchServerRow({ ...dynamic, server: { ...dynamic.server, targetCidrsText: '10.0.0.0/8\n192.168.0.0/16' } }, dynamicCtx),
    '',
  )
  assert.equal(
    validateBatchServerRow({ ...dynamic, server: { ...dynamic.server, targetScope: 'any', anyTargetConfirmed: false } }, dynamicCtx),
    'app.modals.tunnel.serverAnyConfirmRequired',
  )
  assert.equal(
    validateBatchServerRow({ ...dynamic, server: { ...dynamic.server, targetScope: 'any', anyTargetConfirmed: true } }, dynamicCtx),
    '',
  )
  assert.equal(
    validateBatchServerRow({ ...dynamic, server: { ...dynamic.server, authType: 'password', password: 'x' } }, dynamicCtx),
    'gateway.errDynamicPasswordUnsupported',
  )

  const input = batchServerInput(row, [1], jumpers)
  assert.equal(input.type, 'ssh')
  assert.equal(input.targetMode, 'direct')
  assert.equal(input.tunnelId, 0)
  assert.deepEqual(input.jumperIds, [1])
  assert.deepEqual(input.jumperRefs, ['sync-a'])
  assert.equal(input.enabled, false)
  assert.equal(input.verificationToken, '')
})

test('batch local payloads reuse single-creation builders without leaking agent fields', () => {
  const row = localRow()
  const payload = buildBatchLocalTunnelPayload(row, [1, 2])
  assert.equal(payload.provider, 'ssh')
  assert.equal(payload.mode, 'local')
  assert.equal(payload.groupId, 0)
  assert.equal(payload.autoStart, false)
  assert.equal(payload.status, 'stopped')
  assert.deepEqual(payload.jumperIds, [1, 2])
  assert.equal(payload.localPort, 23306)
  const payloadBody = JSON.stringify(payload)
  assert.ok(!/\bagent\b/.test(payloadBody))
  assert.ok(!/\bserver\b/.test(payloadBody))

  const bound = batchLocalAgentInput(row, 9, [1, 2], {
    tunnels: [{ id: 9, name: 'batch-orders', remotePort: 3306 }],
    resources: [{ id: 'r1', name: 'batch-orders' }],
  })
  assert.equal(bound.targetMode, '')
  assert.equal(bound.tunnelId, 9)
  assert.equal(bound.targetHost, '')
  assert.equal(bound.targetPort, 0)
  assert.deepEqual(bound.jumperIds, [])
  assert.equal(bound.type, 'mysql')
  assert.equal(bound.name, 'batch-orders-2')
  assert.equal(bound.username, 'reader')
  assert.equal(bound.password, 'secret')
  assert.equal(bound.policyId, 'sql-ro')

  const precheck = batchLocalPrecheckInput(row, [1, 2], { resources: [], jumpers })
  assert.equal(precheck.targetMode, 'direct')
  assert.equal(precheck.tunnelId, 0)
  assert.equal(precheck.targetHost, 'db.internal')
  assert.equal(precheck.targetPort, 3306)
  assert.deepEqual(precheck.jumperIds, [1, 2])
  assert.deepEqual(precheck.jumperRefs, ['sync-a', 'sync-b'])

  const sig1 = batchRowSignature(row, [1], jumpers)
  const sig2 = batchRowSignature({ ...row, agent: { ...row.agent, password: 'other' } }, [1], jumpers)
  const sig3 = batchRowSignature(row, [1, 2], jumpers)
  assert.notEqual(sig1, sig2)
  assert.notEqual(sig1, sig3)
  const server = serverRow()
  assert.notEqual(
    batchRowSignature(server, [1], jumpers),
    batchRowSignature({ ...server, server: { ...server.server, targetHost: '10.0.0.10' } }, [1], jumpers),
  )
})

test('batch agent candidates use the complete chain and prefer unconfigured tunnels', () => {
  const forB = batchAgentCandidates(tunnels, resources, 2)
  assert.equal(forB.length, 1)
  assert.equal(forB[0].id, 1)
  assert.deepEqual(forB[0].chain, [1, 2])
  assert.equal(forB[0].chainKey, '1>2')
  assert.equal(forB[0].linkedCount, 2)
  assert.equal(forB[0].configured, true)
  assert.equal(forB[0].inferredEngine, 'mysql')
  // A -> B must never be truncated to A.
  assert.equal(forB[0].chain.includes(2), true)

  const forA = batchAgentCandidates(tunnels, resources, 1)
  assert.deepEqual(forA.map((item) => item.id), [1, 2])
  assert.equal(forA[0].configured, true)

  const unconfiguredTunnel = {
    id: 6, name: 'reporting-db', provider: 'ssh', mode: 'local', jumperIds: [1],
    localHost: '127.0.0.1', localPort: 13307, remoteHost: 'report.example', remotePort: 3306, status: 'stopped',
  }
  const withUnconfigured = batchAgentCandidates([...tunnels, unconfiguredTunnel], resources, 1)
  assert.equal(withUnconfigured[0].id, 6)
  assert.equal(withUnconfigured[0].configured, false)
  assert.equal(withUnconfigured[0].linkedCount, 0)

  // Only SSH Local tunnels qualify; Remote mode, other providers and other chains are excluded.
  assert.deepEqual(batchAgentCandidates(tunnels, resources, 3).map((item) => item.id), [3])
  assert.equal(batchAgentCandidates(tunnels, resources, 99).length, 0)
  assert.equal(batchAgentCandidates(tunnels, resources, 0).length, 0)
})

test('agent editor forms preserve resource identity when editing and suggest names for new accounts', () => {
  const existing = agentFormFromResource(resources[0])
  assert.equal(existing.id, 'r1')
  assert.equal(existing.name, 'orders-reader')
  assert.equal(existing.type, 'mysql')
  assert.equal(existing.username, 'reader')
  assert.equal(existing.policyId, 'sql-ro')
  assert.equal(existing.password, '')
  assert.equal(existing.enabled, true)

  const created = newAgentFormForTunnel(tunnels[1], policies, resources)
  assert.equal(created.id, '')
  assert.equal(created.type, 'postgres')
  assert.equal(created.policyId, 'sql-ro')
  assert.equal(created.name, 'analytics-pg')
  assert.equal(created.enabled, true)

  const edited = buildBatchAgentInput(existing, {
    id: 1, name: 'orders-db', remoteHost: 'db.example', remotePort: 3306, jumperIds: [1, 2],
  }, { tunnels, resources })
  assert.equal(edited.id, 'r1')
  assert.equal(edited.name, 'orders-reader')
  assert.equal(edited.tunnelId, 1)
  assert.equal(edited.targetMode, '')
  assert.equal(edited.type, 'mysql')

  const added = buildBatchAgentInput(created, {
    id: 2, name: 'analytics-pg', remoteHost: 'pg.example', remotePort: 5432, jumperIds: [1],
  }, { tunnels, resources })
  assert.equal(added.id, '')
  assert.equal(added.name, 'analytics-pg')
  assert.equal(added.tunnelId, 2)
  assert.equal(added.username, '')
  assert.equal(added.password, '')
})

function appFor(component, props) {
  const app = createSSRApp(component, props)
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } }))
  return app
}

async function withServer(fn) {
  const server = await createServer({
    root,
    server: { middlewareMode: true, hmr: { server: createHttpServer() } },
    appType: 'custom',
    ssr: { noExternal: ['bootstrap'] },
    plugins: [{
      name: 'stub-bootstrap',
      enforce: 'pre',
      resolveId(id) { if (id === 'bootstrap') return '\0stub-bootstrap' },
      load(id) { if (id === '\0stub-bootstrap') return 'export class Tooltip {} export class Dropdown {}' },
    }],
  })
  try {
    await fn(server)
  } finally {
    await server.close()
  }
}

test('SSHBatchModal renders shared chain, row list and agent candidate chains', async () => {
  await withServer(async (server) => {
    const { default: SSHBatchModal } = await server.ssrLoadModule('/src/components/modals/SSHBatchModal.vue')

    const addApp = appFor(SSHBatchModal, {
      show: true,
      mode: 'add',
      jumperId: 1,
      jumpers,
      tunnels,
      gatewayState: { policies, resources, tunnels: [] },
    })
    const addHtml = await renderToString(addApp)
    assert.ok(addHtml.includes('批量添加资源'))
    assert.ok(addHtml.includes('共享链路'))
    assert.ok(addHtml.includes('jumper-a'))
    assert.ok(addHtml.includes('新增本地转发'))
    assert.ok(addHtml.includes('新增远程服务器'))
    assert.ok(addHtml.includes('允许 Agent 访问数据库'))
    assert.ok(addHtml.includes('本地主机'))
    assert.ok(addHtml.includes('远程主机'))
    assert.ok(addHtml.includes('数据库类型'))
    assert.ok(addHtml.includes('全部测试'))
    assert.ok(addHtml.includes('保存可用项'))

    const agentApp = appFor(SSHBatchModal, {
      show: true,
      mode: 'agent',
      jumperId: 2,
      jumpers,
      tunnels,
      gatewayState: { policies, resources, tunnels: [] },
    })
    const agentHtml = await renderToString(agentApp)
    assert.ok(agentHtml.includes('批量配置 Agent'))
    assert.ok(agentHtml.includes('orders-db'))
    assert.ok(agentHtml.includes('jumper-a → jumper-b'))
    assert.ok(agentHtml.includes('已关联 2'))
    assert.ok(agentHtml.includes('orders-reader'))
    assert.ok(agentHtml.includes('orders-writer'))
    assert.ok(agentHtml.includes('新增账号'))
  })
})

test('RebindResourceModal shows legacy identity, policy and requires a passed test', async () => {
  await withServer(async (server) => {
    const { default: RebindResourceModal } = await server.ssrLoadModule('/src/components/modals/RebindResourceModal.vue')
    const legacy = {
      id: 'legacy-db', name: 'legacy-db', type: 'mysql', targetMode: 'direct',
      targetHost: 'db.example', targetPort: 3306, resolvedHost: 'db.example', resolvedPort: 3306,
      policyId: 'sql-ro', username: 'default', enabled: false, verified: false, jumperIds: [1],
    }
    const app = appFor(RebindResourceModal, {
      show: true,
      resource: legacy,
      tunnels,
      resources: [...resources, legacy],
      policies,
      jumpers,
    })
    const html = await renderToString(app)
    assert.ok(html.includes('关联已有本地转发'))
    assert.ok(html.includes('legacy-db'))
    assert.ok(html.includes('db.example:3306'))
    assert.ok(html.includes('SQL 只读'))
    assert.ok(html.includes('SSH 本地转发'))
    assert.ok(html.includes('保存关联'))
    // Confirm stays disabled until the draft test returns a matching token.
    const confirm = html.slice(html.indexOf('保存关联') - 200, html.indexOf('保存关联'))
    assert.ok(/disabled/.test(confirm))
  })
})

test('TunnelDeleteDialog lists all associations and confirms removal wording', async () => {
  await withServer(async (server) => {
    const { default: TunnelDeleteDialog } = await server.ssrLoadModule('/src/components/modals/TunnelDeleteDialog.vue')
    const app = appFor(TunnelDeleteDialog, {
      show: true,
      tunnel: { id: 1, name: 'orders-db' },
      resources: resources.slice(0, 2),
      busy: false,
      results: [],
      error: '',
    })
    const html = await renderToString(app)
    assert.ok(html.includes('删除隧道「orders-db」'))
    assert.ok(html.includes('该隧道有 2 条关联的 Agent 连接'))
    assert.ok(html.includes('orders-reader'))
    assert.ok(html.includes('orders-writer'))
    assert.ok(html.includes('移除关联并删除隧道'))
    assert.ok(html.includes('移除关联会同时撤销 Agent 访问并清理凭据'))
  })
})

test('batch, rebind and delete flows are wired to shared snapshot and backend APIs', () => {
  const appSource = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
  const tunnelsSource = readFileSync(new URL('../src/components/pages/TunnelsPage.vue', import.meta.url), 'utf8')
  const batchSource = readFileSync(new URL('../src/components/modals/SSHBatchModal.vue', import.meta.url), 'utf8')
  const rebindSource = readFileSync(new URL('../src/components/modals/RebindResourceModal.vue', import.meta.url), 'utf8')

  for (const marker of [
    '@batch-add-for-jumper="openBatchAddForJumper"',
    '@batch-agent-for-jumper="openBatchAgentForJumper"',
    ':agent-candidate-counts="batchAgentCandidateCounts"',
    '@rebind-resource="openRebindResource"',
    '<SSHBatchModal',
    '<RebindResourceModal',
    '<TunnelDeleteDialog',
    'batchAgentCandidates(tunnels.value',
    'resourcesForTunnel(resourcesByTunnelId.value, tunnel.id)',
    'gatewayResources.removeResource(resource.id)',
    'await DeleteTunnel(tunnel.id)',
    'tunnelDeleteDialog.visible = true',
    'syncTunnelDeleteResources()',
    'app.batchAdd.deleteCleanupFailed',
    'app.batchAdd.deleteBlocked',
  ]) {
    assert.ok(appSource.includes(marker), `App.vue missing ${marker}`)
  }
  // Deleting an SSH tunnel never bypasses association listing.
  const deleteFn = appSource.slice(appSource.indexOf('function deleteTunnel(tunnel)'), appSource.indexOf('function deletionText('))
  assert.ok(deleteFn.includes('tunnelDeleteDialog.resources = [...associated]'))
  assert.ok(!deleteFn.includes('DeleteTunnel(tunnel.id)'))

  assert.ok(tunnelsSource.includes("'rebind-resource'"))
  assert.ok(tunnelsSource.includes("onResourceActionSelect($event, 'rebind', entry.resource)"))
  assert.ok(tunnelsSource.includes("entry.kind === 'legacy'"))

  assert.ok(batchSource.includes('TestTunnelConnection(payload, null)'))
  assert.ok(batchSource.includes('TestGatewayConnectionDraft(precheck)'))
  assert.ok(batchSource.includes('CreateTunnel(payload)'))
  assert.ok(batchSource.includes('SaveGatewayResource({ ...input, verificationToken })'))
  assert.ok(batchSource.includes('if (!row.tunnelSavedId)'))
  assert.ok(batchSource.includes('row.tunnelSavedId = tunnelId'))
  assert.ok(batchSource.includes('row.resourceSaved = true'))
  assert.ok(batchSource.includes('batchLocalPrecheckInput'))
  assert.ok(batchSource.includes('hide-test'))
  assert.ok(batchSource.includes('row.test === operation'))
  assert.ok(batchSource.includes('draft.signature === old.signature && draft.credential === old.credential'))

  assert.ok(rebindSource.includes('TestGatewayConnectionDraft(input)'))
  assert.ok(rebindSource.includes('RebindGatewayResource({'))
  assert.ok(rebindSource.includes('expectedTargetHost: targetHost.value'))
  assert.ok(rebindSource.includes('expectedTargetPort: targetPort.value'))
  assert.ok(rebindSource.includes('const verificationToken = token.value'))
  assert.ok(rebindSource.includes('verificationToken,'))

  for (const source of [batchSource, rebindSource, tunnelsSource, appSource]) {
    assert.ok(!/gradient\(|linearGradient|radialGradient/.test(source))
  }
})
