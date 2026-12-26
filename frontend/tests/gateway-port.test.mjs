import assert from 'node:assert/strict'
import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import test from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'

async function launchBrowser() {
  const chrome = process.env.SCREENSHOT_CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
  return chromium.launch({ ...(existsSync(chrome) ? { executablePath: chrome } : {}) })
}

test('gateway port follows the shared snapshot, keeps typed input and commits after save', async (t) => {
  const server = await createServer({
    root: fileURLToPath(new URL('../', import.meta.url)),
    cacheDir: 'node_modules/.vite-gateway-port-test',
    server: { host: '127.0.0.1', port: 0 },
  })
  t.after(() => server.close())
  await server.listen()
  const browser = await launchBrowser()
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1280, height: 900 } })
  page.setDefaultTimeout(8000)
  const origin = 'http://127.0.0.1:' + server.httpServer.address().port
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.goto(origin + '/tests/gateway-harness.html')
  await page.locator('#remote-tab-mcp').waitFor()
  await page.locator('#remote-tab-mcp').click()
  const portInput = page.locator('#remote-panel-mcp .remote-port input[type="number"]')
  await portInput.waitFor()

  // The first valid shared snapshot seeds a custom port instead of the old 18765 default.
  assert.equal(await portInput.inputValue(), '23456')

  // While the user is typing, a newer snapshot updates the baseline but never overwrites input.
  await portInput.fill('25555')
  await page.evaluate(() => window.__gatewayHarness.pushState({ mcp: { enabled: false, port: 23457 } }))
  await page.waitForFunction(() => window.__gatewayHarness.state.mcp.port === 23457)
  assert.equal(await portInput.inputValue(), '25555')

  // Saving MCP uses the typed port and commits it as the new baseline.
  await page.locator('#mcp-enabled').check()
  await page.waitForFunction(() => window.__gatewayHarness.state.running === true)
  assert.equal(await portInput.inputValue(), '25555')
  assert.equal(await portInput.isDisabled(), true)
  assert.match(await page.locator('#remote-panel-mcp .remote-url').innerText(), /127\.0\.0\.1:25555\/mcp/)
  const calls = await page.evaluate(() => window.__gatewayHarness.calls.configureMCP)
  assert.deepEqual(calls, [{ port: 25555, enabled: true }])

  // Once saved, the next external snapshot is allowed to refresh the input.
  await page.evaluate(() => window.__gatewayHarness.pushState({ running: false, mcp: { enabled: false, port: 25666 } }))
  await page.waitForFunction(() => document.querySelector('#remote-panel-mcp .remote-port input[type="number"]')?.value === '25666')
  assert.equal(await portInput.inputValue(), '25666')

  assert.deepEqual(errors, [])
})
