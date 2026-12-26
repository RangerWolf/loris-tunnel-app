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

test('new database connections put the route before the editable name', async t => {
  const server = await createServer({
    root: fileURLToPath(new URL('../', import.meta.url)),
    cacheDir: 'node_modules/.vite-connection-test',
    server: { host: '127.0.0.1', port: 0 },
  })
  t.after(() => server.close())
  await server.listen()
  const browser = await launchBrowser()
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
  page.setDefaultTimeout(5000)
  const origin = 'http://127.0.0.1:' + server.httpServer.address().port
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  await page.goto(origin + '/screenshots/index.html?page=gateway&editor=connection&locale=zh-CN')
  const dialog = page.locator('.dialog-card.connection')
  await dialog.waitFor()
  const fields = dialog.locator('.common-fields')
  const name = fields.locator('input')
  const tunnel = dialog.getByTestId('gateway-tunnel').locator('button')
  const status = dialog.locator('.footer-status')
  assert.ok((await name.boundingBox()).x < (await fields.locator('.hop').boundingBox()).x)
  await dialog.getByRole('button', { name: /^数据库/ }).click()
  assert.ok((await tunnel.boundingBox()).x < (await name.boundingBox()).x)
  assert.equal(await name.getAttribute('placeholder'), '选择隧道后自动填入')
  await tunnel.click()
  await page.getByRole('option', { name: /mysql-us/ }).click()
  assert.equal(await name.inputValue(), 'mysql-us')
  assert.equal(await fields.locator('.name-hint').innerText(), '自动填入，可修改')
  assert.equal(await dialog.locator('.route-summary-value').innerText(), '192.0.2.12:3306')
  assert.equal(await dialog.getByTestId('gateway-engine').innerText(), 'MySQL')
  assert.equal(await status.innerText(), '尚未测试')

  await name.fill('reporting')
  await tunnel.click()
  await page.getByRole('option', { name: /ck-us/ }).click()
  assert.equal(await name.inputValue(), 'reporting')
  assert.equal(await fields.locator('.name-hint').count(), 0)
  await dialog.getByRole('button', { name: '手动配置' }).click()
  assert.ok((await fields.locator('.hop').boundingBox()).x < (await name.boundingBox()).x)
  assert.equal(await name.inputValue(), 'reporting')
  assert.equal(await dialog.locator('.tunnel-route-summary').count(), 0)
  assert.equal(await status.innerText(), '尚未测试')
})

test('dynamic server connections show target mode, access scope, and the temporary target test dialog', async t => {
  const server = await createServer({
    root: fileURLToPath(new URL('../', import.meta.url)),
    cacheDir: 'node_modules/.vite-connection-test',
    server: { host: '127.0.0.1', port: 0 },
  })
  t.after(() => server.close())
  await server.listen()
  const browser = await launchBrowser()
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
  page.setDefaultTimeout(5000)
  const origin = 'http://127.0.0.1:' + server.httpServer.address().port
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  await page.goto(origin + '/screenshots/index.html?page=gateway&editor=connection&locale=zh-CN')
  const dialog = page.locator('.dialog-card.connection')
  await dialog.waitFor()
  assert.equal(await dialog.locator('label', { hasText: '服务器 IP 或域名' }).count(), 1)
  await dialog.getByTestId('gateway-target-dynamic').click()
  assert.equal(await dialog.locator('label', { hasText: '服务器 IP 或域名' }).count(), 0)
  assert.equal(await dialog.locator('#gateway-target-cidrs').count(), 1)
  assert.match(await dialog.locator('.server-connection-row label').first().innerText(), /默认端口/)
  assert.match(await dialog.locator('.server-connection-row label').nth(1).innerText(), /默认用户/)

  await dialog.getByTestId('gateway-target-scope').locator('button').click()
  await page.getByRole('option', { name: /任意目标/ }).click()
  assert.match(await dialog.locator('.target-any-box').innerText(), /任意目标/)
  assert.equal(await dialog.locator('#gateway-any-target-confirm').count(), 1)

  await dialog.getByTestId('gateway-auth').locator('button').click()
  const authOptions = await page.locator('.bootstrap-select-menu .bootstrap-select-label').allInnerTexts()
  assert.equal(authOptions.length, 2)
  assert.equal(authOptions.some(label => label.includes('密码')), false)
  await page.keyboard.press('Escape')

  await dialog.locator('.common-fields input').first().fill('ADX SSH Gateway')
  await dialog.locator('.hop .bootstrap-select-trigger').click()
  await page.getByRole('option', { name: /adx-jumper/ }).click()
  await dialog.locator('.server-connection-row input[type=text]').fill('root')
  await dialog.locator('#gateway-key-path').fill('~/.ssh/id_rsa')
  await dialog.locator('#gateway-any-target-confirm').check()
  await dialog.locator('.tunnel-dialog-footer button').first().click()

  const modal = page.locator('.target-test-dialog')
  await modal.waitFor()
  assert.equal(await modal.locator('.dialog-title').innerText(), '测试连接')
  assert.match(await modal.locator('.connection-kind-tag').innerText(), /ADX SSH Gateway · 动态目标/)
  assert.match(await modal.locator('.target-test-summary').innerText(), /adx-jumper/)
  assert.match(await modal.locator('.target-test-summary').innerText(), /root/)
  assert.match(await modal.locator('.target-test-summary').innerText(), /22/)
  assert.match(await modal.locator('.target-test-hint').innerText(), /不会保存为固定目标/)
  await modal.getByTestId('gateway-start-test').click()
  assert.match(await modal.locator('.target-test-error').innerText(), /请输入测试服务器 IP 地址/)
  await modal.getByRole('button', { name: '取消' }).click()
  assert.equal(await page.locator('.target-test-dialog').count(), 0)
  assert.equal(await dialog.count(), 1)
})
