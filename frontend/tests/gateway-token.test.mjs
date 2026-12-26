import assert from 'node:assert/strict'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'
import { fileURLToPath } from 'node:url'
import { existsSync } from 'node:fs'

test('Gateway token rotation works without browser dialogs and reports the outcome', async t => {
  const root = fileURLToPath(new URL('../', import.meta.url))
  const server = await createServer({ root, cacheDir: 'node_modules/.vite-gateway-test',
    server: { host: '127.0.0.1', port: 0, open: false } })
  t.after(() => server.close())
  await server.listen()
  const chrome = process.env.SCREENSHOT_CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
  const browser = await chromium.launch({ ...(existsSync(chrome) ? { executablePath: chrome } : {}) })
  t.after(() => browser.close())
  const page = await browser.newPage()
  page.setDefaultTimeout(5000)
  const origin = 'http://127.0.0.1:' + server.httpServer.address().port
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  await page.goto(origin + '/screenshots/index.html?page=gateway&locale=zh-CN')
  await page.locator('#remote-tab-mcp').click()
  // Replace only the test bridge. No access to Wails, the system vault or the clipboard.
  await page.evaluate(() => {
    window.confirm = () => false
    window.rotations = 0
    window.runtime.ClipboardSetText = text => {
      window.copiedPrompt = text
      return true
    }
    const reads = window.go.main.App
    let running = true
    let mcpError = ''
    let mcp = { enabled: true, port: 18765 }
    window.go.main.App = {
      GetGateway: async () => ({ ...await reads.GetGateway(), running, mcpError, mcp }),
      ConfigureGatewayMCP: async settings => {
        if (settings.enabled && settings.port === 18766) throw new Error('Port in use')
        running = settings.enabled
        mcpError = ''
        mcp = settings
        return { ...await reads.GetGateway(), running, mcpError, mcp }
      },
      GetGatewayMCPJSON: async () => JSON.stringify({
        mcpServers: { 'loris-tunnel': {
          url: 'http://127.0.0.1:18765/mcp',
          headers: { Authorization: 'Bearer fixture-' + window.rotations },
        } },
      }),
      RotateGatewayMCPToken: async () => {
        window.rotations++
        if (window.rotations === 2) throw new Error('MCP credential store unavailable')
        if (window.rotations === 3) {
          running = false
          mcpError = 'MCP_RESTART_FAILED'
          throw new Error('MCP_RESTART_FAILED')
        }
      },
    }
  })
  await page.getByRole('button', { name: '提示词', exact: true }).click()
  const preview = page.locator('.remote-config-text')
  const checkPrompt = async version => {
    const text = await preview.innerText()
    assert.ok(text.includes('http://127.0.0.1:18765/mcp'))
    assert.ok(text.includes('Authorization: Bearer <TOKEN>'))
    assert.ok(!text.includes('fixture-'))
    await page.locator('.remote-config-toolbar button').click()
    await page.waitForFunction(v => window.copiedPrompt?.includes('fixture-' + v), version)
    assert.equal(await page.evaluate(() => window.copiedPrompt), text.replace('<TOKEN>', 'fixture-' + version))
  }
  await checkPrompt(0)
  const button = page.locator('[aria-controls="confirm-mcp-rotation"]')
  const confirmation = page.locator('#confirm-mcp-rotation')
  await button.click()
  await confirmation.getByText('取消').click()
  assert.equal(await page.evaluate(() => window.rotations), 0)
  for (const [i, message] of ['旧令牌已失效', '凭据保存失败', 'MCP 服务重启失败'].entries()) {
    await button.click()
    await confirmation.getByText('更新令牌', { exact: true }).click()
    await page.getByText(message, { exact: false }).waitFor()
    assert.equal(await page.evaluate(() => window.rotations), i + 1)
    if (i === 0) await checkPrompt(1)
    if (i < 2) assert.equal(await page.locator('.remote-token-input input').getAttribute('type'), 'password')
  }
  const panel = page.locator('#remote-panel-mcp')
  const port = panel.locator('.remote-port input')
  const toggle = panel.getByRole('checkbox', { name: '启用 MCP 服务' })
  const retryBtn = panel.locator('[data-testid="mcp-retry-btn"]')
  const hiddenFields = panel.locator('.remote-token-input, .remote-url, .remote-config-text')
  assert.equal(await hiddenFields.count(), 0)
  // After restart failure, user preference stays enabled=true and Retry is shown.
  assert.equal(await toggle.isChecked(), true)
  await retryBtn.waitFor()
  await port.fill('18766')
  await retryBtn.click()
  await page.getByText('Port in use').waitFor()
  assert.equal(await toggle.isChecked(), true)
  assert.equal(await hiddenFields.count(), 0)
  await port.fill('18765')
  await retryBtn.click()
  await preview.waitFor()
  assert.equal(await port.isDisabled(), true)
  assert.equal(await toggle.isChecked(), true)
  await toggle.click()
  await panel.getByText('已停止', { exact: true }).waitFor()
  assert.equal(await toggle.isChecked(), false)
  assert.equal(await hiddenFields.count(), 0)
  assert.equal(await port.isEditable(), true)
})
