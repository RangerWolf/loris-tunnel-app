import assert from 'node:assert/strict'
import { test } from 'node:test'
import { tunnelMatchesQuery } from '../src/utils/tunnel-search.js'

test('SSH local and remote tunnels match local/remote ports and host:port routes', () => {
  const localTunnel = {
    name: 'adx-gcp-mysql',
    provider: 'ssh',
    mode: 'local',
    localHost: '127.0.0.1',
    localPort: 3307,
    remoteHost: '10.53.241.3',
    remotePort: 3306,
    status: 'stopped',
    latencyMs: 45,
  }
  for (const query of ['3307', '127.0.0.1:3307', '3306', '10.53.241.3:3306', 'adx-jumper']) {
    assert.equal(tunnelMatchesQuery(localTunnel, query, { jumperLabel: 'adx-jumper' }), true, `expected match for ${query}`)
  }
  // Other columns stay unchanged (status, latency, unrelated port)
  for (const query of ['stopped', '已停止', '45', '9999']) {
    assert.equal(tunnelMatchesQuery(localTunnel, query, { jumperLabel: 'adx-jumper' }), false, `expected no match for ${query}`)
  }

  const ipv6Tunnel = {
    name: 'v6',
    provider: 'ssh',
    mode: 'remote',
    localHost: '::1',
    localPort: 8080,
    remoteHost: '2001:db8::1',
    remotePort: 9090,
  }
  for (const query of ['8080', '::1:8080', '[::1]:8080', '9090', '[2001:db8::1]:9090']) {
    assert.equal(tunnelMatchesQuery(ipv6Tunnel, query), true, `expected IPv6 match for ${query}`)
  }
})

test('SSH dynamic tunnel matches local endpoint and SOCKS5 without matching zero remotePort', () => {
  const dynamicTunnel = {
    name: 'office-proxy',
    provider: 'ssh',
    mode: 'dynamic',
    localHost: '127.0.0.1',
    localPort: 1080,
    remoteHost: '',
    remotePort: 0,
  }
  for (const query of ['1080', '127.0.0.1:1080', 'socks5', 'SOCKS5']) {
    assert.equal(tunnelMatchesQuery(dynamicTunnel, query), true, `expected match for ${query}`)
  }
  assert.equal(tunnelMatchesQuery(dynamicTunnel, '0'), true) // 1080 contains 0
  assert.equal(tunnelMatchesQuery({ ...dynamicTunnel, localHost: 'localhost', localPort: 1234 }, '0'), false)
})

test('FRP TCP and HTTP tunnels match local port, remote port, domain, and rendered route address', () => {
  const tcpTunnel = {
    name: 'db-frp',
    provider: 'frp',
    mode: 'tcp',
    localHost: '127.0.0.1',
    localPort: 5432,
    remotePort: 0,
    publicUrl: '',
    frp: { serverId: 's1', remotePort: 15432, domain: '' },
  }
  for (const query of ['5432', '127.0.0.1:5432', '15432', 'frp.example.com:15432']) {
    assert.equal(
      tunnelMatchesQuery(tcpTunnel, query, { jumperLabel: 'HK', routeUrl: 'frp.example.com:15432' }),
      true,
      `expected FRP TCP match for ${query}`,
    )
  }
  // Still matches configured remotePort even if server list hasn't loaded
  assert.equal(tunnelMatchesQuery(tcpTunnel, '15432', { routeUrl: '' }), true)

  const httpTunnel = {
    name: 'web-frp',
    provider: 'frp',
    mode: 'http',
    localHost: '127.0.0.1',
    localPort: 8080,
    publicUrl: '',
    frp: { serverId: 's1', remotePort: 0, domain: 'app.example.com' },
  }
  for (const query of ['8080', 'app.example.com', 'http://app.example.com:8088']) {
    assert.equal(
      tunnelMatchesQuery(httpTunnel, query, { routeUrl: 'http://app.example.com:8088' }),
      true,
      `expected FRP HTTP match for ${query}`,
    )
  }
})

test('Cloudflare tunnels match local port, hostname, and https URL even when stopped', () => {
  const cfTunnel = {
    name: 'cf-web',
    provider: 'cloudflare',
    mode: 'http',
    localHost: '127.0.0.1',
    localPort: 3000,
    publicUrl: '',
    cloudflare: { tunnelId: 'cf-123', hostname: 'web.example.com' },
  }
  for (const query of ['3000', '127.0.0.1:3000', 'web.example.com', 'https://web.example.com']) {
    assert.equal(
      tunnelMatchesQuery(cfTunnel, query, { jumperLabel: 'cf-123', routeUrl: 'https://web.example.com' }),
      true,
      `expected Cloudflare match for ${query}`,
    )
  }
})

test('Dev Tunnels match local port, tunnel port, and remote resource route URL', () => {
  const dtTunnel = {
    name: 'dev-preview',
    provider: 'devtunnel',
    mode: 'http',
    localHost: '127.0.0.1',
    localPort: 5173,
    publicUrl: '',
    devTunnel: { tunnelId: 'abc-123', tunnelPort: 5174 },
  }
  const routeUrl = 'https://abc-123-5174.asse.devtunnels.ms'
  for (const query of ['5173', '127.0.0.1:5173', '5174', 'asse.devtunnels.ms', routeUrl]) {
    assert.equal(
      tunnelMatchesQuery(dtTunnel, query, { jumperLabel: 'abc-123', routeUrl }),
      true,
      `expected DevTunnel match for ${query}`,
    )
  }
})
