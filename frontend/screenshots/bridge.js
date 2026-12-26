import { frpStatus, syncStatus } from './data'

// Only the standalone screenshot entry imports this read-only fixture bridge.
// Unlisted actions reject; they never pretend to connect, save, or start tunnels.
const readonlyGroups = [
  ['system', 'hostname, whoami, date, uptime, uname, id'],
  ['cpu_memory', 'free, top, vmstat, mpstat, lscpu'],
  ['disk', 'df, du, lsblk, iostat'],
  ['process', 'ps, pgrep, pidstat'],
  ['network', 'ip addr/route/link, ss, netstat'],
  ['filesystem', 'ls, stat, file, cat, head, tail, find'],
  ['text_filter', 'grep, egrep, fgrep, wc, sort, uniq, cut'],
  ['compressed_logs', 'zcat, zgrep'],
  ['system_logs', 'journalctl, dmesg'],
  ['systemd', 'systemctl status/is-active/is-enabled/list-units'],
  ['docker', 'docker ps/logs/stats/inspect/images'],
  ['kubernetes', 'kubectl get/describe/logs/top/rollout/cluster-info/version'],
  ['sudo_dmesg', 'sudo -n dmesg'],
].map(([id, commands]) => ({ id, commands }))
const dbReadonlyGroups = [
  ['sql_query', 'SELECT, WITH, UNION'],
  ['sql_meta', 'SHOW DATABASES/TABLES/COLUMNS/CREATE/INDEX, DESCRIBE, EXPLAIN'],
  ['redis_read', 'PING, GET, MGET, EXISTS, TYPE, TTL, HGET/HGETALL, LRANGE, SMEMBERS, ZRANGE, SCAN, DBSIZE, INFO'],
  ['es_read', 'GET /_search, /_count, /_cat/*, /_mapping, /_settings, /_cluster/health, POST /_search'],
  ['mongo_read', 'find, findOne, countDocuments, distinct, aggregate (read-only), getCollectionNames, stats, explain'],
].map(([id, commands]) => ({ id, commands }))
const remoteFixture = {
  toolPermissions: {
    viewTunnels: true,
    runTunnels: false,
    editTunnels: false,
    viewProviders: false,
    manageJumpers: false,
    ssh: true,
    database: true,
  },
  readonlyGroups,
  dbReadonlyGroups,
  environment: 'dev', running: true, mcp: { enabled: true, port: 18765 },
  jumpers: [
    { id: 1, name: "jump-us", address: "192.0.2.1:22", syncId: "preview" },
    { id: 2, name: "adx-jumper", address: "192.0.2.18:22", syncId: "preview-jumper" },
    { id: 3, name: "reporting-prod", address: "db.example.com:2222", syncId: "preview-reporting" },
    { id: 4, name: "staging-server", address: "192.0.2.26:22", syncId: "preview-staging" },
    { id: 5, name: "ipv6-long-host-name-for-display.internal.example.com", address: "[2001:db8:85a3::8a2e:370:7334]:22", syncId: "preview-ipv6" },
  ],
  tunnels: [
    { id: 101, name: 'ssh-us', address: '192.0.2.10:22' },
    { id: 102, name: 'vps', address: '192.0.2.11:22' },
    { id: 103, name: 'mysql-us', address: '192.0.2.12:3306' },
    { id: 104, name: 'ck-us', address: '192.0.2.13:9000' },
  ],
  policies: [
    { id: 'ssh-readonly', name: 'SSH Read-Only', type: 'ssh', mode: 'readonly', preset: true, rules: [], enabledGroups: readonlyGroups.filter(g => g.id !== 'sudo_dmesg' && g.id !== 'kubernetes').map(g => g.id), customCommands: {}, customCategories: [], allowPipeline: true, allowGlob: true, allowStderrMerge: true },
    { id: 'ssh-unrestricted', name: 'SSH Unrestricted', type: 'ssh', mode: 'unrestricted', preset: true, rules: [] },
    { id: 'sql-readonly', name: 'SQL Read-Only', type: 'sql', mode: 'readonly', preset: true, rules: ['SELECT', 'SHOW', 'DESCRIBE', 'EXPLAIN'] },
    { id: 'policy-adx', name: 'ADX 运维', type: 'ssh', mode: 'readonly', preset: false, rules: [], enabledGroups: readonlyGroups.filter(g => g.id !== 'sudo_dmesg' && g.id !== 'kubernetes').map(g => g.id), customCommands: {}, allowPipeline: true, allowGlob: true, allowStderrMerge: true, customCategories: [
      { id: 'cat-other', name: '其他', commands: ['curl', 'agentcore'] },
      { id: 'cat-flink', name: 'Flink 管理命令', commands: ['flink'] },
      { id: 'cat-db', name: 'DB 管理命令', commands: ['mysql', 'redis-cli', 'mongosh'] },
      { id: 'cat-prom', name: 'Prometheus 命令', commands: ['promtool', 'prometheus'] },
    ] },
  ],
  resources: [
    { id: 'r1', name: 'adx-test-server-03', type: 'ssh', targetMode: 'direct', targetHost: '192.0.2.17', targetPort: 22, tunnelId: 0, tunnelName: '', policyId: 'policy-adx', verified: true, enabled: true, username: 'centos', authType: 'ssh_key', keyPath: '~/.ssh/dev02.pem', keySource: 'local', jumperIds: [2], jumperNames: ['adx-jumper'], address: '192.0.2.17:22', timeoutSeconds: 30 },
    { id: 'r5', name: 'adx-dynamic-gateway', type: 'ssh', targetMode: 'direct', targetHost: '', targetPort: 22, sshTargetMode: 'dynamic', sshTargetScope: 'any', sshTargetCidrs: [], tunnelId: 0, tunnelName: '', policyId: 'policy-adx', verified: true, enabled: true, username: 'root', authType: 'ssh_key', keyPath: '~/.ssh/id_rsa', keySource: 'local', jumperIds: [2], jumperNames: ['adx-jumper'], address: '', timeoutSeconds: 30 },
    { id: 'r2', name: 'my-vps', type: 'ssh', tunnelId: 102, tunnelName: 'vps', policyId: 'ssh-unrestricted', verified: true, enabled: true, username: 'demo', authType: 'ssh_agent', timeoutSeconds: 30 },
    { id: 'r3', name: 'prod-mysql', type: 'mysql', tunnelId: 103, tunnelName: 'mysql-us', policyId: 'sql-readonly', verified: true, enabled: true, username: 'reader', database: 'demo', timeoutSeconds: 120, maxRows: 1000 },
    { id: 'r4', name: 'prod-ck', type: 'clickhouse', tunnelId: 104, tunnelName: 'ck-us', policyId: 'sql-readonly', verified: true, enabled: false, username: 'reader', database: 'demo', timeoutSeconds: 120, maxRows: 1000 },
  ],
}
for (const r of remoteFixture.resources) {
  if (!r.tunnelId) continue
  r.address = remoteFixture.tunnels.find(t => t.id === r.tunnelId).address
  r.jumperNames = ['jump-us']
  r.jumperIds = [1]
}
function remoteState() {
  const scenario = new URLSearchParams(location.search).get('scenario')
  if (scenario === 'defaults-init-failed') {
    return {
      ...remoteFixture,
      running: false,
      mcpStarting: false,
      mcpError: '',
      viewTunnelsDefaultPending: false,
      mcp: { enabled: false, port: 18765 },
      resources: [],
      policies: [],
      defaultsInitialized: false,
      defaultsError: 'default policy save failed',
    }
  }
  if (scenario === 'legacy-auto') {
    return {
      ...remoteFixture,
      defaultsInitialized: true,
      resources: remoteFixture.resources.map(r => r.id === 'r1' ? { ...r, keySource: 'auto' } : r),
    }
  }
  if (scenario === 'defaults-retry-success') {
    return {
      ...remoteFixture,
      running: false,
      mcp: { enabled: false, port: 18765 },
      resources: [],
      policies: remoteFixture.policies,
      defaultsInitialized: true,
      defaultsError: '',
    }
  }
  if (scenario !== 'initial' && scenario !== 'empty-resources' && scenario !== 'empty-policies') return { ...remoteFixture, defaultsInitialized: true }
  return {
    ...remoteFixture,
    running: false,
    mcp: { enabled: false, port: 18765 },
    resources: [],
    tunnels: scenario === 'initial' ? [] : remoteFixture.tunnels,
    policies: scenario === 'empty-policies' ? [] : remoteFixture.policies,
    defaultsInitialized: true,
  }
}
const reads = {
  GetGateway: remoteState,
  DetectGatewayCLI: () => ({ status: 'cliUnknown' }),
  CheckGatewaySSHKey: input => {
    const path = String(input?.keyPath ?? '')
    const source = input?.keySource === 'jumper' ? 'jumper' : 'local'
    const stage = source === 'jumper' ? 'jumper_file' : 'local'
    const last = remoteFixture.jumpers.find(j => j.id === input?.jumperIds?.at(-1))
    const jumperName = source === 'jumper' ? (last?.name ?? '') : undefined
    if (path.includes('wide')) return { source, stage, status: 'ok', warning: 'KEY_PERMISSION_WIDE', mode: '0644', ...(jumperName ? { jumperName } : {}) }
    if (path.includes('missing')) return { source, stage, status: source === 'jumper' ? 'REMOTE_NOT_FOUND' : 'KEY_NOT_FOUND', place: source === 'jumper' ? 'hop_1' : 'target' }
    if (path.includes('locked')) return { source, stage, status: 'KEY_PASSPHRASE_REQUIRED', place: 'target' }
    return { source, stage, status: 'ok', ...(jumperName ? { jumperName } : {}) }
  },
  GetGatewayPolicyDefaults: kind => {
    const scenario = new URLSearchParams(location.search).get('scenario')
    if (scenario === 'reset-defaults-failed') {
      throw new Error('default policy save failed')
    }
    return remoteFixture.policies.find(p => p.type === kind && p.mode === 'readonly')
  },
  RetryGatewayPolicyDefaults: () => remoteState(),
  GetGatewayMCPJSON: () => JSON.stringify({ mcpServers: { 'loris-tunnel': { type: 'http', url: 'http://127.0.0.1:18765/mcp', headers: { Authorization: 'Bearer PREVIEW-NOT-A-REAL-TOKEN' } } } }, null, 2),
  GetFRPStatus: () => frpStatus,
  GetCloudSyncStatus: () => syncStatus,
  GetAutoRunEnabled: () => true,
  GetTrafficMonitorEnabled: () => true,
  GetConfigLocationInfo: () => ({ effectiveConfigDir: '/Users/demo/Library/Application Support/loris-tunnel', isCustomConfigDir: false }),
}
export const fixtureCalls = []
export function installPreviewBridge() {
  if (window.go || window.runtime) throw new Error('Screenshot preview must not run inside Wails')
  window.go = { main: { App: new Proxy({}, {
    get: (_, method) => async (...args) => {
      fixtureCalls.push(method)
      if (!Object.hasOwn(reads, method)) throw new Error(`Screenshot preview is read-only: ${String(method)}`)
      return structuredClone(reads[method](...args))
    },
  }) } }
  window.runtime = { EventsOnMultiple: () => () => {} }
  window.__screenshotFixtureCalls = fixtureCalls
}
