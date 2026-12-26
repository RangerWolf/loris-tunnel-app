import assert from 'node:assert/strict'
import test from 'node:test'
import { formatAddress } from '../src/utils/select-display.js'

test('address formatting keeps short values and the port while shortening long hosts', () => {
  assert.equal(formatAddress('192.0.2.18:22'), '192.0.2.18:22')
  assert.equal(formatAddress(''), '')
  const long = 'ipv6-long-host-name-for-display.internal.example.com:2222'
  const shortened = formatAddress(long, 36)
  assert.ok(shortened.length <= 36)
  assert.ok(shortened.endsWith(':2222'))
  assert.ok(shortened.includes('…'))
  assert.ok(shortened.startsWith('ipv6-long'))
  const ipv6 = formatAddress('[2001:db8:85a3::8a2e:370:7334]:22', 30)
  assert.ok(ipv6.length <= 30)
  assert.ok(ipv6.endsWith(']:22'))
  assert.ok(ipv6.startsWith('['))
  assert.equal(formatAddress('[2001:db8::1]:22', 30), '[2001:db8::1]:22')
  const bare = formatAddress('2001:db8:85a3:0000:0000:8a2e:370:7334', 24)
  assert.ok(bare.length <= 24)
  assert.ok(bare.includes('…'))
})
