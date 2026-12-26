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
  buildAgentPrecheckInput,
  buildAgentResourceInput,
  buildServerResourceInput,
  defaultAgentForm,
  defaultServerForm,
  draftSignature,
  serverJumperRefs,
  validateAgentForm,
  validateServerInput,
} from '../src/utils/gateway-agent-draft.js'

const root = fileURLToPath(new URL('..', import.meta.url))
const zh = JSON.parse(readFileSync(new URL('../src/locales/zh-CN.json', import.meta.url), 'utf8'))
const appSource = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
const modalSource = readFileSync(new URL('../src/components/modals/TunnelModal.vue', import.meta.url), 'utf8')
const t = (key) => key.split('.').reduce((cur, part) => cur?.[part], zh) ?? key
const translator = (key) => key

const jumpers = [
  { id: 1, name: 'jumper-a', syncId: 'sync-a', host: '10.0.0.1', port: 22, user: 'ops' },
  { id: 2, name: 'jumper-b', syncId: 'sync-b', host: '10.0.0.2', port: 22, user: 'ops' },
  { id: 3, name: 'jumper-c', host: '10.0.0.3', port: 22, user: 'ops' },
]

const policies = [
  { id: 'ssh-ro', name: 'SSH 只读', type: 'ssh', mode: 'readonly' },
  { id: 'sql-ro', name: 'SQL 只读', type: 'sql', mode: 'readonly' },
]

function localForm(overrides = {}) {
  return {
    name: 'orders-db',
    provider: 'ssh',
    mode: 'local',
    groupId: 0,
    jumperIds: [1],
    nextJumperId: 2,
    appendNewJumper: false,
    localHost: '127.0.0.1',
    localPort: 13306,
    remoteHost: 'db.internal',
    remotePort: 3306,
    description: '',
    autoStart: false,
    agent: defaultAgentForm(),
    server: defaultServerForm(),
    ...overrides,
  }
}

function serverForm(overrides = {}, serverOverrides = {}) {
  return localForm({
    name: 'ops-server',
    mode: 'server',
    server: {
      ...defaultServerForm(),
      jumperId: 1,
      targetHost: '10.0.0.9',
      targetPort: 22,
      username: 'root',
      keyPath: '/home/ops/.ssh/id_ed25519',
      policyId: 'ssh-ro',
      ...serverOverrides,
    },
    ...overrides,
  })
}

test('agent and server payload builders keep bound and direct shapes separate', () => {
  const form = localForm({
    agent: {
      ...defaultAgentForm(),
      enabled: true,
      username: 'reader',
      password: 'secret',
      policyId: 'sql-ro',
      database: 'orders',
      tls: true,
    },
  })
  const bound = buildAgentResourceInput(form, 7, {
    tunnels: [{ id: 7, name: 'orders-db', remotePort: 3306 }],
    resources: [{ id: 'R1', name: 'orders-db' }],
  })
  assert.equal(bound.targetMode, '')
  assert.equal(bound.tunnelId, 7)
  assert.equal(bound.targetHost, '')
  assert.equal(bound.targetPort, 0)
  assert.deepEqual(bound.jumperIds, [])
  assert.deepEqual(bound.jumperRefs, [])
  assert.equal(bound.type, 'mysql')
  assert.equal(bound.name, 'orders-db-2')
  assert.equal(bound.enabled, false)
  assert.equal(bound.username, 'reader')
  assert.equal(bound.database, 'orders')
  assert.equal(bound.tls, true)
  assert.equal(bound.timeoutSeconds, 120)
  assert.equal(bound.maxRows, 1000)
  assert.equal(bound.password, 'secret')

  const tokenized = buildAgentResourceInput(form, 7, {
    tunnels: [{ id: 7, name: 'orders-db', remotePort: 3306 }],
    resources: [{ id: 'R1', name: 'orders-db' }],
    extra: { verificationToken: 'T1' },
  })
  assert.equal(tokenized.verificationToken, 'T1')
  assert.equal(draftSignature(tokenized), draftSignature(bound))
  assert.equal(draftSignature(tokenized), draftSignature({ ...bound, verificationToken: 'other' }))

  const precheck = buildAgentPrecheckInput({ ...form, jumperIds: [1, 2, 1] }, { resources: [], jumpers })
  assert.equal(precheck.targetMode, 'direct')
  assert.equal(precheck.tunnelId, 0)
  assert.equal(precheck.targetHost, 'db.internal')
  assert.equal(precheck.targetPort, 3306)
  assert.deepEqual(precheck.jumperIds, [1, 2])
  assert.deepEqual(precheck.jumperRefs, ['sync-a', 'sync-b'])
  assert.equal(precheck.type, 'mysql')
  // The temporary direct draft is only used for TestGatewayConnectionDraft.
  assert.match(appSource, /TestGatewayConnectionDraft\(buildAgentPrecheckInput\(/)
  assert.doesNotMatch(appSource, /saveResource\(\s*buildAgentPrecheckInput/)
})

test('agent form validation reports each missing field', () => {
  assert.equal(validateAgentForm({ name: 'db', remotePort: 3306, agent: defaultAgentForm() }, { t: translator }), 'app.modals.tunnel.agentUsernameRequired')
  // Databases may use an empty password; the backend still requires a fresh
  // secret when a legacy credential would otherwise be reused.
  assert.equal(
    validateAgentForm({ name: 'db', remotePort: 3306, agent: { ...defaultAgentForm(), username: 'reader' } }, { t: translator }),
    'app.modals.tunnel.agentPolicyRequired',
  )
  assert.equal(
    validateAgentForm({ name: 'db', remotePort: 3306, agent: { ...defaultAgentForm(), username: 'reader', policyId: 'sql-ro' } }, { t: translator }),
    '',
  )
  for (const type of ['redis', 'elasticsearch', 'mongodb']) {
    assert.equal(
      validateAgentForm({ name: 'db', remotePort: 3306, agent: { ...defaultAgentForm(), type, policyId: 'sql-ro' } }, { t: translator }),
      '',
      `${type} should allow an empty username`,
    )
  }
  assert.equal(
    validateAgentForm({ name: 'unknown', remotePort: 22, agent: { ...defaultAgentForm(), username: 'reader', password: 'x', policyId: 'sql-ro' } }, { t: translator }),
    'app.modals.tunnel.agentTypeRequired',
  )
  const existing = validateAgentForm(
    { name: 'db', remotePort: 5432, agent: { ...defaultAgentForm(), id: 'R1', username: 'reader', policyId: 'sql-ro' } },
    { t: translator },
  )
  assert.equal(existing, '')
})

test('server payload is direct SSH with exactly one jumper and never writes a tunnel mode', () => {
  const form = serverForm({ jumperIds: [1, 2] })
  const input = buildServerResourceInput(form, jumpers)
  assert.equal(input.type, 'ssh')
  assert.equal(input.targetMode, 'direct')
  assert.equal(input.tunnelId, 0)
  assert.deepEqual(input.jumperIds, [1])
  assert.deepEqual(input.jumperRefs, ['sync-a'])
  assert.equal(input.targetHost, '10.0.0.9')
  assert.equal(input.targetPort, 22)
  assert.equal(input.sshTargetMode, '')
  assert.equal(input.sshTargetScope, '')
  assert.deepEqual(input.sshTargetCidrs, [])
  assert.equal(input.authType, 'ssh_key')
  assert.equal(input.keySource, 'local')
  assert.equal(input.keyPath, '/home/ops/.ssh/id_ed25519')
  assert.equal(input.password, '')
  assert.equal(input.policyId, 'ssh-ro')
  assert.equal(input.mode, undefined)
  assert.equal(input.localPort, undefined)
  assert.equal(input.autoStart, undefined)
  assert.equal(validateServerInput(input, { jumpers, t: translator, nameLimit: 20 }), '')
})

test('server validation enforces single hop, dynamic scope and authentication rules', () => {
  const opts = { jumpers, t: translator, nameLimit: 20 }
  const fixed = buildServerResourceInput(serverForm(), jumpers)
  assert.equal(validateServerInput({ ...fixed, jumperIds: [] }, opts), 'app.modals.tunnel.serverJumperRequired')
  assert.equal(validateServerInput({ ...fixed, jumperIds: [1, 2] }, opts), 'app.modals.tunnel.serverJumperRequired')
  assert.equal(validateServerInput({ ...fixed, jumperIds: [99] }, opts), 'app.modals.tunnel.serverJumperRequired')
  assert.equal(validateServerInput({ ...fixed, targetHost: '' }, opts), 'app.modals.tunnel.serverHostRequired')
  assert.equal(validateServerInput({ ...fixed, targetHost: 'bad host' }, opts), 'app.modals.tunnel.invalidTargetHost')
  assert.equal(validateServerInput({ ...fixed, targetPort: 70000 }, opts), 'app.modals.tunnel.serverPortInvalid')
  assert.equal(validateServerInput({ ...fixed, username: '' }, opts), 'app.modals.tunnel.serverUserRequired')
  assert.equal(validateServerInput({ ...fixed, keyPath: '' }, opts), 'app.modals.tunnel.serverKeyRequired')
  assert.equal(validateServerInput({ ...fixed, policyId: '' }, opts), 'app.modals.tunnel.serverPolicyRequired')
  assert.equal(
    validateServerInput({ ...fixed, authType: 'password', password: '' }, opts),
    'app.modals.tunnel.serverPasswordRequired',
  )
  assert.equal(validateServerInput({ ...fixed, authType: 'password', password: 'x' }, opts), '')

  const dynamicWhitelist = buildServerResourceInput(
    serverForm({}, {
      targetMode: 'dynamic',
      targetPort: 2222,
      targetScope: 'whitelist',
      targetCidrsText: '10.0.0.0/8, 192.168.1.0/24\n172.16.0.0/12',
      testTargetHost: '10.0.0.5',
      authType: 'ssh_agent',
    }),
    jumpers,
  )
  assert.equal(dynamicWhitelist.targetHost, '')
  assert.equal(dynamicWhitelist.sshTargetMode, 'dynamic')
  assert.equal(dynamicWhitelist.sshTargetScope, 'whitelist')
  assert.deepEqual(dynamicWhitelist.sshTargetCidrs, ['10.0.0.0/8', '192.168.1.0/24', '172.16.0.0/12'])
  assert.equal(dynamicWhitelist.testTargetHost, '10.0.0.5')
  assert.equal(dynamicWhitelist.keyPath, '')
  assert.equal(dynamicWhitelist.keySource, '')
  assert.equal(validateServerInput(dynamicWhitelist, opts), '')
  assert.equal(
    validateServerInput({ ...dynamicWhitelist, sshTargetCidrs: [] }, opts),
    'app.modals.tunnel.serverWhitelistRequired',
  )
  assert.equal(
    validateServerInput({ ...dynamicWhitelist, authType: 'password', password: 'x' }, opts),
    'gateway.errDynamicPasswordUnsupported',
  )

  const dynamicAny = buildServerResourceInput(
    serverForm({}, { targetMode: 'dynamic', targetScope: 'any', anyTargetConfirmed: false }),
    jumpers,
  )
  assert.equal(dynamicAny.sshTargetScope, 'any')
  assert.deepEqual(dynamicAny.sshTargetCidrs, [])
  assert.equal(dynamicAny.anyTargetConfirmed, false)
  assert.equal(validateServerInput(dynamicAny, opts), 'app.modals.tunnel.serverAnyConfirmRequired')
  assert.equal(validateServerInput({ ...dynamicAny, anyTargetConfirmed: true }, opts), '')

  const noSync = buildServerResourceInput(serverForm({}, { jumperId: 3 }), jumpers)
  assert.deepEqual(noSync.jumperIds, [3])
  assert.deepEqual(noSync.jumperRefs, [])
  assert.deepEqual(serverJumperRefs([1, 2], jumpers), ['sync-a', 'sync-b'])
})

function appFor(component, props) {
  const app = createSSRApp(component, props)
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } }))
  return app
}

async function withModal(fn) {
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
    const { default: TunnelModal } = await server.ssrLoadModule('/src/components/modals/TunnelModal.vue')
    await fn(TunnelModal)
  } finally {
    await server.close()
  }
}

function modalProps(form, overrides = {}) {
  return {
    show: true,
    editingTunnelId: null,
    tunnelForm: form,
    tunnels: [],
    groups: [],
    modeOptions: [
      { value: 'local', label: '本地转发' },
      { value: 'remote', label: '远程转发' },
      { value: 'dynamic', label: '动态转发' },
      { value: 'server', label: 'AI远程执行' },
    ],
    jumpers,
    inlineJumperForm: { name: '', host: '', port: 22, user: '', authType: 'ssh_key', keyPath: '', password: '' },
    authOptions: [
      { value: 'password', label: '密码' },
      { value: 'ssh_key', label: 'SSH 密钥' },
      { value: 'ssh_agent', label: 'SSH Agent' },
    ],
    inlineJumperNeedsKeyFile: true,
    inlineJumperNeedsPassword: false,
    inlineJumperShowsPassword: true,
    jumperLimits: { name: 20, user: 50, host: 255, keyPath: 260, password: 128 },
    tunnelTest: { status: 'idle', message: '', debuggable: false },
    tunnelAiDebug: { status: 'idle', error: '', result: null },
    gatewayState: { policies, resources: [], tunnels: [] },
    agentResources: [],
    agentTest: { status: 'idle', message: '' },
    agentCli: { status: 'idle', version: '', message: '' },
    agentSaveError: '',
    ...overrides,
  }
}

test('agent switch and expanded fields sit between quick-create jumper and description', async () => {
  await withModal(async (TunnelModal) => {
    const html = await renderToString(appFor(TunnelModal, modalProps(localForm())))
    const order = [
      '快速创建并追加一个新跳板机',
      '允许 Agent 访问数据库',
      '保存时验证并允许访问。关闭后保留账号配置。',
      '描述',
      '随应用自动启动',
      '测试 SSH 隧道',
    ].map((text) => ({ text, index: html.indexOf(text) }))
    for (const item of order) assert.ok(item.index >= 0, `missing ${item.text}`)
    for (let i = 1; i < order.length; i++) {
      assert.ok(order[i - 1].index < order[i].index, `${order[i - 1].text} should precede ${order[i].text}`)
    }
    // Default off: agent fields are not rendered and do not block the form.
    assert.ok(!html.includes('agent-access-panel'))
    assert.ok(!html.includes('数据库类型'))
    assert.ok(!html.includes('已关联账号'))

    const enabledHtml = await renderToString(appFor(TunnelModal, modalProps(localForm({
      agent: { ...defaultAgentForm(), enabled: true },
    }))))
    const section = enabledHtml.indexOf('允许Agent远程访问')
    const engine = enabledHtml.indexOf('数据库类型')
    const username = enabledHtml.indexOf('用户名')
    const password = enabledHtml.indexOf('密码')
    const policy = enabledHtml.indexOf('安全策略')
    const desc = enabledHtml.indexOf('描述')
    assert.ok(section < engine && engine < username && username < password && password < policy && policy < desc)
    for (const label of ['默认数据库', '检测', '自定义路径', '高级设置', '测试数据库']) {
      assert.ok(enabledHtml.includes(label), `missing ${label}`)
    }
    assert.match(enabledHtml, /<details class="agent-access-advanced"[^>]*>.*客户端|<details class="agent-access-advanced"[^>]*>.*自定义路径/s)
    assert.doesNotMatch(enabledHtml, /<details[^>]*class="agent-access-advanced"[^>]*\bopen/)
    assert.ok(enabledHtml.includes('type="password"'))
    assert.ok(enabledHtml.includes('autocapitalize="none"'))
  })
})

test('editing a local tunnel shows single-account fields when configured and duplicate picker when conflicting', async () => {
  await withModal(async (TunnelModal) => {
    const form = localForm()
    form.agent.id = 'R1'
    form.agent.username = 'reader'
    form.agent.hasSavedPassword = true
    form.agent.enabled = false
    const singleHtml = await renderToString(appFor(TunnelModal, modalProps(form, {
      editingTunnelId: 7,
    })))
    assert.ok(singleHtml.includes('agent-access-panel'))
    assert.ok(singleHtml.includes('reader'))
    assert.ok(singleHtml.includes('已保存密码'))

    const dupHtml = await renderToString(appFor(TunnelModal, modalProps(localForm(), {
      editingTunnelId: 7,
      duplicateAgents: [
        { id: 'R1', name: 'orders-reader', type: 'mysql', username: 'reader', policyId: 'sql-ro', enabled: true, verified: true, problem: '' },
        { id: 'R2', name: 'orders-writer', type: 'mysql', username: 'writer', policyId: 'sql-ro', enabled: false, verified: false, problem: 'connection verification required' },
      ],
    })))
    assert.ok(dupHtml.includes('选择要保留的历史配置'))
    assert.ok(dupHtml.includes('orders-reader'))
    assert.ok(dupHtml.includes('orders-writer'))
  })
})

test('remote server mode hides local listener fields and shows one required jumper picker', async () => {
  await withModal(async (TunnelModal) => {
    const html = await renderToString(appFor(TunnelModal, modalProps(serverForm())))
    assert.ok(html.includes('AI远程执行'))
    assert.ok(html.includes('目标类型'))
    assert.ok(html.includes('固定目标'))
    assert.ok(html.includes('服务器地址'))
    assert.ok(html.includes('SSH 端口'))
    assert.ok(html.includes('服务器用户名'))
    assert.ok(html.includes('认证方式'))
    assert.ok(html.includes('SSH 密钥路径'))
    assert.ok(html.includes('私钥来源'))
    assert.ok(html.includes('安全策略'))
    assert.ok(html.includes('SSH 只读'))
    assert.ok(!html.includes('本地主机'))
    assert.ok(!html.includes('本地端口'))
    assert.ok(!html.includes('快速创建并追加一个新跳板机'))
    assert.ok(!html.includes('addMoreJumpersSwitch'))
    assert.ok(!html.includes('appendNewJumperSwitch'))
    assert.ok(!html.includes('jumper-primary-index'))
    assert.ok(!html.includes('随应用自动启动'))
    assert.ok(!html.includes('允许Agent远程访问'))
    // Only the server block's jumper picker is present.
    assert.equal((html.match(/bootstrap-select-trigger/g) || []).length >= 4, true)
    assert.ok(!html.includes('jumper-chain-editor'))

    const dynamicHtml = await renderToString(appFor(TunnelModal, modalProps(serverForm({}, {
      targetMode: 'dynamic',
      targetPort: 2222,
      targetScope: 'whitelist',
      targetCidrsText: '10.0.0.0/8\n192.168.1.0/24',
      testTargetHost: '10.0.0.5',
      authType: 'ssh_agent',
    }))))
    assert.ok(dynamicHtml.includes('默认端口'))
    assert.ok(dynamicHtml.includes('IP / CIDR 白名单'))
    assert.ok(dynamicHtml.includes('10.0.0.0/8'))
    assert.ok(dynamicHtml.includes('测试 IP'))
    assert.ok(!dynamicHtml.includes('服务器地址'))
    assert.ok(dynamicHtml.includes('SSH Agent'))

    const anyHtml = await renderToString(appFor(TunnelModal, modalProps(serverForm({}, {
      targetMode: 'dynamic',
      targetScope: 'any',
      anyTargetConfirmed: false,
      authType: 'ssh_key',
    }))))
    assert.ok(anyHtml.includes('我已了解风险，允许访问任意目标'))
    assert.ok(!anyHtml.includes('targetWhitelist'))
  })
})

test('SSH mode renders segmented mode bar and keeps group slot stable; non-SSH hides mode bar', async () => {
  await withModal(async (TunnelModal) => {
    const sshLocalHtml = await renderToString(appFor(TunnelModal, modalProps(localForm())))
    assert.ok(sshLocalHtml.includes('tunnel-mode-segmented'))
    assert.ok(sshLocalHtml.includes('所属分组'))
    assert.ok(sshLocalHtml.indexOf('tunnel-jumper-card') < sshLocalHtml.indexOf('tunnel-route-card'))

    const sshServerHtml = await renderToString(appFor(TunnelModal, modalProps(serverForm({ groupId: 2 }), {
      groups: [{ id: 2, name: '公司' }],
    })))
    assert.ok(sshServerHtml.includes('tunnel-mode-segmented'))
    assert.ok(sshServerHtml.includes('所属分组'))
    assert.ok(sshServerHtml.includes('公司'))
    assert.ok(sshServerHtml.indexOf('tunnel-jumper-card') < sshServerHtml.indexOf('tunnel-route-card'))
    assert.equal(buildServerResourceInput(serverForm({ groupId: 2 }), jumpers).groupId, 2)

    for (const provider of ['devtunnel', 'cloudflare', 'frp']) {
      const html = await renderToString(appFor(TunnelModal, modalProps(localForm({ provider }))))
      assert.ok(!html.includes('tunnel-mode-segmented'), `${provider} should hide the SSH mode segmented bar`)
    }

    const editHtml = await renderToString(appFor(TunnelModal, modalProps(localForm(), {
      editingTunnelId: 9,
      modeOptions: [
        { value: 'local', label: '本地转发' },
        { value: 'remote', label: '远程转发' },
        { value: 'dynamic', label: '动态转发' },
      ],
    })))
    assert.match(editHtml, /class="(?:is-locked tunnel-mode-segmented|tunnel-mode-segmented is-locked)"/)
    assert.equal((editHtml.match(/class="[^"]*tunnel-mode-option[^"]*"[^>]*disabled/g) || []).length, 4)
    assert.ok(editHtml.includes('AI远程执行'))
  })
})

test('single-hop rule, mode isolation and staged save are wired in App', () => {
  // Provider preselect sets exactly one jumper and never appends.
  assert.match(appSource, /function openNewTunnelForJumper\(jumperId\)/)
  assert.match(appSource, /tunnelForm\.jumperIds = \[id\]/)
  assert.match(appSource, /tunnelForm\.appendNewJumper = false/)
  assert.match(appSource, /@new-tunnel-for-jumper="openNewTunnelForJumper"/)

  // Multi-hop source is not silently truncated when entering server mode.
  assert.match(appSource, /const single = chain\.length === 1 && !tunnelForm\.appendNewJumper && available\.has\(Number\(chain\[0\]\)\) \? chain\[0\] : ''/)
  assert.match(appSource, /sshModeDrafts\[prevMode\] = captureSSHModeDraft\(prevMode\)/)
  assert.match(appSource, /if \(mode === 'local'\) \{/)
  // Server auth never offers password for dynamic targets.
  assert.match(modalSource, /if \(serverForm\.value\?\.targetMode !== 'dynamic'\)/)
  assert.match(appSource, /if \(tunnelForm\.server\.authType === 'password'\) \{\s*tunnelForm\.server\.authType = 'ssh_key'/)

  // Local agent fields never leak into forwarding payloads.
  const payloadStart = appSource.indexOf('function buildTunnelPayload(')
  const payloadEnd = appSource.indexOf('function buildTunnelPayloadForTest(')
  const payloadBody = appSource.slice(payloadStart, payloadEnd)
  assert.ok(payloadStart > 0 && payloadEnd > payloadStart)
  assert.ok(!/\bagent\b/.test(payloadBody))
  assert.ok(!/\bserver\b/.test(payloadBody))

  // Staged save: jumper is remembered, tunnel id recorded, agent config retried separately.
  assert.match(appSource, /const createdJumper = await CreateJumper\(inlinePayload\)/)
  assert.match(appSource, /tunnelForm\.appendNewJumper = false/)
  assert.match(appSource, /savedTunnel = await CreateTunnel\(payload\)/)
  assert.match(appSource, /const tunnelId = Number\(savedTunnel\?\.id\) \|\| 0/)
  assert.match(appSource, /editingTunnelId\.value = tunnelId/)
  assert.match(appSource, /await runAgentConfigStage\(tunnelId, submission\)/)
  assert.match(appSource, /const draft = await TestGatewayConnectionDraft\(\{ \.\.\.input, verificationToken: '' \}\)/)
  assert.match(appSource, /pendingAgentConfig\.value = \{\s*tunnelId: id,\s*name: form\.name,/)
  assert.match(appSource, /async function retryAgentConfig\(\)/)
  assert.match(appSource, /async function keepTunnelOnly\(\)/)
  assert.match(appSource, /configMessage\.value = agentTest\.message/)
  assert.match(appSource, /@retry-agent-config="retryAgentConfig"/)
  assert.match(appSource, /@keep-tunnel-only="keepTunnelOnly"/)
  assert.match(appSource, /@test-agent="testTunnelAgent"/)
  assert.match(appSource, /@detect-agent-cli="detectTunnelAgentCli"/)
  assert.match(appSource, /:agent-save-error="agentSaveError"/)

  // Ordinary save without the agent switch still closes immediately.
  assert.match(appSource, /if \(withAgent\) \{/)
  assert.match(appSource, /await loadStateFromBackend\(\)\s*showTunnelModal\.value = false/)
  assert.match(appSource, /const withAgent = isSSHLocal && \(agentChanged \|\| \(hasExistingAgent && routeChanged\)\)/)
})
