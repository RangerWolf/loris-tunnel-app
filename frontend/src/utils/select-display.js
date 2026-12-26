// Formats a host:port description for narrow menus. Long hosts are shortened
// in the middle while the port stays visible; bracketed IPv6 is kept intact.
export function formatAddress(address, max = 36) {
  const text = String(address ?? '')
  if (text.length <= max) return text
  let host = text
  let port = ''
  const bracketed = /^\[(.*)\]:(\d+)$/.exec(text)
  if (bracketed) {
    host = '[' + bracketed[1] + ']'
    port = ':' + bracketed[2]
  } else {
    const first = text.indexOf(':')
    const last = text.lastIndexOf(':')
    if (first > 0 && first === last) {
      host = text.slice(0, last)
      port = text.slice(last)
    }
  }
  const keep = Math.max(4, max - port.length - 1)
  if (host.length <= keep) return text
  const head = Math.ceil((keep - 1) / 2)
  const tail = keep - 1 - head
  return host.slice(0, head) + '…' + host.slice(host.length - tail) + port
}
