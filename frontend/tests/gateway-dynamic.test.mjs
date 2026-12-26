import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import test from 'node:test'
import { formatGatewayDiagnostic, formatKeyCheck } from '../src/utils/gateway-error.js'

const locales = ['zh-CN', 'zh-TW', 'zh-HK', 'en', 'ru'].map(name => ({
  name,
  gateway: JSON.parse(readFileSync(new URL(`../src/locales/${name}.json`, import.meta.url), 'utf8')).gateway,
}))

const requiredKeys = [
  'targetMode',
  'targetFixed',
  'targetDynamic',
  'dynamicTargetHint',
  'allowedTargets',
  'targetScopeWhitelist',
  'targetScopeAny',
  'targetWhitelist',
  'targetWhitelistPlaceholder',
  'targetWhitelistHint',
  'targetAnyWarning',
  'targetAnyConfirm',
  'defaultPort',
  'defaultUser',
  'dynamicServer',
  'testTarget',
  'testTargetPlaceholder',
  'testTargetHint',
  'testTargetRequired',
  'startTest',
  'testingConnection',
  'savedDynamic',
  'errTargetHostRequired',
  'errTargetHostNotAllowed',
  'errInvalidTargetHost',
  'errTargetNotAllowed',
  'errAnyTargetConfirmation',
  'errDynamicPasswordUnsupported',
  'errInvalidTargetScope',
  'errInvalidTargetMode',
]

function translate(gateway) {
  return (key, params = {}) => {
    const name = key.replace(/^gateway\./, '')
    let text = gateway[name]
    assert.equal(typeof text, 'string', key)
    for (const [token, value] of Object.entries(params)) text = text.replaceAll(`{${token}}`, value)
    return text
  }
}

test('all five locales define the dynamic target strings and MCP guidance', () => {
  for (const { name, gateway } of locales) {
    for (const key of requiredKeys) {
      assert.equal(typeof gateway[key], 'string', `${name}.gateway.${key}`)
      assert.ok(gateway[key].trim().length > 0, `${name}.gateway.${key} must not be empty`)
    }
    assert.match(gateway.guide.tasks.ssh_exec.summary, /dynamic|動態|динамическ|动态/i, name)
    assert.match(gateway.guide.tasks.ssh_exec.steps.get_resource, /target_host/i, name)
    assert.match(gateway.prompt, /target_host/, name)
    assert.match(gateway.setupPrompt, /target_host/, name)
  }
})

test('dynamic target diagnostics map to localized messages in every locale', () => {
  const codes = {
    TARGET_HOST_REQUIRED: 'errTargetHostRequired',
    TARGET_HOST_NOT_ALLOWED: 'errTargetHostNotAllowed',
    INVALID_TARGET_HOST: 'errInvalidTargetHost',
    TARGET_NOT_ALLOWED: 'errTargetNotAllowed',
    ANY_TARGET_CONFIRMATION_REQUIRED: 'errAnyTargetConfirmation',
    DYNAMIC_PASSWORD_UNSUPPORTED: 'errDynamicPasswordUnsupported',
    INVALID_TARGET_SCOPE: 'errInvalidTargetScope',
    INVALID_TARGET_MODE: 'errInvalidTargetMode',
    HOST_KEY_CHANGED: 'errHostKeyChanged',
  }
  for (const { name, gateway } of locales) {
    const t = translate(gateway)
    for (const [code, key] of Object.entries(codes)) {
      const diagnostic = formatGatewayDiagnostic(`GW:target:${code}`, t)
      assert.ok(diagnostic, `${name}:${code}`)
      assert.equal(diagnostic.summary, `${gateway.placeTarget} · ${gateway[key]}`, `${name}:${code}`)
      assert.equal(formatKeyCheck({ status: code }, t).text, gateway[key], `${name}:${code}`)
    }
  }
})

test('connection editor supports target mode, access scope, confirmation, and temporary target testing', () => {
  const source = readFileSync(new URL('../src/components/pages/GatewayConnectionEditor.vue', import.meta.url), 'utf8')
  assert.match(source, /const dynamicTarget = computed\(\(\) => !db\.value && direct\.value && form\.value\.sshTargetMode === 'dynamic'\)/)
  assert.match(source, /data-testid="gateway-target-fixed"/)
  assert.match(source, /data-testid="gateway-target-dynamic"/)
  assert.match(source, /data-testid="gateway-target-scope"/)
  assert.match(source, /id="gateway-target-cidrs"/)
  assert.match(source, /id="gateway-any-target-confirm"/)
  assert.match(source, /sshTargetCidrsText\.split\(\/\[\\n,\]\/\)/)
  assert.match(source, /anyTargetConfirmed: form\.value\.sshTargetScope === 'any' && !!form\.value\.anyTargetConfirmed/)
  assert.match(source, /TestGatewayConnectionDraft\(\{ \.\.\.payload\.value, \.\.\.extra \}\)/)
  assert.match(source, /testTargetHost: host/)
  assert.match(source, /data-testid="gateway-start-test"/)
  assert.match(source, /if \(!validTargetSettings\(\)\) return/)
  // Dynamic connections share port, username, and authentication; password auth is not offered.
  assert.match(source, /if \(!dynamicTarget\.value\) options\.unshift\(\{ value: 'password'/)
  assert.match(source, /tr\(dynamicTarget \? 'defaultPort' : 'port'\)/)
  assert.match(source, /tr\(dynamicTarget \? 'defaultUser' : 'serverUser'\)/)
  assert.equal(/gradient\s*\(/i.test(source), false)
})

test('connection list allows dynamic connections without a forced test', () => {
  const helpers = readFileSync(new URL('../src/utils/gateway-resources.js', import.meta.url), 'utf8')
  assert.match(helpers, /export function isDynamicResource\(resource\) \{\s*return resource\?\.type === 'ssh' && resource\?\.sshTargetMode === 'dynamic'/)
  const composable = readFileSync(new URL('../src/composables/useGatewayResources.js', import.meta.url), 'utf8')
  assert.match(composable, /if \(enabled && !row\.verified && !isDynamicResource\(row\)\)/)
  const tunnels = readFileSync(new URL('../src/components/pages/TunnelsPage.vue', import.meta.url), 'utf8')
  assert.match(tunnels, /targetDynamic/)
  assert.match(tunnels, /resourceTargetSummary|agentTargetText|targetSummary/)
  const page = readFileSync(new URL('../src/components/pages/GatewayPage.vue', import.meta.url), 'utf8')
  assert.match(page, /TARGET_HOST_REQUIRED: 'errTargetHostRequired'/)
  assert.match(page, /ANY_TARGET_CONFIRMATION_REQUIRED: 'errAnyTargetConfirmation'/)
  assert.equal(/gradient\s*\(/i.test(page + helpers + composable + tunnels), false)
})
