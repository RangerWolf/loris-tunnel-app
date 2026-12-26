import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { formatGatewayDiagnostic, formatKeyCheck, initialKeySource, parseGatewayError, payloadKeySource } from '../src/utils/gateway-error.js'

const locales = ['zh-CN', 'zh-TW', 'zh-HK', 'en', 'ru'].map(name => ({
  name,
  gateway: JSON.parse(readFileSync(new URL(`../src/locales/${name}.json`, import.meta.url), 'utf8')).gateway,
}))

function translate(gateway) {
  return (key, params = {}) => {
    const name = key.replace(/^gateway\./, '')
    let text = gateway[name]
    assert.equal(typeof text, 'string', key)
    for (const [token, value] of Object.entries(params)) text = text.replaceAll(`{${token}}`, value)
    return text
  }
}

test('gateway diagnostics keep place, code, and a local hint', () => {
  for (const { name, gateway } of locales) {
    const t = translate(gateway)
    assert.equal(parseGatewayError('ssh: handshake failed'), null)
    const missing = formatGatewayDiagnostic('GW:target:KEY_NOT_FOUND', t)
    assert.equal(missing.summary, `${gateway.placeTarget} · ${gateway.errKeyNotFound}`)
    const hop = formatGatewayDiagnostic('wrapped GW:hop_1:AUTH_FAILED', t)
    assert.equal(hop.summary, `${gateway.placeHop.replace('{n}', '1')} · ${gateway.errAuthFailed}`)
    assert.equal(formatGatewayDiagnostic('GW:target:TIMEOUT', t).summary, `${gateway.placeTarget} · ${gateway.errTimeout}`)
    assert.equal(formatGatewayDiagnostic('GW:target:CONNECTION_REFUSED', t).summary, `${gateway.placeTarget} · ${gateway.errConnectionRefused}`)
    const both = formatGatewayDiagnostic('GW:key:KEY_NOT_FOUND_BOTH', t)
    assert.equal(both.summary, gateway.keyNotFoundBoth)
    assert.equal(both.summary.includes(gateway.placeTarget), false)
    const permission = formatGatewayDiagnostic('GW:target:KEY_PERMISSION', t)
    assert.match(permission.summary, new RegExp(gateway.errKeyPermission))
    assert.match(permission.summary, new RegExp(gateway.keyLocalHint))
    assert.equal(permission.summary.includes('PRIVATE KEY'), false, name)
  }
})

test('key source mapping defaults to local and keeps legacy auto explicit', () => {
  assert.equal(initialKeySource(null), 'local')
  assert.equal(initialKeySource({ authType: 'password' }), 'local')
  assert.equal(initialKeySource({ authType: 'ssh_key' }), 'local')
  assert.equal(initialKeySource({ authType: 'ssh_key', keySource: '' }), 'local')
  assert.equal(initialKeySource({ authType: 'ssh_key', keySource: 'auto' }), 'auto')
  assert.equal(initialKeySource({ authType: 'ssh_key', keySource: 'jumper' }), 'jumper')
  assert.equal(initialKeySource({ authType: 'ssh_key', keySource: 'local' }), 'local')
  assert.equal(payloadKeySource(true, 'ssh_key', 'auto'), '')
  assert.equal(payloadKeySource(false, 'ssh_agent', 'auto'), '')
  assert.equal(payloadKeySource(false, 'password', 'jumper'), '')
  assert.equal(payloadKeySource(false, 'ssh_key', 'auto'), 'auto')
  assert.equal(payloadKeySource(false, 'ssh_key', 'jumper'), 'jumper')
  assert.equal(payloadKeySource(false, 'ssh_key', ''), 'local')
  assert.equal(payloadKeySource(false, 'ssh_key', 'local'), 'local')
})

test('key verification results map to concise status lines in every locale', () => {
  for (const { name, gateway } of locales) {
    const t = translate(gateway)
    assert.deepEqual(formatKeyCheck(null, t), null)
    assert.deepEqual(formatKeyCheck({ pending: true }, t), { tone: 'pending', text: gateway.checking })
    assert.deepEqual(formatKeyCheck({ status: 'ok' }, t), { tone: 'ok', text: gateway.keyVerifyOk })
    const wide = formatKeyCheck({ status: 'ok', warning: 'KEY_PERMISSION_WIDE', mode: '0644' }, t)
    assert.equal(wide.tone, 'warning')
    assert.equal(wide.text, gateway.keyPermissionWide.replace('{mode}', '0644'))
    for (const [status, key] of Object.entries({
      KEY_NOT_FOUND: 'errKeyNotFound',
      KEY_DIRECTORY: 'errKeyDirectory',
      KEY_PERMISSION: 'errKeyPermission',
      KEY_PASSPHRASE_REQUIRED: 'errKeyPassphraseRequired',
      KEY_PASSPHRASE_WRONG: 'errKeyPassphraseWrong',
      KEY_PARSE: 'errKeyParse',
      REMOTE_ENCRYPTED: 'errRemoteEncrypted',
      REMOTE_NOT_FOUND: 'errRemoteNotFound',
    })) {
      const line = formatKeyCheck({ status }, t)
      assert.equal(line.tone, 'error', `${name}:${status}`)
      assert.equal(line.text, gateway[key], `${name}:${status}`)
    }
    assert.equal(formatKeyCheck({ status: 'SOMETHING_NEW' }, t).text, 'SOMETHING_NEW')
  }
})

test('key verification does not require the full server form and legacy auto blocks save', () => {
  const source = readFileSync(new URL('../src/components/pages/GatewayConnectionEditor.vue', import.meta.url), 'utf8')
  const checkKey = source.slice(source.indexOf('async function checkKey'), source.indexOf('async function test'))
  assert.equal(checkKey.includes('reportValidity'), false)
  assert.match(checkKey, /CheckGatewaySSHKey\(payload\.value\)/)
  assert.match(source, /const legacyAuto = computed\(\(\) => serverKey\.value && form\.value\.keySource === 'auto'\)/)
  assert.match(source, /if \(legacyAuto\.value\) return/)
  assert.match(source, /formatKeyCheck/)
  assert.match(source, /keySourceRequired/)
})

test('gateway test and save both stop on an empty required select', () => {
  const source = readFileSync(new URL('../src/components/pages/GatewayConnectionEditor.vue', import.meta.url), 'utf8')
  assert.match(source, /reportValidity\(\) && validSelections\(\) && test\(\)/)
  assert.match(source, /if \(!validSelections\(\)\) return/)
  assert.match(source, /data-missing/)
  assert.match(source, /CheckGatewaySSHKey/)
  assert.equal(source.includes('file.name'), false)
})

test('server connection editor shows bypass host check for all auth modes and highlights test success in green', () => {
  const source = readFileSync(new URL('../src/components/pages/GatewayConnectionEditor.vue', import.meta.url), 'utf8')
  assert.match(source, /bypassHostVerification:\s*!db\.value && form\.value\.bypassHostVerification/)
  assert.match(source, /<div v-if="!db" class="form-check form-switch mt-2">[\s\S]*?id="gateway-bypass-host"/)
  assert.match(source, /const proof = ref\(''\)/)
  assert.match(source, /const testSucceeded = computed\(/)
  assert.match(source, /:class="\{'is-success': testSucceeded, 'is-error': testFailed\}"/)
  assert.match(source, /\.status-text\.is-success\s*\{\s*color:\s*var\(--lt-positive-ink\);?\s*\}/)
  assert.match(source, /\.status-text\.is-error\s*\{\s*color:\s*var\(--lt-danger-ink\);?\s*\}/)
})

test('gateway page uses an in-app delete confirmation modal instead of window.confirm', () => {
  const source = readFileSync(new URL('../src/components/pages/GatewayPage.vue', import.meta.url), 'utf8')
  assert.equal(source.includes('window.confirm'), false)
  assert.match(source, /data-testid="confirm-gateway-delete"/)
  assert.match(source, /DeleteGatewayPolicy/)
  const tunnels = readFileSync(new URL('../src/components/pages/TunnelsPage.vue', import.meta.url), 'utf8')
  assert.match(tunnels, /'remove-resource'/)
  assert.match(tunnels, /emit\('remove-resource', resource\)/)
  const app = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
  assert.match(app, /gatewayResources\.removeResource\(resource\.id\)/)
  assert.match(app, /openActionDialog\(\{\s*mode: 'confirm',\s*message: t\('app\.tunnels\.agent\.removeConfirm'/)
  assert.equal(app.includes('window.confirm'), false)
})

test('database password input allows empty password while ssh password remains required', () => {
  const source = readFileSync(new URL('../src/components/pages/GatewayConnectionEditor.vue', import.meta.url), 'utf8')
  assert.match(source, /:required="!editing && !db && form\.authType === 'password'"/)
})
