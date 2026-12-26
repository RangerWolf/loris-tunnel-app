import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'

const root = fileURLToPath(new URL('../', import.meta.url))
const LOCALES = ['zh-CN', 'zh-HK', 'zh-TW', 'en', 'ru']

async function withServer(t, fn) {
  const server = await createServer({
    root,
    cacheDir: 'node_modules/.vite-mcp-perm-test',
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

test('all five locales define complete toolPermissions and updated help capability strings', () => {
  const permKeys = [
    'banner', 'stoppedHint', 'savedRefreshFailed', 'unavailable', 'stateUnknown',
    'remoteAuthNote', 'confirmTitle', 'confirmBody',
    'confirmScopeNote', 'confirmAction', 'modalTitleSsh', 'modalTitleDatabase',
    'modalEmpty', 'serviceRemotePartial', 'serviceRemoteAllDisabled',
  ]
  const itemKeys = ['viewTunnels', 'runTunnels', 'editTunnels', 'viewProviders', 'manageJumpers', 'ssh', 'database']
  for (const lang of LOCALES) {
    const data = JSON.parse(readFileSync(new URL(`../src/locales/${lang}.json`, import.meta.url), 'utf8'))
    assert.ok(data.gateway.permissions?.trim(), `${lang}: gateway.permissions`)
    const tp = data.gateway.toolPermissions
    assert.ok(tp, `${lang}: gateway.toolPermissions missing`)
    for (const k of permKeys) {
      assert.ok(typeof tp[k] === 'string' && tp[k].trim().length > 0, `${lang}: toolPermissions.${k}`)
    }
    for (const g of ['tunnels', 'providers', 'remote']) {
      assert.ok(tp.groups?.[g]?.trim(), `${lang}: toolPermissions.groups.${g}`)
    }
    for (const item of itemKeys) {
      assert.ok(tp.items?.[item]?.title?.trim(), `${lang}: toolPermissions.items.${item}.title`)
      assert.ok(tp.items?.[item]?.desc?.trim(), `${lang}: toolPermissions.items.${item}.desc`)
    }
    assert.ok(tp.serviceRemotePartial.includes('{total}') && tp.serviceRemotePartial.includes('{visible}'), `${lang}: serviceRemotePartial placeholders`)
    assert.ok(tp.serviceRemoteAllDisabled.includes('{total}'), `${lang}: serviceRemoteAllDisabled placeholder`)
    assert.ok(data.gateway.guide?.button?.trim(), `${lang}: gateway.guide.button`)
    assert.ok(data.gateway.guide?.copyButton?.trim(), `${lang}: gateway.guide.copyButton`)
  }
})

test('Tool Permissions tab enforces write confirmation, syncs remote visibility, opens category modal, and handles errors', async (t) => {
  await withServer(t, async ({ browser, origin }) => {
    const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
    page.setDefaultTimeout(6000)
    const errors = []
    page.on('pageerror', err => errors.push(err.message))
    await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())

    await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN`)
    await page.locator('#remote-panel-mcp').waitFor()

    // Install isolated write bridge for permission toggles and resource revocation.
    await page.evaluate(async () => {
      window.__permState = await window.go.main.App.GetGateway()
      window.__permCalls = []
      window.__permFailMode = ''
      window.go.main.App = {
        GetGateway: async () => structuredClone(window.__permState),
        SetGatewayToolPermission: async (key, enabled) => {
          window.__permCalls.push({ key, enabled })
          if (window.__permFailMode === 'save') throw new Error('disk write failed')
          if (window.__permFailMode === 'refresh') throw new Error('SAVED_REFRESH_FAILED')
          window.__permState = {
            ...window.__permState,
            toolPermissions: { ...window.__permState.toolPermissions, [key]: Boolean(enabled) },
          }
          return structuredClone(window.__permState)
        },
        EnableGatewayResource: async (id, enabled) => {
          window.__permState = {
            ...window.__permState,
            resources: window.__permState.resources.map(r => r.id === id ? { ...r, enabled: Boolean(enabled) } : r),
          }
          return structuredClone(window.__permState)
        },
      }
    })

    // U01: Switch to Tool Permissions tab -> 3 groups, 7 rows, NO per-row count buttons or disabled tags.
    await page.locator('#remote-tab-permissions').click()
    const panel = page.locator('#remote-panel-permissions')
    await panel.waitFor()
    assert.equal(await panel.locator('[data-permission-group]').count(), 3)
    assert.equal(await panel.locator('[data-permission-key]').count(), 7)
    assert.equal(await panel.locator('[data-testid^="perm-count-"]').count(), 0)
    assert.equal(await panel.locator('.mcp-perm-disabled-tag').count(), 0)
    assert.equal(await panel.locator('#mcp-perm-viewTunnels').isChecked(), true)
    assert.equal(await panel.locator('#mcp-perm-runTunnels').isChecked(), false)

    // U02 & P2 #5: Enabling write permission (runTunnels) opens native modal dialog;
    // Escape closes it and restores focus; Tab stays inside dialog without toggling background switches.
    await panel.locator('#mcp-perm-runTunnels').click()
    const confirmDialog = page.locator('dialog.mcp-perm-confirm-dialog')
    await confirmDialog.waitFor()
    await page.keyboard.press('Tab')
    const focusInside = await page.evaluate(() => Boolean(document.activeElement?.closest('dialog.mcp-perm-confirm-dialog')))
    assert.equal(focusInside, true, 'Tab focus must stay inside permission confirmation dialog')
    await page.keyboard.press('Escape')
    await confirmDialog.waitFor({ state: 'hidden' })
    assert.equal(await page.evaluate(() => document.activeElement?.id), 'mcp-perm-runTunnels')
    assert.deepEqual(await page.evaluate(() => window.__permCalls), [])
    assert.equal(await panel.locator('#mcp-perm-runTunnels').isChecked(), false)

    await panel.locator('#mcp-perm-runTunnels').click()
    await confirmDialog.waitFor()
    await confirmDialog.getByTestId('confirm-enable-permission').click()
    await confirmDialog.waitFor({ state: 'hidden' })
    assert.deepEqual(await page.evaluate(() => window.__permCalls), [{ key: 'runTunnels', enabled: true }])
    assert.equal(await panel.locator('#mcp-perm-runTunnels').isChecked(), true)

    // Disabling saves immediately without confirmation.
    await panel.locator('#mcp-perm-runTunnels').click()
    assert.equal(await panel.locator('#mcp-perm-runTunnels').isChecked(), false)

    // U03: Disabling SSH keeps permission row clean (no count/tag) and Service page reports partial visibility (1 of 4).
    await panel.locator('#mcp-perm-ssh').click()
    assert.equal(await panel.locator('#mcp-perm-ssh').isChecked(), false)
    assert.equal(await panel.locator('[data-testid^="perm-count-"]').count(), 0)
    assert.equal(await panel.locator('.mcp-perm-disabled-tag').count(), 0)

    await page.locator('#remote-tab-mcp').click()
    const restricted = page.getByTestId('mcp-access-restricted')
    await restricted.waitFor()
    assert.match(await restricted.innerText(), /已授权 4 条，当前工具权限允许 1 条/)

    // U04: Clicking SSH count in Service summary opens category modal; revoking updates count to 2.
    await page.getByTestId('summary-ssh-btn').click()
    const modal = page.locator('.allowed-resources-dialog')
    await modal.waitFor()
    assert.match(await modal.locator('.dialog-title').innerText(), /已授权的 SSH 连接/)
    assert.equal(await modal.locator('.allowed-resource-item').count(), 3)
    await modal.locator('.allowed-resource-item').first().getByRole('button', { name: '禁止访问', exact: true }).click()
    await page.waitForFunction(() => document.querySelectorAll('.allowed-resource-item').length === 2)
    await modal.getByRole('button', { name: '关闭', exact: true }).last().click()
    await modal.waitFor({ state: 'hidden' })
    assert.match(await page.getByTestId('summary-ssh-btn').innerText(), /服务器 2/)

    // Jump back to permissions from Service hint button.
    await restricted.getByRole('button', { name: '工具权限', exact: true }).click()
    await panel.waitFor()
    assert.equal(await panel.locator('#mcp-perm-ssh').isChecked(), false)

    // U02 & P3 #6: SAVED_REFRESH_FAILED disables switches while refresh is pending, then auto-clears once refresh succeeds.
    await page.evaluate(() => {
      window.__permFailMode = 'refresh'
      const origGet = window.go.main.App.GetGateway
      window.__releaseAutoRefresh = null
      window.go.main.App.GetGateway = () => new Promise(resolve => {
        window.__releaseAutoRefresh = async () => resolve(await origGet())
      })
    })
    await panel.locator('#mcp-perm-viewTunnels').click()
    const refreshAlert = panel.locator('.mcp-permissions-alert')
    await refreshAlert.waitFor()
    assert.match(await refreshAlert.innerText(), /权限已保存，状态待刷新/)
    assert.equal(await panel.locator('#mcp-perm-viewTunnels').isDisabled(), true)
    await page.evaluate(() => window.__releaseAutoRefresh?.())
    await refreshAlert.waitFor({ state: 'hidden' })
    assert.equal(await panel.locator('#mcp-perm-viewTunnels').isDisabled(), false)

    // U06: Light and dark theme at 1024x768 have no horizontal overflow.
    for (const theme of ['light', 'dark']) {
      await page.evaluate(value => { document.documentElement.dataset.theme = value }, theme)
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth > document.documentElement.clientWidth)
      assert.equal(overflow, false, `No horizontal overflow on Tool Permissions in ${theme} theme`)
    }

    assert.deepEqual(errors, [])
  })
})
