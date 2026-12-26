const CLICKHOUSE_PORTS = new Set([9000, 8123, 9440, 8443])
const DORIS_NAME = /doris/i
const CLICKHOUSE_NAME = /clickhouse|(^|[^a-z0-9])ck([^a-z0-9]|$)/i
const POSTGRES_NAME = /postgres|pgsql|(^|[^a-z0-9])pg([^a-z0-9]|$)/i
const MYSQL_NAME = /mysql|mariadb|tidb/i
const REDIS_NAME = /redis/i
const ELASTICSEARCH_NAME = /elastic|(^|[^a-z0-9])es([^a-z0-9]|$)/i
const MONGODB_NAME = /mongo/i

export function inferDatabaseEngine(tunnel) {
  const name = String(tunnel?.name ?? '')
  const port = Number(tunnel?.remotePort) || 0
  if (DORIS_NAME.test(name) || port === 9030) return 'doris'
  if (CLICKHOUSE_NAME.test(name) || CLICKHOUSE_PORTS.has(port)) return 'clickhouse'
  if (POSTGRES_NAME.test(name) || port === 5432) return 'postgres'
  if (MYSQL_NAME.test(name) || port === 3306) return 'mysql'
  if (REDIS_NAME.test(name) || port === 6379) return 'redis'
  if (ELASTICSEARCH_NAME.test(name) || port === 9200) return 'elasticsearch'
  if (MONGODB_NAME.test(name) || port === 27017) return 'mongodb'
  return ''
}

export function buildDatabaseTunnelOptions(tunnels = [], resources = []) {
  const linkedCounts = new Map()
  for (const r of resources) {
    if (!r || r.targetMode === 'direct') continue
    const id = Number(r.tunnelId) || 0
    if (id > 0) linkedCounts.set(id, (linkedCounts.get(id) ?? 0) + 1)
  }

  const candidates = []
  for (let i = 0; i < tunnels.length; i++) {
    const tunnel = tunnels[i]
    if (!tunnel) continue
    const port = Number(tunnel.remotePort) || 0
    const inferredEngine = inferDatabaseEngine(tunnel)
    if (port === 22 && !inferredEngine) continue
    const linkedCount = linkedCounts.get(Number(tunnel.id)) ?? 0
    const rank = linkedCount === 0
      ? (inferredEngine ? 0 : 1)
      : (inferredEngine ? 2 : 3)
    candidates.push({
      ...tunnel,
      jumperNames: Array.isArray(tunnel.jumperNames) ? tunnel.jumperNames : [],
      jumperIds: Array.isArray(tunnel.jumperIds) ? tunnel.jumperIds : [],
      inferredEngine,
      linkedCount,
      _rank: rank,
      _index: i,
    })
  }

  candidates.sort((a, b) => (a._rank - b._rank) || (a._index - b._index))
  return candidates.map(({ _rank, _index, ...item }) => item)
}

function truncateBytes(text, maxBytes) {
  const encoder = new TextEncoder()
  let out = ''
  let used = 0
  for (const ch of text) {
    const size = encoder.encode(ch).length
    if (used + size > maxBytes) break
    out += ch
    used += size
  }
  return out
}

export function suggestGatewayResourceName(baseName, resources = [], excludeId = '') {
  const trimmed = String(baseName ?? '').trim()
  if (!trimmed) return ''
  const taken = new Set(
    resources
      .filter(r => r && r.id !== excludeId)
      .map(r => String(r.name ?? '').trim().toLowerCase())
      .filter(Boolean)
  )
  const base = truncateBytes(trimmed, 100)
  if (!taken.has(base.toLowerCase())) return base
  const encoder = new TextEncoder()
  for (let n = 2; n < 10000; n++) {
    const suffix = `-${n}`
    const suffixBytes = encoder.encode(suffix).length
    const candidate = `${truncateBytes(trimmed, 100 - suffixBytes)}${suffix}`
    if (!taken.has(candidate.toLowerCase())) return candidate
  }
  return base
}
