import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import {
  buildDatabaseTunnelOptions,
  inferDatabaseEngine,
  suggestGatewayResourceName,
} from '../src/utils/gateway-tunnel.js'

const localeNames = ['zh-CN', 'zh-TW', 'zh-HK', 'en', 'ru']
const requiredKeys = [
  'connectionSource',
  'fromTunnel',
  'manualConfig',
  'databaseTunnel',
  'autoNameHint',
  'autoNamePlaceholder',
  'notTested',
  'pickTunnel',
  'searchTunnels',
  'tunnelLinked',
  'routeSummary',
  'jumperClient',
  'customCliPath',
  'collapse',
  'verifyCliPath',
]

test('inferDatabaseEngine detects engines by name priority and port', () => {
  assert.equal(inferDatabaseEngine({ name: 'prod-mysql', remotePort: 3306 }), 'mysql')
  assert.equal(inferDatabaseEngine({ name: 'analytics', remotePort: 3306 }), 'mysql')
  assert.equal(inferDatabaseEngine({ name: 'gcp-mariadb', remotePort: 13306 }), 'mysql')
  assert.equal(inferDatabaseEngine({ name: 'tidb-ro', remotePort: 4000 }), 'mysql')
  assert.equal(inferDatabaseEngine({ name: 'gcp-pg-read', remotePort: 15432 }), 'postgres')
  assert.equal(inferDatabaseEngine({ name: 'orders-db', remotePort: 5432 }), 'postgres')
  assert.equal(inferDatabaseEngine({ name: 'ck-analytics', remotePort: 9000 }), 'clickhouse')
  assert.equal(inferDatabaseEngine({ name: 'warehouse', remotePort: 8123 }), 'clickhouse')
  assert.equal(inferDatabaseEngine({ name: 'clickhouse-tls', remotePort: 9440 }), 'clickhouse')
  assert.equal(inferDatabaseEngine({ name: 'prod-doris-3306', remotePort: 3306 }), 'doris')
  assert.equal(inferDatabaseEngine({ name: 'fe-query', remotePort: 9030 }), 'doris')
  assert.equal(inferDatabaseEngine({ name: 'blackbox-worker', remotePort: 12345 }), '')
  assert.equal(inferDatabaseEngine({ name: 'bastion-ssh', remotePort: 22 }), '')
  assert.equal(inferDatabaseEngine({ name: 'upgrade-service', remotePort: 8080 }), '')
  assert.equal(inferDatabaseEngine({ name: 'stock-api', remotePort: 8080 }), '')
})

test('buildDatabaseTunnelOptions filters SSH port 22, prioritizes unlinked DB tunnels, and marks linked counts', () => {
  const tunnels = [
    { id: 1, name: 'ssh-box', remotePort: 22, address: '10.0.0.1:22', jumperNames: ['j1'] },
    { id: 2, name: 'already-linked-mysql', remotePort: 3306, address: '10.0.0.2:3306', jumperNames: ['j1'] },
    { id: 3, name: 'custom-port-service', remotePort: 13306, address: '10.0.0.3:13306', jumperNames: ['j1'] },
    { id: 4, name: 'fresh-pg', remotePort: 5432, address: '10.0.0.4:5432', jumperNames: ['j2'] },
    { id: 5, name: 'fresh-doris', remotePort: 9030, address: '10.0.0.5:9030', jumperNames: ['j2'] },
  ]
  const resources = [
    { id: 'r1', tunnelId: 2, targetMode: '' },
    { id: 'r2', tunnelId: 2, targetMode: '' },
    { id: 'r3', tunnelId: 4, targetMode: 'direct' },
  ]
  const options = buildDatabaseTunnelOptions(tunnels, resources)
  assert.deepEqual(options.map(item => item.id), [4, 5, 3, 2])
  assert.equal(options.find(item => item.id === 4).inferredEngine, 'postgres')
  assert.equal(options.find(item => item.id === 4).linkedCount, 0)
  assert.equal(options.find(item => item.id === 3).inferredEngine, '')
  assert.equal(options.find(item => item.id === 2).linkedCount, 2)
})

test('suggestGatewayResourceName handles duplicates and 100-byte limit', () => {
  const resources = [
    { id: 'a', name: 'prod-mysql' },
    { id: 'b', name: 'Prod-MySQL-2' },
  ]
  assert.equal(suggestGatewayResourceName('  fresh-pg  ', resources), 'fresh-pg')
  assert.equal(suggestGatewayResourceName('prod-mysql', resources), 'prod-mysql-3')
  assert.equal(suggestGatewayResourceName('prod-mysql', resources, 'a'), 'prod-mysql')
  assert.equal(suggestGatewayResourceName('', resources), '')

  const longName = 'a'.repeat(105)
  const truncated = suggestGatewayResourceName(longName, [])
  assert.equal(new TextEncoder().encode(truncated).length, 100)
  const dedupedLong = suggestGatewayResourceName(longName, [{ id: 'x', name: truncated }])
  assert.equal(new TextEncoder().encode(dedupedLong).length, 100)
  assert.ok(dedupedLong.endsWith('-2'))

  const cjkBase = '数据库'.repeat(15) // 135 UTF-8 bytes
  const cjkName = suggestGatewayResourceName(cjkBase, [])
  assert.ok(new TextEncoder().encode(cjkName).length <= 100)
})

test('all five locales define the gateway tunnel picker strings', () => {
  for (const name of localeNames) {
    const data = JSON.parse(readFileSync(new URL(`../src/locales/${name}.json`, import.meta.url), 'utf8'))
    for (const key of requiredKeys) {
      assert.equal(typeof data.gateway?.[key], 'string', `${name}.gateway.${key}`)
      assert.ok(data.gateway[key].trim().length > 0, `${name}.gateway.${key} must not be empty`)
    }
  }
})
