import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  aggregateAgentState,
  allowedResourcesForJumper,
  buildAgentStatsByJumperId,
  buildResourcesByTunnelId,
  indexAllowedByJumper,
  isAgentAllowed,
  resourceAgentState,
  resourcesForTunnel,
  splitGatewayResources,
  summarizeAllowedResources,
} from '../src/utils/gateway-resources.js'

// Section 2 acceptance fixture: A and B jumpers, T1 the only real SSH local
// tunnel (stopped), R1/R2 MySQL accounts bound to T1, R3 fixed SSH on A,
// R4 dynamic SSH on B, R5 legacy direct database (not allowed), R6 broken.
function fixture() {
  return {
    jumpers: [
      { id: 1, name: 'A' },
      { id: 2, name: 'B' },
    ],
    tunnels: [
      { id: 10, name: 'T1', provider: 'ssh', mode: 'local', status: 'stopped', jumperIds: [1, 2] },
    ],
    resources: [
      { id: 'R1', name: 'mysql-r1', type: 'mysql', targetMode: '', tunnelId: 10, jumperIds: [1, 2], enabled: true, verified: true, problem: '' },
      { id: 'R2', name: 'mysql-r2', type: 'mysql', targetMode: '', tunnelId: 10, jumperIds: [1, 2], enabled: true, verified: true, problem: '' },
      { id: 'R3', name: 'ssh-fixed', type: 'ssh', targetMode: 'direct', targetHost: '192.0.2.30', targetPort: 22, jumperIds: [1], enabled: true, verified: true, problem: '' },
      { id: 'R4', name: 'ssh-dynamic', type: 'ssh', targetMode: 'direct', sshTargetMode: 'dynamic', sshTargetScope: 'whitelist', sshTargetCidrs: ['192.0.2.0/24'], jumperIds: [2], enabled: true, verified: true, problem: '' },
      { id: 'R5', name: 'legacy-db', type: 'mysql', targetMode: 'direct', targetHost: '192.0.2.40', targetPort: 3306, jumperIds: [1], enabled: false, verified: false, problem: 'connection verification required' },
      { id: 'R6', name: 'broken', type: 'ssh', targetMode: 'direct', targetHost: '192.0.2.41', targetPort: 22, jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH local tunnel is missing or invalid' },
    ],
  }
}

test('acceptance fixture: A and B each count three allowed resources, global unique is four', () => {
  const { resources } = fixture()
  const stats = buildAgentStatsByJumperId(resources)
  const a = stats.get(1)
  const b = stats.get(2)
  assert.equal(a.total, 3)
  assert.equal(a.ssh, 1)
  assert.equal(a.database, 2)
  assert.deepEqual([...a.resourceIds].sort(), ['R1', 'R2', 'R3'])
  assert.equal(b.total, 3)
  assert.equal(b.ssh, 1)
  assert.equal(b.database, 2)
  assert.deepEqual([...b.resourceIds].sort(), ['R1', 'R2', 'R4'])

  const globalUnique = new Set([...a.resourceIds, ...b.resourceIds])
  assert.equal(globalUnique.size, 4)

  const index = indexAllowedByJumper(resources)
  assert.equal(index.get(1).size, 3)
  assert.equal(index.get(2).size, 3)
  assert.equal(indexAllowedByJumper(resources).get(3), undefined)
})

test('revoking R2 updates both jumpers without touching tunnel link counts', () => {
  const data = fixture()
  data.resources = data.resources.map(r => r.id === 'R2' ? { ...r, enabled: false } : r)
  const stats = buildAgentStatsByJumperId(data.resources)
  assert.equal(stats.get(1).total, 2)
  assert.equal(stats.get(2).total, 2)
  const globalUnique = new Set([...stats.get(1).resourceIds, ...stats.get(2).resourceIds])
  assert.equal(globalUnique.size, 3)
  // T1 remains linked to both jumpers.
  assert.deepEqual(data.tunnels[0].jumperIds, [1, 2])
})

test('statistics ignore search/filter scope and MCP runtime state', () => {
  const { resources, tunnels } = fixture()
  // Searching only A hides B's tunnels but the shared snapshot is unchanged.
  const visibleTunnels = tunnels.filter(t => (t.jumperIds ?? []).includes(1))
  assert.equal(visibleTunnels.length, 1)
  const stats = buildAgentStatsByJumperId(resources)
  // Searching only A still yields A's full allowed set and B keeps its own.
  assert.equal(stats.get(1).total, 3)
  assert.equal(stats.get(2).total, 3)
  const globalUnique = new Set([...stats.get(1).resourceIds, ...stats.get(2).resourceIds])
  assert.equal(globalUnique.size, 4)
})

test('duplicate hop ids count once per resource and string/number ids normalize', () => {
  const resources = [
    { id: 'r1', type: 'mysql', jumperIds: [1, 1, '1', 2, 'bad', 0, -1, null, 1.5], enabled: true, verified: true, problem: '' },
  ]
  const stats = buildAgentStatsByJumperId(resources)
  assert.equal(stats.get(1).total, 1)
  assert.equal(stats.get(2).total, 1)
  assert.equal(stats.get(0), undefined)
  assert.equal(stats.size, 2)
})

test('string and numeric resource ids collapse to one entry per jumper', () => {
  const resources = [
    { id: 7, type: 'ssh', jumperIds: [1], enabled: true, verified: true, problem: '' },
    { id: '7', type: 'ssh', jumperIds: [1], enabled: true, verified: true, problem: '' },
  ]
  const stats = buildAgentStatsByJumperId(resources)
  assert.equal(stats.get(1).total, 1)
  assert.equal(stats.get(1).resourceIds[0], '7')
})

test('unverified, broken and disallowed resources never count as allowed', () => {
  assert.equal(isAgentAllowed({ enabled: true, verified: true, problem: '' }), true)
  assert.equal(isAgentAllowed({ enabled: true, verified: true }), true)
  assert.equal(isAgentAllowed({ enabled: true, verified: true, problem: 'x' }), false)
  assert.equal(isAgentAllowed({ enabled: false, verified: true, problem: '' }), false)
  assert.equal(isAgentAllowed({ enabled: true, verified: false, problem: '' }), false)
  assert.equal(isAgentAllowed(null), false)

  const resources = [
    { id: 'u', type: 'ssh', jumperIds: [1], enabled: true, verified: false, problem: 'connection verification required' },
    { id: 'p', type: 'ssh', jumperIds: [1], enabled: false, verified: false, problem: 'associated SSH jumper is missing or requires credentials' },
    { id: 'd', type: 'mysql', jumperIds: [1], enabled: false, verified: true, problem: '' },
  ]
  const stats = buildAgentStatsByJumperId(resources)
  assert.equal(stats.get(1), undefined)
  assert.equal(resourceAgentState(resources[0]), 'unverified')
  assert.equal(resourceAgentState(resources[1]), 'problem')
  assert.equal(resourceAgentState(resources[2]), 'denied')
  assert.equal(resourceAgentState({ enabled: true, verified: true, problem: '' }), 'allowed')
})

test('allowed resources for a jumper lists multi-hop resources once per hop', () => {
  const { resources } = fixture()
  assert.deepEqual(allowedResourcesForJumper(resources, 1).map(r => r.id).sort(), ['R1', 'R2', 'R3'])
  assert.deepEqual(allowedResourcesForJumper(resources, 2).map(r => r.id).sort(), ['R1', 'R2', 'R4'])
  assert.deepEqual(allowedResourcesForJumper(resources, 99), [])
})

test('resources group by resolved tunnel id and direct resources stay standalone', () => {
  const { resources } = fixture()
  const byTunnel = buildResourcesByTunnelId(resources)
  assert.equal(byTunnel.get(10).length, 2)
  assert.deepEqual(resourcesForTunnel(byTunnel, 10).map(r => r.id).sort(), ['R1', 'R2'])
  assert.deepEqual(resourcesForTunnel(byTunnel, 99), [])

  const split = splitGatewayResources(resources)
  assert.deepEqual(split.servers.map(r => r.id).sort(), ['R3', 'R4', 'R6'])
  assert.deepEqual(split.legacy.map(r => r.id), ['R5'])
  assert.deepEqual(split.databases.map(r => r.id).sort(), ['R1', 'R2'])
})

test('aggregate state prefers allowed, then problem, then unverified, then denied', () => {
  const allowed = { id: 'a', type: 'ssh', enabled: true, verified: true, problem: '' }
  const problem = { id: 'b', type: 'ssh', enabled: false, verified: false, problem: 'jumper missing' }
  const unverified = { id: 'c', type: 'mysql', enabled: false, verified: false, problem: 'connection verification required' }
  const denied = { id: 'd', type: 'mysql', enabled: false, verified: true, problem: '' }
  assert.equal(aggregateAgentState([allowed, problem, unverified, denied]).state, 'allowed')
  assert.equal(aggregateAgentState([allowed, problem, unverified, denied]).allowedCount, 1)
  assert.equal(aggregateAgentState([problem, unverified, denied]).state, 'problem')
  assert.equal(aggregateAgentState([unverified, denied]).state, 'unverified')
  assert.equal(aggregateAgentState([denied]).state, 'denied')
  assert.equal(aggregateAgentState([]).state, 'none')
})

test('empty chain resources are ignored instead of being attached to a jumper', () => {
  const resources = [{ id: 'x', type: 'ssh', jumperIds: [], enabled: true, verified: true, problem: '' }]
  assert.equal(buildAgentStatsByJumperId(resources).size, 0)
  assert.equal(indexAllowedByJumper(resources).size, 0)
})

test('summarizeAllowedResources deduplicates by id and counts ssh vs database independently of tunnel state', () => {
  const { resources } = fixture()
  assert.deepEqual(summarizeAllowedResources(resources), { total: 4, ssh: 2, database: 2 })

  // Preview fixture shape: 3 allowed ssh (fixed, dynamic, bound), 1 allowed mysql, 1 disabled clickhouse.
  const previewResources = [
    { id: 'r1', type: 'ssh', targetMode: 'direct', enabled: true, verified: true, problem: '', jumperIds: [2] },
    { id: 'r5', type: 'ssh', targetMode: 'direct', sshTargetMode: 'dynamic', enabled: true, verified: true, problem: '', jumperIds: [2] },
    { id: 'r2', type: 'ssh', tunnelId: 102, enabled: true, verified: true, problem: '', jumperIds: [1] },
    { id: 'r3', type: 'mysql', tunnelId: 103, enabled: true, verified: true, problem: '', jumperIds: [1] },
    { id: 'r4', type: 'clickhouse', tunnelId: 104, enabled: false, verified: true, problem: '', jumperIds: [1] },
  ]
  assert.deepEqual(summarizeAllowedResources(previewResources), { total: 4, ssh: 3, database: 1 })

  // Duplicate string/number IDs, multi-hop chains, various DB engines, legacy standalone, and excluded states.
  const edgeCases = [
    { id: 10, type: 'ssh', enabled: true, verified: true, problem: '', jumperIds: [1, 2, 3] },
    { id: '10', type: 'ssh', enabled: true, verified: true, problem: '', jumperIds: [1] },
    { id: 'db-redis', type: 'redis', enabled: true, verified: true },
    { id: 'db-pg', type: 'postgres', enabled: true, verified: true, problem: '' },
    { id: 'legacy-ok', type: 'mysql', targetMode: 'direct', enabled: true, verified: true, problem: '' },
    { id: 'unverified', type: 'ssh', enabled: true, verified: false, problem: '' },
    { id: 'broken', type: 'mysql', enabled: true, verified: true, problem: 'associated SSH local tunnel is missing or invalid' },
    { id: 'disabled', type: 'ssh', enabled: false, verified: true, problem: '' },
    { type: 'ssh', enabled: true, verified: true, problem: '' },
    null,
  ]
  assert.deepEqual(summarizeAllowedResources(edgeCases), { total: 4, ssh: 1, database: 3 })
  assert.deepEqual(summarizeAllowedResources([]), { total: 0, ssh: 0, database: 0 })
  assert.deepEqual(summarizeAllowedResources(null), { total: 0, ssh: 0, database: 0 })
})
