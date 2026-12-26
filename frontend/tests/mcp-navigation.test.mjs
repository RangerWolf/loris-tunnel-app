import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'

const root = fileURLToPath(new URL('../', import.meta.url))
const LOCALES = ['zh-CN', 'zh-HK', 'zh-TW', 'en', 'ru']

async function withPreview(t, fn) {
  const server = await createServer({
    root,
    cacheDir: 'node_modules/.vite-mcp-nav-test',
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

test('App.vue keeps MCP as top-level navigation after Tunnels without altering internal gateway key', () => {
  const appSource = readFileSync(new URL('../src/App.vue', import.meta.url), 'utf8')
  const pagesBlock = appSource.slice(appSource.indexOf('const pages = computed('), appSource.indexOf('const modeOptions = computed('))
  const keys = [...pagesBlock.matchAll(/key:\s*'([^']+)'/g)].map(m => m[1])
  assert.deepEqual(keys, ['overview', 'providers', 'tunnels', 'gateway', 'sync', 'logs', 'config'])
  assert.match(pagesBlock, /key:\s*'gateway',\s*title:\s*t\('gateway\.title'\),\s*subtitle:\s*t\('gateway\.subtitle'\),\s*icon:\s*'bi-router'/)
  assert.match(appSource, /<GatewayPage\s+v-if="activePage === 'gateway'"/)
  assert.match(appSource, /tunnelJumperFilterId\.value = id/)
  assert.match(appSource, /function updateTunnelSearchQuery\(value\)\s*\{\s*tunnelJumperFilterId\.value = null/)
  const headerSource = readFileSync(new URL('../src/components/layout/AppTopHeader.vue', import.meta.url), 'utf8')
  assert.doesNotMatch(headerSource, /GATEWAY_BETA_HINTS|网关|閘道|шлюз/i)
})

test('all five locales define MCP navigation, summary, policy warning and updated guidance with valid placeholders', () => {
  const required = [
    ['gateway', 'title'],
    ['gateway', 'subtitle'],
    ['gateway', 'betaHint'],
    ['gateway', 'mcp'],
    ['gateway', 'policies'],
    ['gateway', 'agentAccess'],
    ['gateway', 'mcpAccessHint'],
    ['gateway', 'mcpAccessSummary'],
    ['gateway', 'mcpAccessEmpty'],
    ['gateway', 'mcpPolicyWarning'],
    ['gateway', 'mcpAccessSummarySlots'],
    ['gateway', 'guide', 'button'],
    ['gateway', 'guide', 'title'],
    ['gateway', 'setupPrompt'],
    ['app', 'modals', 'tunnel', 'agentNoPolicies'],
    ['app', 'providers', 'resources', 'agentAllowedTitle'],
    ['app', 'providers', 'resources', 'agentAllowedEmpty'],
    ['app', 'sidebar', 'trafficSshOnly'],
  ]
  const stalePattern = /网关|網關|閘道|Gateway|Шлюз|шлюз/
  for (const lang of LOCALES) {
    const data = JSON.parse(readFileSync(new URL(`../src/locales/${lang}.json`, import.meta.url), 'utf8'))
    for (const path of required) {
      let current = data
      for (const key of path) current = current?.[key]
      assert.equal(typeof current, 'string', `${lang}: missing ${path.join('.')}`)
      assert.ok(current.trim().length > 0, `${lang}: empty ${path.join('.')}`)
    }
    assert.equal(data.gateway.title, 'MCP', `${lang}: gateway.title must be MCP`)
    for (const key of ['subtitle', 'betaHint', 'mcp', 'mcpAccessHint', 'mcpAccessSummary', 'mcpAccessEmpty', 'mcpPolicyWarning']) {
      assert.doesNotMatch(data.gateway[key], stalePattern, `${lang}: gateway.${key} should not mention stale Gateway label`)
    }
    assert.doesNotMatch(data.app.modals.tunnel.agentNoPolicies, stalePattern, `${lang}: agentNoPolicies should point to MCP`)
    assert.doesNotMatch(data.app.providers.resources.agentAllowedTitle, stalePattern, `${lang}: agentAllowedTitle`)
    assert.doesNotMatch(data.app.providers.resources.agentAllowedEmpty, stalePattern, `${lang}: agentAllowedEmpty`)
    assert.doesNotMatch(data.app.sidebar.trafficSshOnly, stalePattern, `${lang}: trafficSshOnly`)

    for (const placeholder of ['{total}', '{ssh}', '{database}']) {
      assert.ok(data.gateway.mcpAccessSummary.includes(placeholder), `${lang}: mcpAccessSummary missing ${placeholder}`)
      assert.ok(data.app.providers.resources.agentAllowedTitle.includes(placeholder), `${lang}: agentAllowedTitle missing ${placeholder}`)
    }
    for (const placeholder of ['{url}', '{authorization}']) {
      assert.ok(data.gateway.setupPrompt.includes(placeholder), `${lang}: setupPrompt missing ${placeholder}`)
    }
  }
})

test('MCP navigation defaults to Service tab, supports keyboard/re-entry, auth summary, dark mode and 1024x768 layout', async (t) => {
  await withPreview(t, async ({ browser, origin }) => {
    const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
    page.setDefaultTimeout(6000)
    const errors = []
    page.on('pageerror', err => errors.push(err.message))
    await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())

    // NAV-01 & NAV-02: first render assertions BEFORE clicking any tab.
    await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN`)
    await page.locator('html[data-screenshot-ready="true"]').waitFor()
    await page.locator('#remote-panel-mcp').waitFor()

    assert.equal((await page.locator('.page-title').innerText()).trim(), 'MCP')
    assert.equal(await page.locator('.page-title-beta').count(), 1)
    assert.match(await page.locator('.page-title-beta-tooltip').innerText(), /MCP/)
    assert.doesNotMatch(await page.locator('.page-title-beta-tooltip').innerText(), /网关/)

    const navLabels = await page.locator('.nav-list .nav-item-btn').evaluateAll(btns => btns.map(b => b.getAttribute('aria-label')))
    assert.deepEqual(navLabels, ['概览', '服务商', '隧道', 'MCP', '同步', '日志', '设置'])
    assert.equal(await page.locator('.nav-list .nav-beta-tag').count(), 0)

    const tabs = page.locator('.provider-tabs [role="tab"]')
    assert.deepEqual(await tabs.evaluateAll(els => els.map(el => el.id)), ['remote-tab-mcp', 'remote-tab-permissions', 'remote-tab-policies'])
    assert.deepEqual(await tabs.evaluateAll(els => els.map(el => el.textContent.trim())), ['服务配置', '工具权限', '安全策略'])
    assert.equal(await page.locator('#remote-tab-mcp').getAttribute('aria-selected'), 'true')
    assert.equal(await page.locator('#remote-tab-permissions').getAttribute('aria-selected'), 'false')
    assert.equal(await page.locator('#remote-tab-policies').getAttribute('aria-selected'), 'false')
    assert.equal(await page.locator('#remote-panel-mcp').isVisible(), true)
    assert.equal(await page.locator('#remote-panel-permissions').count(), 0)
    assert.equal(await page.locator('#remote-panel-policies').count(), 0)

    // RES-02 & SVC-02: authorization summary with clickable category links and single Calling Guide button.
    const summaryText = await page.getByTestId('mcp-access-summary').innerText()
    assert.match(summaryText, /已授权连接 4（服务器 3，数据库 1）/)
    assert.match(summaryText, /在「隧道」的 Agent 列管理连接授权。/)
    assert.equal(await page.getByTestId('summary-ssh-btn').count(), 1)
    assert.equal(await page.getByTestId('summary-database-btn').count(), 1)
    assert.equal(await page.getByTestId('mcp-guide-trigger').count(), 1)
    assert.equal(await page.locator('[role="tablist"] [data-testid="mcp-guide-trigger"]').count(), 0)
    const calls = await page.evaluate(() => window.__screenshotFixtureCalls)
    assert.ok(!calls.includes('GetGatewayMCPJSON'), 'Initial render must not fetch token JSON')

    // Click SSH count link in Service summary -> opens AllowedResourcesModal and restores focus on close.
    await page.getByTestId('summary-ssh-btn').click()
    const modal = page.locator('.allowed-resources-dialog')
    await modal.waitFor()
    assert.match(await modal.locator('.dialog-title').innerText(), /已授权的 SSH 连接/)
    assert.equal(await modal.locator('.allowed-resource-item').count(), 3)
    await modal.getByRole('button', { name: '关闭', exact: true }).last().click()
    await modal.waitFor({ state: 'hidden' })
    assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')), 'summary-ssh-btn')

    // NAV-03: keyboard navigation (End, Home, ArrowRight, ArrowLeft) and re-entry resets to Service.
    await page.locator('#remote-tab-mcp').focus()
    await page.keyboard.press('End')
    assert.equal(await page.locator('#remote-tab-policies').getAttribute('aria-selected'), 'true')
    assert.equal(await page.locator('#remote-panel-policies').isVisible(), true)
    await page.keyboard.press('Home')
    assert.equal(await page.locator('#remote-tab-mcp').getAttribute('aria-selected'), 'true')
    await page.keyboard.press('ArrowRight')
    assert.equal(await page.locator('#remote-tab-permissions').getAttribute('aria-selected'), 'true')
    assert.equal(await page.locator('#remote-panel-permissions').isVisible(), true)
    await page.keyboard.press('ArrowRight')
    assert.equal(await page.locator('#remote-tab-policies').getAttribute('aria-selected'), 'true')

    // Leave to Tunnels and return to MCP -> resets to default Service tab.
    await page.locator('.nav-list .nav-item-btn[aria-label="隧道"]').click()
    await page.locator('.page-title').getByText('隧道', { exact: true }).waitFor()
    assert.equal(await page.locator('.page-title-beta').count(), 0)
    await page.locator('.nav-list .nav-item-btn[aria-label="MCP"]').click()
    await page.locator('#remote-panel-mcp').waitFor()
    assert.equal(await page.locator('#remote-tab-mcp').getAttribute('aria-selected'), 'true')

    // UI-01: no horizontal overflow at 1024x768 in light and dark themes.
    for (const theme of ['light', 'dark']) {
      await page.evaluate(value => { document.documentElement.dataset.theme = value }, theme)
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
      assert.equal(overflow, false, `No horizontal overflow in ${theme} theme at 1024x768`)
    }

    // SVC-01: initial stopped state with 0 resources still shows single Calling Guide button and no empty detail links.
    await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN&scenario=initial`)
    await page.locator('#remote-panel-mcp').waitFor()
    assert.equal(await page.locator('#remote-panel-mcp .remote-mcp-card').count(), 1)
    assert.equal(await page.getByTestId('mcp-guide-trigger').count(), 1)
    assert.equal(await page.getByTestId('summary-ssh-btn').count(), 0)
    assert.equal(await page.getByTestId('summary-database-btn').count(), 0)
    assert.match(await page.getByTestId('mcp-access-summary').innerText(), /尚未授权连接/)

    // POL-03: defaults-init-failed shows compact warning on default MCP tab linking to Security Policies.
    await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN&scenario=defaults-init-failed`)
    await page.locator('#remote-panel-mcp').waitFor()
    const warning = page.locator('#remote-panel-mcp .mcp-policy-warning')
    await warning.waitFor()
    assert.match(await warning.innerText(), /默认策略加载失败/)
    await warning.getByRole('button', { name: '安全策略', exact: true }).click()
    await page.locator('#remote-panel-policies').waitFor()
    await page.locator('#remote-panel-policies').getByRole('button', { name: '重试', exact: true }).waitFor()

    // I18N-01: verify zh-TW, en, ru render without falling back to wrong language.
    for (const [loc, expectedTab] of [['zh-TW', '服務設定'], ['en', 'Service'], ['ru', 'Сервер']]) {
      await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=${loc}`)
      await page.locator('#remote-panel-mcp').waitFor()
      assert.equal(await page.locator('html').getAttribute('lang'), loc)
      assert.equal((await page.locator('.page-title').innerText()).trim(), 'MCP')
      assert.equal((await page.locator('#remote-tab-mcp').innerText()).trim(), expectedTab)
    }

    assert.deepEqual(errors, [])
  })
})

test('MCP token reveal race, invalid config copy, port bounds, and load/refresh errors behave safely', async (t) => {
  await withPreview(t, async ({ browser, origin }) => {
    const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
    page.setDefaultTimeout(6000)
    await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN`)
    await page.locator('#remote-panel-mcp').waitFor()

    // SEC-01: delayed reveal invalidated by switching tabs and returning before resolve.
    await page.evaluate(() => {
      window.__clipboardWrites = []
      window.__configureCalls = []
      window.__resolveToken = null
      window.runtime.ClipboardSetText = text => {
        window.__clipboardWrites.push(text)
        return true
      }
      const reads = window.go.main.App
      window.go.main.App = {
        GetGateway: reads.GetGateway,
        GetGatewayMCPJSON: () => new Promise(resolve => { window.__resolveToken = resolve }),
        ConfigureGatewayMCP: async settings => {
          window.__configureCalls.push(settings)
          return { ...await reads.GetGateway(), running: settings.enabled, mcp: settings }
        },
      }
    })

    const tokenInput = page.locator('.remote-token-input input')
    const showBtn = page.locator('.remote-token-actions button').first()
    await showBtn.click()
    await page.locator('#remote-tab-policies').click()
    await page.locator('#remote-tab-mcp').click()
    await page.evaluate(() => {
      window.__resolveToken(JSON.stringify({
        mcpServers: { 'loris-tunnel': { type: 'http', url: 'http://127.0.0.1:18765/mcp', headers: { Authorization: 'Bearer late-secret-token' } } },
      }))
    })
    await page.waitForTimeout(50)
    assert.equal(await tokenInput.getAttribute('type'), 'password')
    assert.doesNotMatch(await tokenInput.inputValue(), /late-secret-token/)

    // SEC-02: invalid JSON does not write to clipboard and does not leak raw payload.
    await page.evaluate(() => {
      window.go.main.App.GetGatewayMCPJSON = async () => 'NOT-JSON-SECRET-PAYLOAD'
    })
    await page.locator('.remote-config-toolbar button').click()
    await page.locator('.gateway-error-banner').waitFor()
    assert.deepEqual(await page.evaluate(() => window.__clipboardWrites), [])
    assert.doesNotMatch(await page.locator('.gateway-error-banner').innerText(), /NOT-JSON-SECRET-PAYLOAD/)

    // SVC-03: invalid ports (empty, decimal, 1023, 65536) do not call ConfigureGatewayMCP; 1024 and 65535 do.
    const toggle = page.locator('#mcp-enabled')
    await toggle.click() // stop service first
    await page.locator('#remote-panel-mcp .mcp-status').getByText('已停止', { exact: true }).waitFor()
    await page.evaluate(() => { window.__configureCalls = [] })
    const portInput = page.locator('.remote-port input')
    for (const invalid of ['', '1023', '65536', '18765.5']) {
      await portInput.fill(invalid)
      await toggle.click()
    }
    assert.deepEqual(await page.evaluate(() => window.__configureCalls), [])
    await portInput.fill('1024')
    await toggle.click()
    await page.locator('#remote-panel-mcp .mcp-status').getByText('运行中', { exact: true }).waitFor()
    await toggle.click()
    await page.locator('#remote-panel-mcp .mcp-status').getByText('已停止', { exact: true }).waitFor()
    await portInput.fill('65535')
    await toggle.click()
    await page.locator('#remote-panel-mcp .mcp-status').getByText('运行中', { exact: true }).waitFor()
    assert.deepEqual(
      await page.evaluate(() => window.__configureCalls.map(c => c.port)),
      [1024, 1024, 65535],
    )
  })
})

test('MCP loading state, initial load failure, and refresh failure hide stale counts safely', async (t) => {
  await withPreview(t, async ({ browser, origin }) => {
    const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
    page.setDefaultTimeout(6000)
    await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())

    // Intercept window.go assignment synchronously before installPreviewBridge() runs.
    await page.addInitScript(() => {
      let currentGo
      window.__getGatewayAttempts = 0
      window.__releaseFirstLoad = null
      Object.defineProperty(window, 'go', {
        configurable: true,
        get() { return currentGo },
        set(val) {
          if (val?.main?.App) {
            const rawApp = val.main.App
            val.main.App = new Proxy(rawApp, {
              get(target, prop) {
                if (prop === 'GetGateway') {
                  return async (...args) => {
                    window.__getGatewayAttempts++
                    if (window.__getGatewayAttempts === 1) {
                      await new Promise(resolve => { window.__releaseFirstLoad = resolve })
                      throw new Error('initial load failed')
                    }
                    return target.GetGateway(...args)
                  }
                }
                return target[prop]
              },
            })
          }
          currentGo = val
        },
      })
    })

    await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN`)
    // While initial GetGateway() is pending, show loading state instead of blank page or 0/stopped.
    const loading = page.locator('.gateway-loading-state')
    await loading.waitFor()
    assert.match(await loading.innerText(), /正在加载/)
    assert.equal(await page.locator('#remote-panel-mcp').count(), 0)

    // Release first load to reject -> initial error banner has Retry and NO dismiss button.
    await page.evaluate(() => window.__releaseFirstLoad?.())
    const errorBanner = page.locator('.gateway-error-banner')
    await errorBanner.waitFor()
    assert.match(await errorBanner.innerText(), /initial load failed/)
    assert.equal(await errorBanner.locator('.tunnel-error-copy-btn').count(), 0)
    assert.equal(await page.locator('#remote-panel-mcp').count(), 0)

    // Retry succeeds and loads the real snapshot (attempt 2).
    await errorBanner.getByRole('button', { name: '重试', exact: true }).click()
    await page.locator('#remote-panel-mcp').waitFor()
    assert.match(await page.getByTestId('mcp-access-summary').innerText(), /已授权连接 4（服务器 3，数据库 1）/)

    // Now test refresh failure with cached state via gateway-harness.html.
    const harnessPage = await browser.newPage({ viewport: { width: 1024, height: 768 } })
    harnessPage.setDefaultTimeout(6000)
    await harnessPage.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
    await harnessPage.goto(`${origin}/tests/gateway-harness.html`)
    await harnessPage.locator('#remote-panel-mcp').waitFor()
    await harnessPage.evaluate(() => {
      window.__gatewayHarness.pushState({
        resources: [
          { id: 'r1', type: 'ssh', enabled: true, verified: true, problem: '' },
          { id: 'r2', type: 'mysql', enabled: true, verified: true, problem: '' },
        ],
      })
    })
    assert.match(await harnessPage.getByTestId('mcp-access-summary').innerText(), /已授权连接 2（服务器 1，数据库 1）/)

    // Trigger refresh failure -> must show unknown-state banner and hide stale count (2).
    await harnessPage.evaluate(async () => {
      window.__origGetGateway = window.go.main.App.GetGateway
      window.go.main.App.GetGateway = async () => { throw new Error('refresh failed') }
      await window.__gatewayHarness.gateway.refresh()
    })
    const refreshBanner = harnessPage.locator('.gateway-error-banner')
    await refreshBanner.waitFor()
    assert.match(await refreshBanner.innerText(), /状态未知/)
    const unknownSummary = await harnessPage.getByTestId('mcp-access-summary').innerText()
    assert.match(unknownSummary, /状态未知/)
    assert.doesNotMatch(unknownSummary, /已授权连接 2/)
    assert.doesNotMatch(unknownSummary, /尚未授权连接/)

    // Restore GetGateway and click Retry -> recovers real summary count.
    await harnessPage.evaluate(() => {
      window.go.main.App.GetGateway = window.__origGetGateway
    })
    await refreshBanner.getByRole('button', { name: '重试', exact: true }).click()
    await refreshBanner.waitFor({ state: 'hidden' })
    assert.match(await harnessPage.getByTestId('mcp-access-summary').innerText(), /已授权连接 2（服务器 1，数据库 1）/)
  })
})
