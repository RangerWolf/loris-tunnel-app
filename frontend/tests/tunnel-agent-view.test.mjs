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

test('tunnel list merges status, latency and agent state without double counting', async () => {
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
    const { default: TunnelsPage } = await server.ssrLoadModule('/src/components/pages/TunnelsPage.vue')
    const jumpers = [
      { id: 1, name: 'aws-jumper' },
      { id: 2, name: 'dev-jumper' },
      { id: 3, name: 'office-jumper' },
    ]
    const tunnels = [
      { id: 1, name: 'db-prod', provider: 'ssh', mode: 'local', status: 'running', jumperIds: [1, 2], localHost: '127.0.0.1', localPort: 3306, remoteHost: 'db.internal', remotePort: 3306, latencyMs: 202, latencyState: 'ok' },
      { id: 2, name: 'web-stop', provider: 'ssh', mode: 'local', status: 'stopped', jumperIds: [2], localHost: '127.0.0.1', localPort: 8080, remoteHost: 'web.internal', remotePort: 80 },
      { id: 3, name: 'dev-reconnect', provider: 'devtunnel', mode: 'auto', status: 'reconnecting', localHost: '127.0.0.1', localPort: 5173, latencyState: 'timeout', reconnect: { phase: 'network', attempt: 2, maxAttempts: 5, backoffSeconds: 3 } },
      { id: 4, name: 'dev-error', provider: 'devtunnel', mode: 'auto', status: 'error', lastError: 'boom', localHost: '127.0.0.1', localPort: 5174 },
      { id: 5, name: 'web-running', provider: 'ssh', mode: 'local', status: 'running', jumperIds: [3], localHost: '127.0.0.1', localPort: 9000, remoteHost: 'web.internal', remotePort: 80, latencyMs: 0 },
      { id: 6, name: 'db-copy', provider: 'ssh', mode: 'local', status: 'running', jumperIds: [1, 2], localHost: '127.0.0.1', localPort: 3307, remoteHost: 'db.internal', remotePort: 3306 },
    ]
    const resources = [
      { id: 'R1', name: 'orders-reader', type: 'mysql', enabled: true, verified: true, problem: '', jumperIds: [1, 2], tunnelId: 1, resolvedHost: 'db.internal', resolvedPort: 3306, username: 'reader', policyId: 'p1' },
      { id: 'R2', name: 'orders-writer', type: 'mysql', enabled: false, verified: true, problem: '', jumperIds: [1, 2], tunnelId: 1, resolvedHost: 'db.internal', resolvedPort: 3306, username: 'writer', policyId: 'p2' },
      { id: 'R3', name: 'web-report', type: 'postgres', enabled: true, verified: false, problem: 'connection verification required', jumperIds: [2], tunnelId: 2, resolvedHost: 'web.internal', resolvedPort: 5432, username: 'report', policyId: 'p1' },
      { id: 'S1', name: 'ops-server', type: 'ssh', enabled: true, verified: true, problem: '', jumperIds: [3], targetMode: 'direct', sshTargetMode: 'fixed', resolvedHost: '10.0.0.9', resolvedPort: 22, username: 'ops', policyId: 'p3' },
      { id: 'S2', name: 'deploy-server', type: 'ssh', enabled: true, verified: true, problem: '', jumperIds: [2], targetMode: 'direct', sshTargetMode: 'dynamic', sshTargetScope: 'whitelist', sshTargetCidrs: ['10.0.0.0/8'], targetPort: 2222, username: 'deploy', policyId: 'p3' },
      { id: 'L1', name: 'legacy-db', type: 'postgres', enabled: true, verified: false, problem: 'connection verification required', jumperIds: [1], targetMode: 'direct', resolvedHost: 'old.internal', resolvedPort: 5432, username: 'legacy', policyId: 'p1' },
    ]
    const split = splitGatewayResources(resources)
    const pendingTunnelActions = reactive(new Map([[2, 'start'], [6, 'stop']]))
    const props = {
      pendingTunnelActions,
      tunnels,
      groups: [],
      modeOptions: [],
      tunnelAiDebugStates: {},
      getTunnelJumperLabel: (tunnel) => tunnel.jumperIds.map((id) => jumpers.find((j) => j.id === id)?.name || id).join(' → '),
      resourcesByTunnelId: buildResourcesByTunnelId(resources),
      sshResources: split.servers,
      legacyResources: split.legacy,
      rowBusyIds: new Set(),
      rowErrors: {},
      jumpers,
      policies: [{ id: 'p1', name: 'readonly' }, { id: 'p2', name: 'analyst' }, { id: 'p3', name: 'ssh-ops' }],
    }
    const html = await renderToString(appFor(TunnelsPage, props))

    const head = html.match(/<thead>[\s\S]*?<\/thead>/)?.[0] || ''
    assert.equal((head.match(/<th\b/g) || []).length, 6)
    const headText = head.replace(/<[^>]+>/g, ' ').replace(/\s+/g, ' ')
    for (const label of ['名称', '路由', '连接', '状态', 'Agent', '操作']) {
      assert.ok(headText.includes(label), `header missing ${label}`)
    }
    assert.match(head, /<th class="tunnel-agent-cell">Agent<\/th>/)
    assert.equal(/dropdown|funnel/.test(head), false)

    // Status column merges latency and pending direction.
    const runningRow = rowOf(html, 'db-prod')
    assert.match(runningRow, /<span class="running lt-status-dot"/)
    assert.match(runningRow, /lt-row-status-text">202 ms</)
    assert.match(runningRow, /title="运行中[\s\S]*?SSH keepalive/)
    assert.match(rowOf(html, 'web-stop'), /<span class="busy lt-status-dot"/)
    assert.match(rowOf(html, 'web-stop'), /lt-row-status-text">连接中</)
    assert.match(rowOf(html, 'web-running'), /lt-row-status-text">运行中</)
    assert.match(rowOf(html, 'web-running'), /<span class="running lt-status-dot"/)
    assert.match(rowOf(html, 'db-copy'), /lt-row-status-text">停止中</)
    assert.match(rowOf(html, 'dev-reconnect'), /<span class="busy lt-status-dot"/)
    assert.match(rowOf(html, 'dev-reconnect'), /lt-row-status-text">重连中</)
    assert.match(rowOf(html, 'dev-error'), /<span class="error lt-status-dot"/)
    assert.match(rowOf(html, 'dev-error'), /lt-row-status-text">错误</)

    // Single-row label+select toolbar: no status chips, no separate jumper banner.
    assert.doesNotMatch(html, /lt-filter-chip/)
    assert.doesNotMatch(html, /lt-jumper-filter-bar/)
    assert.match(html, /<span>状态<\/span>[\s\S]*?aria-label="按状态筛选"[\s\S]*?全部 \(9\)/)
    assert.match(html, /<span>服务商<\/span>[\s\S]*?全部服务商/)
    assert.match(html, /<span>Agent<\/span>[\s\S]*?aria-label="按 Agent 状态筛选"[\s\S]*?全部 \(9\)/)
    assert.match(html, /<span>分组方式<\/span>[\s\S]*?我的分组/)

    // Status select filters running/error/stopped/busy cleanly.
    const runningOnly = await renderToString(appFor(TunnelsPage, { ...props, initialStatusFilter: 'running' }))
    assert.match(runningOnly, /运行中 \(3\)/)
    assert.match(runningOnly, /db-prod/)
    assert.match(runningOnly, /web-running/)
    assert.match(runningOnly, /db-copy/)
    assert.doesNotMatch(runningOnly, /web-stop|dev-reconnect|dev-error|ops-server/)

    const busyOnly = await renderToString(appFor(TunnelsPage, { ...props, initialStatusFilter: 'busy' }))
    assert.match(busyOnly, /忙碌 \(3\)/)
    assert.match(busyOnly, /web-stop/)
    assert.match(busyOnly, /db-copy/)
    assert.match(busyOnly, /dev-reconnect/)
    assert.doesNotMatch(busyOnly, /db-prod|dev-error/)

    // Agent select filters linked/unlinked/allowed/unverified/servers cleanly.
    const linkedOnly = await renderToString(appFor(TunnelsPage, { ...props, initialAgentFilter: 'linked' }))
    assert.match(linkedOnly, /已关联 \(5\)/)
    assert.match(linkedOnly, /db-prod/)
    assert.match(linkedOnly, /web-stop/)
    assert.match(linkedOnly, /ops-server/)
    assert.match(linkedOnly, /deploy-server/)
    assert.match(linkedOnly, /legacy-db/)
    assert.doesNotMatch(linkedOnly, /web-running|dev-reconnect|dev-error|db-copy/)

    const unlinkedOnly = await renderToString(appFor(TunnelsPage, { ...props, initialAgentFilter: 'unlinked' }))
    assert.match(unlinkedOnly, /未关联 \(4\)/)
    assert.match(unlinkedOnly, /web-running/)
    assert.match(unlinkedOnly, /dev-reconnect/)
    assert.match(unlinkedOnly, /dev-error/)
    assert.match(unlinkedOnly, /db-copy/)
    assert.doesNotMatch(unlinkedOnly, /db-prod|ops-server|deploy-server/)

    const serversOnly = await renderToString(appFor(TunnelsPage, { ...props, initialAgentFilter: 'servers' }))
    assert.match(serversOnly, /远程服务器 \(2\)/)
    assert.match(serversOnly, /ops-server/)
    assert.match(serversOnly, /deploy-server/)
    assert.doesNotMatch(serversOnly, /db-prod|web-stop|legacy-db/)

    // Legacy multi-account tunnel renders conflict status without username hover tooltip or expand arrow.
    assert.match(runningRow, /lt-agent-status-text">需处理</)
    assert.doesNotMatch(runningRow, /bi-chevron-/)
    assert.doesNotMatch(runningRow, /orders-reader/)
    assert.equal((html.match(/<!--\[-->db-prod<!--\]-->/g) || []).length, 1)
    assert.match(rowOf(html, 'web-stop'), /lt-agent-status-text">待验证</)
    assert.match(rowOf(html, 'web-running'), /lt-agent-status-text">未配置</)

    // Standalone server row: no forwarding power action, direct gateway actions only.
    const serverRow = rowOf(html, 'ops-server')
    assert.match(serverRow, /SSH - AI远程执行/)
    assert.match(serverRow, /10\.0\.0\.9:22/)
    assert.match(serverRow, /用户名 ops|ops/)
    assert.match(serverRow, /office-jumper/)
    assert.match(serverRow, /lt-agent-status-text">已允许</)
    assert.doesNotMatch(serverRow, /bi-power|bi-pause|toggle-tunnel/)
    assert.match(serverRow, /bi-three-dots/)
    const dynamicRow = rowOf(html, 'deploy-server')
    assert.match(dynamicRow, /动态目标 :2222/)
    assert.match(dynamicRow, /白名单 10\.0\.0\.0\/8/)
    assert.match(dynamicRow, /dev-jumper/)

    // Legacy direct database stays manageable and marked as legacy/repair.
    const legacyRow = rowOf(html, 'legacy-db')
    assert.match(legacyRow, /历史连接 · 待修复/)
    assert.match(legacyRow, /old\.internal:5432/)
    assert.match(legacyRow, /lt-agent-status-text">待验证</)
    assert.doesNotMatch(legacyRow, /bi-power|bi-pause/)

    // Searching by jumper name populates search box and matches any hop of a multi-hop chain without an extra banner.
    const filtered = await renderToString(appFor(TunnelsPage, {
      ...props,
      searchQuery: 'dev-jumper',
    }))
    assert.match(filtered, /value="dev-jumper"/)
    assert.doesNotMatch(filtered, /lt-jumper-filter-bar|清除跳板机筛选/)
    assert.match(filtered, /db-prod/)
    assert.match(filtered, /web-stop/)
    assert.match(filtered, /deploy-server/)
    assert.doesNotMatch(filtered, /web-running/)
    assert.doesNotMatch(filtered, /ops-server/)
    assert.doesNotMatch(filtered, /legacy-db/)

    // Grouped-by-jumper view renders a multi-hop tunnel once under its full ordered chain.
    const grouped = await renderToString(appFor(TunnelsPage, {
      ...props,
      initialGroupViewMode: 'jumper',
    }))
    assert.match(grouped, /aws-jumper → dev-jumper/)
    assert.equal((grouped.match(/<!--\[-->db-prod<!--\]-->/g) || []).length, 1)

    const source = readFileSync(new URL('../src/components/pages/TunnelsPage.vue', import.meta.url), 'utf8')
    assert.match(source, /key: `resource:\$\{resource\.id\}`/)
    assert.match(source, /emit\('set-resource-enabled', \{ id: String\(resource\.id\), enabled: Boolean\(enabled\) \}\)/)
    assert.match(source, /emit\('edit-resource', resource\)/)
    assert.match(source, /emit\('remove-resource', resource\)/)
    assert.doesNotMatch(source, /clear-jumper-filter|lt-jumper-filter-bar|lt-filter-chip/)
    assert.match(source, /tunnel-agent-detail-row/)
    assert.match(source, /colspan="6"/)
    assert.match(source, /app\.tunnels\.agent\.deny/)
    assert.match(source, /app\.tunnels\.agent\.allow'/)
    assert.match(source, /app\.tunnels\.agent\.verifyAndAllow/)
    assert.match(source, /onResourceActionSelect/)
    assert.match(source, /if \(action === 'configure-agent'\)/)
    assert.match(source, /isListedError\(status\) \{[\s\S]*?status === 'error'/)
    assert.doesNotMatch(source, /status === 'reconnecting' \|\| status === 'error'/)
    assert.match(source, /groupViewMode\.value === 'jumper'/)
    assert.match(source, /<th class="tunnel-agent-cell">\{\{ \$t\('app\.tunnels\.table\.agent'\) \}\}<\/th>/)
    assert.doesNotMatch(source, /lt-th-filter/)

    const appSource = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
    assert.match(appSource, /:resources-by-tunnel-id="resourcesByTunnelId"/)
    assert.match(appSource, /:ssh-resources="sshResources"/)
    assert.match(appSource, /:legacy-resources="legacyResources"/)
    assert.match(appSource, /function viewJumperTunnels\(jumperId\)[\s\S]*?tunnelSearchQuery\.value = jumper\.name/)
    assert.doesNotMatch(appSource, /:jumper-filter=|@clear-jumper-filter=/)
    assert.match(appSource, /@set-resource-enabled="handleSetResourceEnabled"/)
    assert.match(appSource, /@edit-resource="handleEditResource"/)
    assert.match(appSource, /@remove-resource="handleRemoveResource"/)
  } finally {
    await server.close()
  }
})
