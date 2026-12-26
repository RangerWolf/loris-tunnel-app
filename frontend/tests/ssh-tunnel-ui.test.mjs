import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'
import { createServer as createHttpServer } from 'node:http'
import { createSSRApp, reactive } from 'vue'
import { renderToString } from 'vue/server-renderer'
import { createI18n } from 'vue-i18n'
import { buildResourcesByTunnelId, splitGatewayResources } from '../src/utils/gateway-resources.js'

const root = fileURLToPath(new URL('..', import.meta.url))
const zh = JSON.parse(readFileSync(new URL('../src/locales/zh-CN.json', import.meta.url), 'utf8'))

function appFor(component, props) {
  const app = createSSRApp(component, props)
  app.use(createI18n({ legacy: false, locale: 'zh-CN', messages: { 'zh-CN': zh } }))
  return app
}

function rowOf(html, name) {
  return html.match(new RegExp(`${name}[\\s\\S]*?</tr>`))?.[0] || ''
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

test('legacy bindings keep one repair entry with reason, view, revoke and remove only', async () => {
  await withServer(async (server) => {
    const { default: TunnelsPage } = await server.ssrLoadModule('/src/components/pages/TunnelsPage.vue')
    const jumpers = [{ id: 1, name: 'jumper-a' }, { id: 2, name: 'jumper-b' }]
    const tunnels = [
      { id: 10, name: 'orders-db', provider: 'ssh', mode: 'local', status: 'stopped', jumperIds: [1], localHost: '127.0.0.1', localPort: 13306, remoteHost: 'db.internal', remotePort: 3306 },
    ]
    const resources = [
      { id: 'R1', name: 'valid-account', type: 'mysql', targetMode: '', tunnelId: 10, jumperIds: [1], enabled: true, verified: true, problem: '', username: 'reader', policyId: 'sql-ro' },
      { id: 'L1', name: 'legacy-direct-db', type: 'mysql', targetMode: 'direct', targetHost: 'old.internal', targetPort: 3306, jumperIds: [1], enabled: true, verified: false, problem: 'connection verification required', username: 'legacy', policyId: 'sql-ro' },
      { id: 'L2', name: 'bound-ssh', type: 'ssh', targetMode: '', tunnelId: 10, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH jumper is missing or requires credentials', username: 'root', policyId: 'ssh-ro' },
      { id: 'L3', name: 'missing-tunnel-db', type: 'mysql', targetMode: '', tunnelId: 99, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid', username: 'reader', policyId: 'sql-ro' },
    ]
    const split = splitGatewayResources(resources, { tunnels, jumpers })
    assert.deepEqual(split.databases.map((r) => r.id), ['R1'])
    assert.deepEqual(split.legacy.map((r) => r.id).sort(), ['L1', 'L2', 'L3'])
    const props = {
      pendingTunnelActions: reactive(new Map()),
      tunnels,
      groups: [],
      modeOptions: [],
      tunnelAiDebugStates: {},
      getTunnelJumperLabel: (tunnel) => tunnel.jumperIds.map((id) => jumpers.find((j) => j.id === id)?.name || id).join(' → '),
      resourcesByTunnelId: buildResourcesByTunnelId(resources, { tunnels, jumpers }),
      sshResources: split.servers,
      legacyResources: split.legacy,
      rowBusyIds: new Set(),
      rowErrors: {},
      jumpers,
      policies: [
        { id: 'sql-ro', name: 'SQL Read-Only' },
        { id: 'ssh-ro', name: 'SSH Read-Only' },
      ],
      gatewayLoadState: 'ready',
    }
    const html = await renderToString(appFor(TunnelsPage, props))

    assert.match(html, /<th class="tunnel-agent-cell">Agent<\/th>/i)

    // The bound account is managed only through its tunnel row (status only, no username hover tooltip).
    assert.match(rowOf(html, 'orders-db'), /已允许/)
    assert.doesNotMatch(rowOf(html, 'orders-db'), /valid-account/)

    const direct = rowOf(html, 'legacy-direct-db')
    assert.match(direct, /历史连接 · 待修复/)
    assert.match(direct, /connection verification required/)
    assert.match(direct, /查看/)
    assert.match(direct, /编辑/)
    assert.match(direct, /关联已有本地转发/)
    assert.match(direct, /撤销访问/)
    assert.match(direct, /删除/)

    const boundSsh = rowOf(html, 'bound-ssh')
    assert.match(boundSsh, /历史连接 · 待修复/)
    assert.match(boundSsh, /associated SSH jumper is missing or requires credentials/)
    assert.match(boundSsh, /查看/)
    assert.doesNotMatch(boundSsh, /关联已有本地转发/)
    assert.doesNotMatch(boundSsh, />编辑</)
    assert.doesNotMatch(boundSsh, /撤销访问/)
    assert.match(boundSsh, /删除/)

    const missing = rowOf(html, 'missing-tunnel-db')
    assert.match(missing, /associated SSH local tunnel is missing or invalid/)
    assert.match(missing, /查看/)
    assert.doesNotMatch(missing, /关联已有本地转发/)
    assert.doesNotMatch(missing, />编辑</)

    // Every legacy resource has exactly one row/entry and no stale duplicate account row.
    assert.equal((html.match(/历史连接 · 待修复/g) || []).length, 3)

    // When the shared gateway snapshot failed to load, rows show an explicit
    // unknown state with a retry action instead of a misleading allowed badge.
    const failed = await renderToString(appFor(TunnelsPage, { ...props, gatewayLoadState: 'error' }))
    assert.match(failed, /lt-gateway-unknown/)
    assert.match(failed, /状态未知 \/ 重试/)
    assert.match(rowOf(failed, 'orders-db'), /状态未知 \/ 重试/)
    assert.match(rowOf(failed, 'legacy-direct-db'), /状态未知 \/ 重试/)
    assert.match(failed, /lt-gateway-retry/)

    const source = readFileSync(new URL('../src/components/pages/TunnelsPage.vue', import.meta.url), 'utf8')
    assert.match(source, /@click="emit\('retry-gateway'\)"/)
    assert.match(source, /onLegacyView\(\$event, entry\.row\)/)
    assert.match(source, /onLegacyRevoke\(\$event, entry\.resource\)/)
    assert.match(source, /entry\.kind === 'legacy' && entry\.resource\.targetMode === 'direct' && entry\.resource\.type !== 'ssh'/)
    assert.match(source, /emit\('set-resource-enabled', \{ id: String\(resource\.id\), enabled: Boolean\(enabled\) \}\)/)
  })
})

test('jumper provider shows unknown agent state and retries after a gateway load failure', async () => {
  await withServer(async (server) => {
    const { default: JumpersPage } = await server.ssrLoadModule('/src/components/pages/JumpersPage.vue')
    const html = await renderToString(appFor(JumpersPage, {
      jumpers: [{ id: 1, name: 'jumper-a', host: '10.0.0.1', port: 22, user: 'ops', authType: 'ssh_key', keyPath: '~/.ssh/id_rsa' }],
      tunnels: [],
      gatewayLoadState: 'error',
      agentStatsByJumperId: new Map(),
      agentCandidateCounts: new Map(),
    }))
    assert.match(html, /状态未知 \/ 重试/)
    assert.match(html, /provider-agent-stat/)
    const source = readFileSync(new URL('../src/components/pages/JumpersPage.vue', import.meta.url), 'utf8')
    assert.match(source, /@click="emit\('retry-gateway'\)"/)
    assert.match(source, /gatewayLoadState === 'error'/)
    assert.match(source, /app\.providers\.resources\.agentUnknown/)
  })
})

test('App route signature refreshes gateway resources only when routes change', async () => {
  const source = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
  assert.match(source, /function gatewayRouteSignature\(\)/)
  assert.match(source, /String\(tunnel\?\.remoteHost \|\| ''\),\s*Number\(tunnel\?\.remotePort\) \|\| 0/)
  assert.match(source, /jumper\?\.needsCredentials \? 1 : 0/)
  assert.match(source, /if \(lastGatewayRouteSignature === ''\) \{\s*lastGatewayRouteSignature = signature\s*return\s*\}/)
  assert.match(source, /if \(signature === lastGatewayRouteSignature\) return\s*lastGatewayRouteSignature = signature\s*void gatewayResources\.refresh\(\)/)
  assert.match(source, /syncGatewayRouteSnapshot\(\)\s*\}\s*catch \(err\) \{\s*const message = errorMessage\(err, 'Failed to load config from backend\.'\)/)
})
