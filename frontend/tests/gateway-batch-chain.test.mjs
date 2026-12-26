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

test('batch add saves two databases and one server, retries a failed agent stage and syncs jumper counts', async t => {
  const server = await createServer({
    root: fileURLToPath(new URL('../', import.meta.url)),
    cacheDir: 'node_modules/.vite-batch-chain-test',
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
  await page.goto(origin + '/tests/batch-harness.html')
  await page.locator('html[data-harness-ready="true"]').waitFor()

  await page.locator('#jumpers-section .provider-row-menu .dropdown-toggle').first().click()
  await page.locator('.dropdown-menu.show').waitFor()
  await page.locator('.dropdown-menu.show').getByRole('button', { name: '批量添加资源', exact: true }).click()
  const dialog = page.locator('.batch-dialog')
  await dialog.waitFor()

  async function fillField(label, value) {
    const editor = dialog.locator('.batch-row-editor')
    const field = editor.locator('label.batch-field').filter({ hasText: label }).first()
    await field.locator('input, textarea').first().fill(String(value))
  }
  async function fillLocal({ name, localPort, remoteHost, remotePort, username, password }) {
    await fillField('名称', name)
    await fillField('本地端口', localPort)
    await fillField('远程主机', remoteHost)
    await fillField('远程端口', remotePort)
    const editor = dialog.locator('.batch-row-editor')
    await editor.locator('.agent-access-fields').getByLabel('用户名', { exact: true }).fill(username)
    await editor.locator('.agent-access-fields').getByLabel('密码', { exact: true }).fill(password)
  }
  async function addLocal(options) {
    await dialog.getByRole('button', { name: '新增本地转发', exact: true }).click()
    await fillLocal(options)
  }
  async function addServer({ name, host, username, keyPath }) {
    await dialog.getByRole('button', { name: '新增远程服务器', exact: true }).click()
    await fillField('名称', name)
    await fillField('服务器地址', host)
    await fillField('服务器用户名', username)
    await dialog.locator('.batch-row-editor .server-key-fields input').first().fill(String(keyPath))
  }

  // The dialog starts with one empty local-forward row.
  await fillLocal({ name: 'batch-mysql', localPort: 13306, remoteHost: '10.0.0.11', remotePort: 3306, username: 'reader', password: 'secret' })
  await addLocal({ name: 'batch-pg', localPort: 15432, remoteHost: '10.0.0.12', remotePort: 5432, username: 'reader', password: 'secret' })
  await addServer({ name: 'batch-server', host: '10.0.0.20', username: 'ops', keyPath: '~/.ssh/id_rsa' })
  assert.equal(await dialog.locator('.batch-row').count(), 3)

  await dialog.getByRole('button', { name: '全部测试', exact: true }).click()
  await page.waitForFunction(() => {
    const statuses = [...document.querySelectorAll('.batch-dialog .batch-row-status')].map(el => el.textContent.trim())
    return statuses.length === 3 && statuses.every(text => text.includes('测试通过'))
  })

  await dialog.getByRole('button', { name: '保存可用项', exact: true }).click()
  await dialog.locator('.batch-saved-title').waitFor()
  assert.equal(await dialog.locator('.batch-saved-title').innerText(), '已保存 2 项')
  assert.equal(await dialog.locator('.batch-row').count(), 1)
  const failedRow = dialog.locator('.batch-row').first()
  assert.match(await failedRow.locator('.batch-row-error').innerText(), /隧道「batch-pg」已保存，Agent 配置未完成/)
  assert.match(await failedRow.locator('.batch-row-name').innerText(), /batch-pg/)

  await dialog.getByRole('button', { name: '保存可用项', exact: true }).click()
  await page.waitForFunction(() => document.querySelector('.batch-dialog .batch-saved-title')?.textContent.includes('已保存 3 项'))
  assert.equal(await dialog.locator('.batch-row').count(), 0)
  const savedNames = await dialog.locator('.batch-saved-list .provider-name').allInnerTexts()
  assert.deepEqual(savedNames, ['batch-mysql', 'batch-server', 'batch-pg'])

  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await dialog.waitFor({ state: 'hidden' })

  // The provider table reads the same shared snapshot and counts the allowed resources.
  const jumperRow = page.locator('#jumpers-section tbody tr').filter({ hasText: 'jumper-a' })
  assert.match(await jumperRow.innerText(), /Agent 已开 0/)

  async function allowTunnel(name) {
    const row = page.locator('#tunnels-section .tunnels-table tbody tr').filter({ hasText: name }).first()
    await row.locator('.lt-agent-status').click()
    if (name === 'batch-server') {
      const detail = page.locator('#tunnels-section .tunnel-agent-detail-row').filter({ hasText: name }).first()
      await detail.waitFor()
      await detail.getByRole('button', { name: '允许访问', exact: true }).click()
    }
    await page.waitForFunction(expected => {
      const rows = [...document.querySelectorAll('#tunnels-section .tunnels-table tbody tr')]
      const target = rows.find(el => el.textContent.includes(expected))
      return target?.textContent.includes('已允许')
    }, name)
  }
  await allowTunnel('batch-mysql')
  assert.match(await jumperRow.innerText(), /Agent 已开 1/)
  await allowTunnel('batch-pg')
  await allowTunnel('batch-server')
  assert.match(await jumperRow.innerText(), /Agent 已开 3/)

  // Denying one resource updates the tunnel row and the provider count together.
  const mysqlRow = page.locator('#tunnels-section .tunnels-table tbody tr').filter({ hasText: 'batch-mysql' }).first()
  await mysqlRow.locator('.lt-agent-status').click()
  await page.waitForFunction(() => {
    const target = [...document.querySelectorAll('#tunnels-section .tunnels-table tbody tr')]
      .find(el => el.textContent.includes('batch-mysql'))
    return target?.textContent.includes('未允许')
  })
  assert.match(await jumperRow.innerText(), /Agent 已开 2/)

  // Batch-configure an existing account: a failed save must release the busy
  // state, show the backend error and never resend the consumed test token.
  await page.evaluate(() => { window.__batchHarness.calls.saveResource.length = 0 })
  await page.locator('#open-agent-config').click()
  await dialog.waitFor()
  assert.equal(await dialog.locator('.dialog-title').innerText(), '批量配置 Agent')
  const candidate = dialog.locator('.batch-row').filter({ hasText: 'batch-mysql' }).first()
  await candidate.waitFor()
  const toggle = candidate.locator('.agent-candidate-toggle')
  if ((await toggle.getAttribute('aria-expanded')) !== 'true') await toggle.click()
  await candidate.locator('.batch-row-editor').waitFor()
  const account = candidate.locator('.agent-existing-item').filter({ hasText: 'batch-mysql' }).first()
  await account.getByRole('button', { name: '编辑', exact: true }).click()
  const editor = candidate.locator('.batch-agent-editor')
  await editor.waitFor()
  await editor.locator('.agent-access-fields input[type="password"]').fill('new-secret')
  await editor.getByRole('button', { name: '测试连接', exact: true }).click()
  await editor.locator('.test-result.success').first().waitFor()

  await page.evaluate(() => window.__batchHarness.setFailNextSave(true))
  await editor.getByRole('button', { name: '保存', exact: true }).click()
  await editor.locator('.batch-row-error').waitFor()
  assert.match(await editor.locator('.batch-row-error').innerText(), /CONNECTION_FAILED/)
  // Busy state is released and the editor stays open for a retry.
  assert.equal(await editor.getByRole('button', { name: '保存', exact: true }).isDisabled(), false)
  assert.equal(await editor.locator('.test-result.error').first().isVisible(), true)
  assert.equal(await editor.isVisible(), true)

  // Retrying saves again without the one-shot verification token.
  await editor.getByRole('button', { name: '保存', exact: true }).click()
  await candidate.locator('.batch-saved-note').waitFor()
  assert.match(await candidate.locator('.batch-saved-note').innerText(), /已保存「batch-mysql」/)
  const agentSaves = await page.evaluate(() => window.__batchHarness.calls.saveResource)
  assert.equal(agentSaves.length, 2)
  assert.equal(agentSaves[0].id, 'res-1')
  assert.equal(agentSaves[0].password, 'new-secret')
  assert.equal(Boolean(agentSaves[0].verificationToken), true)
  assert.equal(agentSaves[1].id, 'res-1')
  assert.equal(agentSaves[1].password, 'new-secret')
  assert.equal(agentSaves[1].verificationToken, '')
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()
  await dialog.waitFor({ state: 'hidden' })

  // A pending response for A must not certify B or reuse A's credentials.
  await page.evaluate(() => {
    window.draftChecks = []
    window.go.main.App.TestGatewayConnectionDraft = (input) => {
      window.draftChecks.push({ host: input.targetHost, tunnelId: input.tunnelId, hasPassword: !!input.password })
      if (window.draftChecks.length === 1) {
        return new Promise((resolve) => { window.finishOldDraft = resolve })
      }
      return Promise.resolve({ verificationToken: 'test-token' })
    }
  })
  await page.locator('#jumpers-section .provider-row-menu .dropdown-toggle').first().click()
  await page.locator('.dropdown-menu.show').getByRole('button', { name: '批量添加资源', exact: true }).click()
  await fillLocal({ name: 'isolation-mysql', localPort: 23306, remoteHost: '192.0.2.1', remotePort: 3306, username: 'reader', password: 'fake-a' })
  const fields = dialog.locator('.agent-access-fields')
  const advanced = fields.locator('details')
  assert.equal(await advanced.evaluate((element) => element.open), false)
  await advanced.locator('summary').click()
  assert.equal(await advanced.getByLabel('自定义路径').isVisible(), true)
  await advanced.locator('summary').click()

  await dialog.getByRole('button', { name: '全部测试', exact: true }).click()
  await page.waitForFunction(() => window.draftChecks.length === 1)
  await fillField('远程主机', '192.0.2.2')
  assert.equal(await fields.getByLabel('密码', { exact: true }).inputValue(), '')
  await page.evaluate(() => window.finishOldDraft({ verificationToken: 'old-token' }))
  const testAll = dialog.getByRole('button', { name: '全部测试', exact: true })
  await testAll.waitFor()
  assert.equal(await dialog.locator('.test-result.success').count(), 0)
  await testAll.click()
  await page.waitForFunction(() => window.draftChecks.length === 2)
  const batchChecks = await page.evaluate(() => window.draftChecks.slice())
  assert.deepEqual(batchChecks, [
    { host: '192.0.2.1', tunnelId: 0, hasPassword: true },
    { host: '192.0.2.2', tunnelId: 0, hasPassword: false },
  ])
  await dialog.getByRole('button', { name: '关闭', exact: true }).click()

  await page.locator('#open-rebind').click()
  const rebind = page.locator('.rebind-dialog')
  async function chooseTunnel(name) {
    await rebind.locator('.bootstrap-select-trigger').click()
    await page.getByRole('option', { name: new RegExp(name) }).click()
  }
  await chooseTunnel('batch-mysql')
  await rebind.locator('input[type="password"]').fill('fake-before-rebind')
  await chooseTunnel('batch-pg')
  assert.equal(await rebind.locator('input[type="password"]').inputValue(), '')
  await rebind.getByRole('button', { name: '测试连接', exact: true }).click()
  await page.waitForFunction(() => window.draftChecks.length === 3)
  const rebindRequest = await page.evaluate(() => window.draftChecks.at(-1))
  assert.deepEqual(rebindRequest, { host: '', tunnelId: 202, hasPassword: false })

  assert.deepEqual(errors, [])
})
