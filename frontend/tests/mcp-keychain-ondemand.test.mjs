import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'
import {
  countVerificationPendingAllowedResources,
  isAgentAllowed,
  isAgentVerificationPending,
  resourceAgentState,
  summarizeAllowedResources,
} from '../src/utils/gateway-resources.js'

const root = fileURLToPath(new URL('../', import.meta.url))
const LOCALES = ['zh-CN', 'zh-HK', 'zh-TW', 'en', 'ru']

async function withHarness(t, fn) {
  const server = await createServer({
    root,
    cacheDir: 'node_modules/.vite-mcp-keychain-test',
    server: { host: '127.0.0.1', port: 0, open: false },
  })
  t.after(() => server.close())
  await server.listen()
  const chrome = process.env.SCREENSHOT_CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
  const browser = await chromium.launch({ ...(existsSync(chrome) ? { executablePath: chrome } : {}) })
  t.after(() => browser.close())
  const origin = 'http://127.0.0.1:' + server.httpServer.address().port
  return fn({ browser, origin })
}

test('all five locales define MCP startup, Keychain recovery, and pending keys', () => {
  const required = [
    ['gateway', 'mcpStoppedHint'],
    ['gateway', 'mcpStoppedHintMac'],
    ['gateway', 'mcpStarting'],
    ['gateway', 'mcpNotStarted'],
    ['gateway', 'mcpVerificationPendingHint'],
    ['gateway', 'mcpErrVaultDenied'],
    ['gateway', 'mcpErrVaultUnavailable'],
    ['gateway', 'mcpErrPortInUse'],
    ['gateway', 'mcpErrStartFailed'],
    ['gateway', 'mcpErrListenerStopped'],
    ['gateway', 'mcpErrSaveFailed'],
    ['gateway', 'toolPermissions', 'viewTunnelsPendingHint'],
  ]
  for (const locale of LOCALES) {
    const data = JSON.parse(readFileSync(new URL(`../src/locales/${locale}.json`, import.meta.url), 'utf8'))
    for (const path of required) {
      let cur = data
      for (const seg of path) cur = cur?.[seg]
      assert.equal(typeof cur, 'string', `${locale}: missing ${path.join('.')}`)
      assert.ok(cur.trim().length > 0, `${locale}: empty ${path.join('.')}`)
      assert.doesNotMatch(cur, /\{\}/, `${locale}: empty placeholder in ${path.join('.')}`)
    }
  }
})

test('verificationPending preserves saved authorization without misreporting unverified', () => {
  const pendingAllowed = { id: 'r1', type: 'ssh', enabled: true, verified: false, verificationPending: true, problem: '' }
  const pendingDenied = { id: 'r2', type: 'mysql', enabled: false, verified: false, verificationPending: true, problem: '' }
  const trulyUnverified = { id: 'r3', type: 'ssh', enabled: false, verified: false, verificationPending: false, problem: 'connection verification required' }

  assert.equal(isAgentVerificationPending(pendingAllowed), true)
  assert.equal(isAgentAllowed(pendingAllowed), true)
  assert.equal(resourceAgentState(pendingAllowed), 'allowed')

  assert.equal(isAgentAllowed(pendingDenied), false)
  assert.equal(resourceAgentState(pendingDenied), 'denied')

  assert.equal(isAgentAllowed(trulyUnverified), false)
  assert.equal(resourceAgentState(trulyUnverified), 'unverified')

  const summary = summarizeAllowedResources([pendingAllowed, pendingDenied, trulyUnverified])
  assert.deepEqual(summary, { total: 1, ssh: 1, database: 0 })
  assert.equal(countVerificationPendingAllowedResources([pendingAllowed, pendingDenied, trulyUnverified]), 1)
})

test('A12: recovery failure keeps switch ON, shows Retry & allows turning OFF directly', async (t) => {
  await withHarness(t, async ({ browser, origin }) => {
    const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
    await page.goto(`${origin}/tests/gateway-harness.html`)
    await page.waitForSelector('#mcp-enabled')

    // Push recovery-failed state: enabled=true, running=false, mcpError=VAULT_DENIED,
    // plus one verificationPending resource and viewTunnelsDefaultPending=true.
    await page.evaluate(() => {
      window.__gatewayHarness.pushState({
        running: false,
        mcpStarting: false,
        mcpError: 'VAULT_DENIED',
        viewTunnelsDefaultPending: true,
        mcp: { enabled: true, port: 23456 },
        resources: [
          {
            id: 'r-pending',
            name: 'prod-ssh',
            type: 'ssh',
            targetMode: 'direct',
            targetHost: '10.0.0.5',
            targetPort: 22,
            policyId: 'ssh-readonly',
            enabled: true,
            verified: false,
            verificationPending: true,
            problem: '',
          },
        ],
      })
    })

    // Switch reflects user preference (enabled=true) even when running=false.
    assert.equal(await page.locator('#mcp-enabled').isChecked(), true)
    assert.match(await page.locator('.mcp-status').innerText(), /未启动/)
    assert.equal(await page.locator('[data-testid="mcp-recovery-banner"]').isVisible(), true)
    assert.match(await page.locator('[data-testid="mcp-recovery-banner"]').innerText(), /未获准访问本地凭据/)
    // Port input stays editable when recovery failed.
    assert.equal(await page.locator('.remote-port input').isDisabled(), false)
    // Pending verification hint is visible and saved summary preserves count.
    assert.equal(await page.locator('[data-testid="mcp-verification-pending-hint"]').isVisible(), true)
    assert.match(await page.locator('[data-testid="mcp-access-summary"]').innerText(), /已授权连接 1/)

    // Clicking Retry invokes ConfigureGatewayMCP({ enabled: true, port: 23456 }).
    await page.click('[data-testid="mcp-retry-btn"]')
    let calls = await page.evaluate(() => window.__gatewayHarness.calls.configureMCP)
    assert.deepEqual(calls.at(-1), { port: 23456, enabled: true })

    // Simulate recovery failed again, then toggle switch OFF directly without unlocking.
    await page.evaluate(() => {
      window.__gatewayHarness.pushState({
        running: false,
        mcpStarting: false,
        mcpError: 'VAULT_DENIED',
        mcp: { enabled: true, port: 23456 },
      })
    })
    await page.click('#mcp-enabled')
    calls = await page.evaluate(() => window.__gatewayHarness.calls.configureMCP)
    assert.deepEqual(calls.at(-1), { port: 23456, enabled: false })
    assert.equal(await page.locator('#mcp-enabled').isChecked(), false)
    assert.equal(await page.locator('[data-testid="mcp-recovery-banner"]').count(), 0)

    // Tool permissions tab shows viewTunnels pending hint.
    await page.click('#remote-tab-permissions')
    assert.match(
      await page.locator('#mcp-perm-desc-viewTunnels').innerText(),
      /首次启用时将根据已有令牌确认默认权限/,
    )
  })
})
