import { cloudflarePublicURL } from './cloudflare.js'

function appendEndpointTerms(terms, host, port) {
  const h = String(host || '').trim()
  const numericPort = Number(port)
  const p = Number.isInteger(numericPort) && numericPort > 0 ? String(numericPort) : ''
  if (h) terms.push(h)
  if (p) terms.push(p)
  if (h && p) {
    terms.push(`${h}:${p}`)
    if (h.includes(':') && !h.startsWith('[')) {
      terms.push(`[${h}]:${p}`)
    }
  }
}

export function tunnelRouteSearchTerms(tunnel, { routeUrl = '' } = {}) {
  const terms = []
  const provider = tunnel?.provider || 'ssh'

  const localHost = tunnel?.localHost || tunnel?.devTunnel?.localHost || tunnel?.cloudflare?.localHost
  const localPort = tunnel?.localPort || tunnel?.devTunnel?.localPort || tunnel?.cloudflare?.localPort
  appendEndpointTerms(terms, localHost, localPort)

  if (tunnel?.publicUrl) {
    terms.push(String(tunnel.publicUrl))
  }
  if (routeUrl) {
    terms.push(String(routeUrl))
  }

  if (provider === 'frp') {
    const remotePort = Number(tunnel?.frp?.remotePort)
    if (Number.isInteger(remotePort) && remotePort > 0) {
      terms.push(String(remotePort))
    }
    if (tunnel?.frp?.domain) {
      terms.push(String(tunnel.frp.domain))
    }
    return terms
  }

  if (provider === 'cloudflare') {
    const hostname = String(tunnel?.cloudflare?.hostname || '').trim()
    if (hostname) {
      terms.push(hostname)
      const url = cloudflarePublicURL(hostname)
      if (url) terms.push(url)
    }
    return terms
  }

  if (provider === 'devtunnel') {
    const tunnelPort = Number(tunnel?.devTunnel?.tunnelPort)
    if (Number.isInteger(tunnelPort) && tunnelPort > 0) {
      terms.push(String(tunnelPort))
    }
    return terms
  }

  if (tunnel?.mode === 'dynamic') {
    terms.push('SOCKS5')
  } else {
    appendEndpointTerms(terms, tunnel?.remoteHost, tunnel?.remotePort)
  }

  return terms
}

export function tunnelMatchesQuery(tunnel, query, { jumperLabel = '', routeUrl = '' } = {}) {
  const q = String(query || '').trim().toLowerCase()
  if (!q) return true

  const candidates = [
    tunnel?.name,
    jumperLabel,
    tunnel?.description,
    ...tunnelRouteSearchTerms(tunnel, { routeUrl }),
  ]

  return candidates.some((value) => String(value || '').toLowerCase().includes(q))
}
