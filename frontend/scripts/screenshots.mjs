import assert from 'node:assert/strict'
import { mkdir, readFile } from 'node:fs/promises'
import { fileURLToPath } from 'node:url'
import path from 'node:path'
import { chromium } from 'playwright'
import { createServer } from 'vite'

const root = fileURLToPath(new URL('../', import.meta.url))
const output = process.env.SCREENSHOT_OUTPUT || fileURLToPath(new URL('../../screenshots/', import.meta.url))
const locale = process.argv.find(arg => arg.startsWith('--locale='))?.split('=')[1] || 'en'
assert.ok(['en', 'zh-CN', 'ru'].includes(locale), 'Supported screenshot locales: en, zh-CN, ru')
const messages = JSON.parse(await readFile(new URL(`../src/locales/${locale}.json`, import.meta.url), 'utf8'))
const remoteOnly = process.argv.includes('--remote-only')
const remoteShots = ['mcp', 'permissions', 'policies'].map(remoteTab => ({ name: 'gateway', remoteTab }))
const initialShots = [
  ...['mcp', 'permissions', 'policies'].map(remoteTab => ({ name: 'gateway', remoteTab, scenario: 'initial' })),
  { name: 'gateway', remoteTab: 'policies', scenario: 'empty-policies' },
  { name: 'gateway', remoteTab: 'policies', scenario: 'defaults-init-failed' },
  { name: 'gateway', remoteTab: 'policies', scenario: 'defaults-retry-success' },
]
const shots = remoteOnly ? [...remoteShots, ...initialShots] : [
  { name: 'overview', title: 'Overview' },
  ...['ssh', 'devtunnel', 'cloudflare', 'frp'].map(provider => ({ name: 'providers', title: 'Providers', provider })),
  { name: 'tunnels', title: 'Tunnels' },
  { name: 'sync', title: 'Sync' },
  { name: 'logs', title: 'Logs' },
  { name: 'config', title: 'Config' },
  { name: 'config', title: 'Config', bottom: true },
  ...(locale === 'zh-CN' ? [{ name: 'overview', title: 'Overview', accent: 'green' }] : []),
]
// Follow the desktop window dimensions instead of maintaining a second size.
const main = await readFile(new URL('../../main.go', import.meta.url), 'utf8')
const viewport = {
  width: Number(main.match(/^\s*Width:\s*(\d+),/m)?.[1]),
  height: Number(main.match(/^\s*Height:\s*(\d+),/m)?.[1]),
}
assert.ok(viewport.width > 0 && viewport.height > 0, 'Cannot read desktop window dimensions from main.go')
const server = await createServer({ root, configFile: path.join(root, 'vite.config.js'), define: { 'import.meta.env.DEV': 'false' }, server: { host: '127.0.0.1', port: 0, open: false } })
let browser
try {
  await server.listen()
  const address = server.httpServer.address()
  const origin = `http://127.0.0.1:${address.port}`
  browser = await chromium.launch({ headless: true, ...(process.env.SCREENSHOT_CHROME_PATH ? { executablePath: process.env.SCREENSHOT_CHROME_PATH } : {}) })
  const context = await browser.newContext({ viewport, deviceScaleFactor: 2, colorScheme: 'light', locale: locale === 'en' ? 'en-US' : locale, timezoneId: 'UTC' })
  // The preview must work offline and must never contact real services.
  await context.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())
  const page = await context.newPage()
  const chooseMenu = async (trigger, value) => {
    await trigger.click()
    await page.locator(`.bootstrap-select-menu [role="option"][data-value="${value}"]`).click()
  }
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
  await mkdir(output, { recursive: true })
  const allowedFixtureReads = new Set(['GetFRPStatus', 'GetCloudSyncStatus', 'GetAutoRunEnabled', 'GetTrafficMonitorEnabled', 'GetConfigLocationInfo', 'GetGateway', 'DetectGatewayCLI', 'GetGatewayPolicyDefaults', 'RetryGatewayPolicyDefaults', 'CheckGatewaySSHKey'])
  for (const { name, title, provider, bottom, accent, remoteTab, scenario } of shots) {
    const query = new URLSearchParams({ page: name, locale, ...(provider ? { provider } : {}), ...(scenario ? { scenario } : {}) })
    await page.goto(`${origin}/screenshots/index.html?${query}`, { waitUntil: 'networkidle' })
    await page.locator('html[data-screenshot-ready="true"]').waitFor()
    if (remoteTab) {
      await page.locator('#remote-tab-mcp').waitFor()
      // Verify default tab order and initial selection before clicking any tab.
      const tabIds = await page.locator('.provider-tabs [role="tab"]').evaluateAll(els => els.map(el => el.id))
      assert.deepEqual(tabIds, ['remote-tab-mcp', 'remote-tab-permissions', 'remote-tab-policies'])
      assert.equal(await page.locator('#remote-tab-mcp').getAttribute('aria-selected'), 'true')
      assert.equal(await page.locator('#remote-panel-mcp').isVisible(), true)
      if (remoteTab !== 'mcp') {
        await page.locator('#remote-tab-' + remoteTab).click()
      }
      await page.locator('#remote-panel-' + remoteTab).waitFor()
      await page.evaluate(() => { document.documentElement.dataset.accent = 'green' })
    }
    await page.evaluate(() => document.fonts.ready)
    if (accent) await page.evaluate(value => { document.documentElement.dataset.accent = value }, accent)
    await page.addStyleTag({ content: '*, *::before, *::after { animation: none !important; transition: none !important; caret-color: transparent !important; }' })
    assert.equal(await page.locator('html').getAttribute('data-theme'), 'light')
    assert.equal(await page.locator('[data-screenshot-preview]').count(), 1)
    assert.match(await page.locator('.sidebar-pro-expiry').innerText(), /Pro/, 'Screenshot must display Pro status')
    assert.doesNotMatch(await page.locator('.sidebar-version').innerText(), /-dev/, 'Screenshot must display the release version')
    assert.equal(await page.locator('.sidebar-traffic').count(), name === 'overview' ? 1 : 0, 'Only Overview should display traffic')
    assert.equal(await page.locator('html').getAttribute('lang'), locale)
    assert.equal(await page.locator('.page-title').textContent(), name === 'gateway' ? messages.gateway.title : messages.app.sidebar[name])
    const reads = await page.evaluate(() => window.__screenshotFixtureCalls)
    assert.ok(Array.isArray(reads), 'Preview must use the standalone fixture bridge')
    assert.ok(reads.every(method => allowedFixtureReads.has(method)), 'Screenshot must only read fixture data')
    if (provider) {
      assert.equal(await page.locator(`#provider-tab-${provider}`).getAttribute('aria-selected'), 'true')
      assert.ok(await page.locator('main tbody tr').count() >= 2, 'Provider must show sample resources')
    }
    if (provider === 'devtunnel') {
      const text = await page.locator('#provider-panel-devtunnel').innerText()
      assert.ok(text.includes('8080') && text.includes('3000') && text.includes('asse'), 'Dev Tunnel sample ports and regions must render')
      assert.ok(!text.includes('Not fetched'), 'Dev Tunnel fixtures must contain fetched port data')
    }
    if (name === 'sync') await page.locator('.sync-status').getByText(locale === 'en' ? 'Synced' : '已同步', { exact: true }).waitFor()
    if (name === 'config') await page.locator('.config-path').waitFor({ state: 'attached' })
    if (bottom) await page.locator('main').evaluate(el => { el.scrollTop = el.scrollHeight })
    if (name === 'tunnels') {
      for (const label of ['SSH', 'Cloudflare', 'Dev Tunnel', 'FRP']) {
        assert.ok((await page.locator('main').innerText()).includes(label), `Missing provider: ${label}`)
      }
    }
    // The real Overview panels have a minimum height and may scroll at the
    // fixed desktop size. Keep that layout; verify the actual content is visible.
    const contentVisible = await page.locator('main tbody tr').evaluateAll(rows => rows.every(row => {
      const bounds = row.getBoundingClientRect()
      return bounds.top >= 0 && bounds.bottom <= innerHeight && bounds.right <= innerWidth
    }))
    assert.ok(contentVisible, `${name}: table content must fit in the desktop viewport`)
    assert.deepEqual(errors, [], 'Preview must render without errors')
    if (!scenario && (remoteTab === 'resources' || remoteTab === 'policies')) {
      const panel = page.locator('#remote-panel-' + remoteTab)
      assert.equal(await panel.locator('.provider-toolbar').count(), 1)
      assert.equal(await panel.locator('tbody tr').count(), 4)
      const dropdown = panel.locator('.provider-row-menu .dropdown-toggle').first()
      await dropdown.click()
      await panel.locator('.dropdown-menu.show').waitFor()
      await dropdown.click()
      await panel.locator('.provider-toolbar-actions button').click()
      if (remoteTab === 'resources') {
        const form = page.locator('.connection')
        assert.equal(await form.locator('.choice').first().getAttribute('aria-pressed'), 'true')
        assert.equal(await form.locator('.connection-kind-tag').count(), 0)
        const initialBox = await form.boundingBox()
        assert.ok(initialBox.width <= 650.5 && initialBox.height <= 680.5, 'connection dialog must stay within 650x680')
        await chooseMenu(form.locator('.hop .bootstrap-select-trigger'), '2')
        await form.locator('input[type=text]').first().fill('adx-test-server-03')
        await form.locator('.target input').first().fill('192.0.2.17')
        assert.equal(await form.locator('.target input').last().inputValue(), '22')
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-server.png`) })
        await form.locator('.hop .bootstrap-select-trigger').click()
        const menu = page.locator('.bootstrap-select-menu')
        await menu.waitFor()
        assert.ok(await menu.locator('.bootstrap-select-option').count() >= 5)
        const menuBox = await menu.boundingBox()
        const triggerBox = await form.locator('.hop .bootstrap-select-trigger').boundingBox()
        assert.ok(Math.abs(menuBox.x - triggerBox.x) <= 1 && Math.abs(menuBox.width - triggerBox.width) <= 1, 'menu aligns with trigger')
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-menu.png`) })
        await page.keyboard.press('Escape')
        await menu.waitFor({ state: 'hidden' })
        await chooseMenu(form.getByTestId('gateway-auth'), 'ssh_key')
        assert.equal(await form.locator('.key-source-segment .seg-btn').first().getAttribute('aria-pressed'), 'true')
        assert.equal(await form.locator('.key-source-segment .seg-btn').last().getAttribute('aria-pressed'), 'false')
        const keyRow = form.locator('.key-row')
        const pathBox = await form.locator('#gateway-key-path').boundingBox()
        const passBox = await keyRow.locator('.key-passphrase').boundingBox()
        const verifyBox = await keyRow.locator('.key-verify').boundingBox()
        assert.ok(Math.abs(pathBox.y - passBox.y) <= 1 && Math.abs(pathBox.y - verifyBox.y) <= 1, 'local key row stays on one line')
        assert.ok(Math.abs(pathBox.height - 32) <= 1 && Math.abs(passBox.height - 32) <= 1 && Math.abs(verifyBox.height - 32) <= 1)
        assert.ok(Math.abs(passBox.width - 150) <= 1)
        assert.equal(await form.locator('.ssh-key-browse').count(), 1)
        await form.locator('#gateway-key-path').fill('~/.ssh/dev02.pem')
        await keyRow.locator('.key-verify').click()
        await form.locator('.key-status.is-ok').waitFor()
        assert.match(await form.locator('.key-status').innerText(), new RegExp(messages.gateway.keyVerifyOk))
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-key.png`) })
        await page.setViewportSize({ width: 480, height: 600 })
        assert.ok(await form.locator('.body').evaluate(el => el.scrollWidth <= el.clientWidth))
        const narrowFooter = await form.locator('.tunnel-dialog-footer').boundingBox()
        assert.ok(narrowFooter.x >= 0 && narrowFooter.x + narrowFooter.width <= 480)
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-key-narrow.png`) })
        await page.setViewportSize(viewport)
        await form.locator('.key-source-segment .seg-btn').nth(1).click()
        assert.equal(await form.locator('.key-passphrase').count(), 0)
        assert.equal(await form.locator('.ssh-key-browse').count(), 0)
        assert.equal(await form.locator('.key-status').count(), 0)
        assert.match(await form.locator('.key-jumper-hint').innerText(), /adx-jumper/)
        await form.locator('#gateway-key-path').fill('~/.ssh/jumper.pem')
        await form.locator('.key-verify').click()
        await form.locator('.key-status.is-ok').waitFor()
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-key-jumper.png`) })
        await form.locator('.key-source-segment .seg-btn').first().click()
        assert.equal(await form.locator('#gateway-key-path').inputValue(), '~/.ssh/dev02.pem')
        assert.equal(await form.locator('.key-status').count(), 0)
        assert.equal(await form.locator('.key-passphrase').count(), 1)
        await form.locator('#gateway-key-path').fill('~/.ssh/wide.pem')
        await form.locator('.key-verify').click()
        await form.locator('.key-status.is-warning').waitFor()
        assert.match(await form.locator('.key-status').innerText(), /0644/)
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-key-warning.png`) })
        await form.locator('#gateway-key-path').fill('~/.ssh/dev02.pem')
        await form.locator('.key-status').waitFor({ state: 'hidden' })
        await form.locator('details.advanced summary').click()
        await form.locator('details.advanced input').first().waitFor()
        await form.locator('details.advanced summary').click()
        for (const auth of ['password', 'ssh_key', 'ssh_agent']) {
          await chooseMenu(form.getByTestId('gateway-auth'), auth)
          const footer = await form.locator('.tunnel-dialog-footer').boundingBox()
          assert.ok(footer.y + footer.height <= viewport.height, 'footer stays visible')
        }
        await form.locator('.choice').last().click()
        await chooseMenu(form.getByTestId('gateway-engine'), 'mysql')
        await form.locator('input[type=text]').first().fill('mysql-us')
        await form.locator('.target input').first().fill('192.0.2.12')
        assert.equal(await form.locator('.target input').last().inputValue(), '3306')
        await form.getByText(messages.gateway.cliUnknown, {exact:false}).waitFor()
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-mysql.png`) })
        await form.locator('input[type=password]').fill('fixture')
        await chooseMenu(form.getByTestId('gateway-engine'), 'postgres')
        assert.equal(await form.locator('input[type=password]').inputValue(), '')
        assert.equal(await form.locator('.target input').last().inputValue(), '5432')
        await form.locator('.target input').last().fill('15432')
        await chooseMenu(form.getByTestId('gateway-engine'), 'clickhouse')
        assert.equal(await form.locator('.target input').last().inputValue(), '15432')
        await chooseMenu(form.getByTestId('gateway-engine'), 'doris')
        await page.setViewportSize({ width: 640, height: 500 })
        await page.evaluate(() => { document.documentElement.dataset.theme = 'dark' })
        await form.getByText(messages.gateway.cliUnknown, {exact:false}).waitFor()
        assert.ok(await form.locator('.body').evaluate(el => el.scrollWidth <= el.clientWidth))
        const footer = await form.locator('.tunnel-dialog-footer').boundingBox()
        assert.ok(footer.y + footer.height <= 500)
        const scroll = form.locator('.connection-scroll')
        const canScroll = await scroll.evaluate(el => el.scrollHeight > el.clientHeight + 1)
        const titleBefore = await form.locator('.dialog-head').boundingBox()
        await scroll.evaluate(el => { el.scrollTop = el.scrollHeight })
        const titleAfter = await form.locator('.dialog-head').boundingBox()
        const footerAfter = await form.locator('.tunnel-dialog-footer').boundingBox()
        assert.ok(Math.abs(footerAfter.y - footer.y) <= 1, 'footer must stay fixed while content scrolls')
        if (canScroll) assert.ok(titleAfter.y < titleBefore.y - 1, 'title must scroll with content instead of sticking')
        await scroll.evaluate(el => { el.scrollTop = 0 })
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-compact-dark.png`) })
        await page.setViewportSize({ width: 480, height: 600 })
        assert.ok(await form.locator('.body').evaluate(el => el.scrollWidth <= el.clientWidth))
        assert.ok(await form.locator('.tunnel-dialog-footer').evaluate(el => el.scrollWidth <= el.clientWidth))
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-narrow.png`) })
        await page.setViewportSize(viewport)
        await page.evaluate(() => { document.documentElement.dataset.theme = 'light' })
        await form.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
        await form.waitFor({ state: 'hidden' })
        await panel.locator('tbody tr').first().locator('.provider-row-menu .dropdown-toggle').click()
        await panel.locator('.dropdown-menu.show').waitFor()
        await panel.getByRole('button', { name: messages.gateway.edit, exact: true }).click()
        const editForm = page.locator('.connection')
        await editForm.waitFor()
        assert.equal(await editForm.locator('.connection-kinds').count(), 0)
        assert.match(await editForm.locator('.connection-kind-tag').innerText(), new RegExp(messages.gateway.server))
        assert.equal(await editForm.locator('.key-source-segment .seg-btn').first().getAttribute('aria-pressed'), 'true')
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale}-gateway-edit.png`) })
        await editForm.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
        await editForm.waitFor({ state: 'hidden' })
      } else {
        await page.locator('.remote-editor').waitFor()
        assert.equal(await page.locator('.remote-editor input[type=text]').first().getAttribute('autocapitalize'), 'none')
        const editor = page.locator('.remote-editor')
        const bounds = await editor.boundingBox()
        const label = await editor.locator('.fields label').first().boundingBox()
        const input = await editor.locator('.fields input[type=text]').first().boundingBox()
        if (remoteTab === 'policies') {
          await editor.locator('[data-command-group="process"] .status-badge').getByText(messages.gateway.enabled, { exact: true }).waitFor()
          const renderedSshGroupIds = (await editor.locator('[data-command-group]').evaluateAll(rows => rows.map(row => row.getAttribute('data-command-group')))).sort()
          const expectedSshGroupIds = (await page.evaluate(async () => (await window.go.main.App.GetGateway()).readonlyGroups.map(group => group.id))).sort()
          assert.deepEqual(renderedSshGroupIds, expectedSshGroupIds)
          assert.ok(renderedSshGroupIds.includes('process'))
          assert.ok(renderedSshGroupIds.includes('kubernetes'))
          assert.ok(renderedSshGroupIds.includes('sudo_dmesg'))
          const process = editor.locator('[data-command-group="process"]')
          assert.match(await process.innerText(), new RegExp(messages.gateway.enabled))
          await process.locator('button').last().click()
          assert.match(await process.innerText(), new RegExp(messages.gateway.disabled))
          await process.locator('button').last().click()
          assert.match(await process.innerText(), new RegExp(messages.gateway.enabled))
          const k8s = editor.locator('[data-command-group="kubernetes"]')
          assert.match(await k8s.innerText(), new RegExp(messages.gateway.disabled))
          const sudo = editor.locator('[data-command-group="sudo_dmesg"]')
          assert.match(await sudo.innerText(), new RegExp(messages.gateway.disabled))
          assert.equal(await editor.locator('.remote-category-card [data-policy-category]').count(), 0)
          assert.ok((await editor.locator('.remote-category-card').innerText()).includes(messages.gateway.noCustomCategories))
          const pipe = editor.getByRole('checkbox', { name: messages.gateway.allowPipeline, exact: true })
          assert.ok(await pipe.isChecked())
          await pipe.uncheck()
          assert.equal(await pipe.isChecked(), false)
          await pipe.check()
          // Add a custom category through the nested dialog.
          await editor.getByTestId('add-policy-category').click()
          const dialog = page.locator('.policy-category-dialog')
          await dialog.waitFor()
          assert.equal(await dialog.locator('#policy-category-name').getAttribute('autocapitalize'), 'none')
          assert.equal(await dialog.locator('#policy-category-commands').getAttribute('spellcheck'), 'false')
          await dialog.locator('#policy-category-name').fill('Flink 管理命令')
          await dialog.locator('#policy-category-commands').fill('  curl \n\nagentcore\ncurl\nbad cmd')
          await dialog.getByText(messages.gateway.categoryInvalidLine.replace('{line}', '5').replace('{value}', 'bad cmd')).waitFor()
          await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-policies-category-error-light.png`), animations: 'disabled' })
          await dialog.locator('#policy-category-commands').fill('  curl \n\nagentcore\ncurl\nsupervisorctl')
          assert.match(await dialog.locator('.policy-category-preview').innerText(), /curl/)
          assert.match(await dialog.locator('.policy-category-preview').innerText(), /agentcore/)
          assert.match(await dialog.locator('.policy-risk-box').innerText(), /curl/)
          await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-policies-editor-custom-light.png`), animations: 'disabled' })
          await dialog.getByTestId('confirm-policy-category').click()
          await dialog.waitFor({ state: 'hidden' })
          const categoryRows = editor.locator('.remote-category-card [data-policy-category]')
          assert.equal(await categoryRows.count(), 1)
          assert.match(await categoryRows.first().innerText(), /Flink 管理命令/)
          assert.match(await categoryRows.first().innerText(), /agentcore/)
          // Editing renames the category; deleting lists its commands first.
          await categoryRows.first().getByRole('button', { name: messages.gateway.editCategory + ' Flink 管理命令' }).click()
          await dialog.waitFor()
          await dialog.locator('#policy-category-name').fill('Flink 扩展')
          await dialog.getByTestId('confirm-policy-category').click()
          await dialog.waitFor({ state: 'hidden' })
          assert.match(await categoryRows.first().innerText(), /Flink 扩展/)
          await categoryRows.first().getByRole('button', { name: messages.gateway.deleteCategory + ' Flink 扩展' }).click()
          const deleteConfirm = editor.locator('.policy-delete-confirm')
          await deleteConfirm.waitFor()
          assert.match(await deleteConfirm.innerText(), /agentcore/)
          await deleteConfirm.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
          await deleteConfirm.waitFor({ state: 'hidden' })
          await editor.locator('.fields').evaluate(el => { el.scrollTop = el.scrollHeight })
          await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-policies-editor-composition-light.png`), animations: 'disabled' })
          await editor.locator('.fields').evaluate(el => { el.scrollTop = 0 })
        }
        assert.ok(label.x - bounds.x >= 14, 'Dialog body needs left padding')
        assert.ok(bounds.x + bounds.width - input.x - input.width >= 14, 'Dialog body needs right padding')
        await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-${remoteTab}-editor-light.png`), animations: 'disabled' })
        await editor.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
        await editor.waitFor({ state: 'hidden' })
        if (remoteTab === 'policies') {
          // System preset rows expose view and copy only.
          const presetRow = page.locator('#remote-panel-policies tr[data-policy-row="ssh-readonly"]')
          await presetRow.locator('.provider-row-menu .dropdown-toggle').click()
          await page.locator('.dropdown-menu.show').waitFor()
          const presetMenuText = await page.locator('.dropdown-menu.show').innerText()
          assert.ok(presetMenuText.includes(messages.gateway.view))
          assert.ok(presetMenuText.includes(messages.gateway.copyAsCustom))
          assert.ok(!presetMenuText.includes(messages.gateway.delete))
          await page.locator('.dropdown-menu.show').getByRole('button', { name: messages.gateway.view, exact: true }).click()
          await editor.waitFor()
          assert.ok((await editor.locator('.policy-notice').innerText()).includes(messages.gateway.presetReadonlyNotice))
          assert.equal(await editor.locator('input[type=text]').first().isDisabled(), true)
          const presetSshGroupIds = (await editor.locator('[data-command-group]').evaluateAll(rows => rows.map(row => row.getAttribute('data-command-group')))).sort()
          const expectedPresetGroupIds = (await page.evaluate(async () => (await window.go.main.App.GetGateway()).readonlyGroups.map(group => group.id))).sort()
          assert.deepEqual(presetSshGroupIds, expectedPresetGroupIds)
          assert.match(await editor.locator('[data-command-group="kubernetes"]').innerText(), new RegExp(messages.gateway.disabled))
          assert.match(await editor.locator('[data-command-group="sudo_dmesg"]').innerText(), new RegExp(messages.gateway.disabled))
          assert.equal(await editor.locator('[data-command-group] button').count(), 0)
          await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-policies-preset-view-light.png`), animations: 'disabled' })
          await editor.getByTestId('copy-preset-policy').click()
          await editor.locator('[data-command-group="process"]').waitFor()
          assert.equal(await editor.locator('input[type=text]').first().isDisabled(), false)
          assert.match(await editor.locator('input[type=text]').first().inputValue(), new RegExp(messages.gateway.copySuffix))
          await editor.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
          await editor.waitFor({ state: 'hidden' })
          // Editing a shared custom policy shows the affected servers before saving.
          const customRow = page.locator('#remote-panel-policies tr[data-policy-row="policy-adx"]')
          await customRow.locator('.provider-row-menu .dropdown-toggle').click()
          await page.locator('.dropdown-menu.show').waitFor()
          await page.locator('.dropdown-menu.show').getByRole('button', { name: messages.gateway.edit, exact: true }).click()
          await editor.waitFor()
          assert.equal(await editor.locator('.remote-category-card [data-policy-category]').count(), 4)
          assert.match(await editor.locator('.remote-category-card').innerText(), /curl/)
          assert.match(await editor.locator('.remote-category-card .policy-risk-box').innerText(), /curl/)
          await editor.getByRole('button', { name: messages.gateway.save, exact: true }).click()
          const shared = editor.locator('.policy-shared-confirm')
          await shared.waitFor()
          assert.match(await shared.innerText(), /adx-test-server-03/)
          await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-policies-shared-save-light.png`), animations: 'disabled' })
          await shared.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
          await shared.waitFor({ state: 'hidden' })
          await editor.getByRole('button', { name: messages.gateway.cancel, exact: true }).click()
          await editor.waitFor({ state: 'hidden' })
        }
      }
    }
    if (scenario === 'initial') {
      const panel = page.locator('#remote-panel-' + remoteTab)
      if (remoteTab === 'policies') {
        assert.equal(await panel.locator('tbody tr').count(), 4)
        assert.ok((await panel.locator('tbody').innerText()).includes('SSH Read-Only'))
        assert.ok((await panel.locator('tbody').innerText()).includes('ADX 运维'))
        assert.ok((await panel.locator('tbody').innerText()).includes('SSH Unrestricted'))
        assert.ok((await panel.locator('tbody').innerText()).includes('SQL Read-Only'))
      } else if (remoteTab === 'permissions') {
        assert.equal(await panel.locator('[data-permission-group]').count(), 3)
        assert.equal(await panel.locator('[data-permission-key]').count(), 7)
      } else {
        assert.equal(await panel.locator('.mcp-status').innerText(), messages.gateway.stopped)
        assert.ok(await panel.getByRole('checkbox', { name: messages.gateway.enableMcp }).isEnabled())
        assert.equal(await panel.locator('.remote-mcp-card').count(), 1)
        await page.getByTestId('mcp-guide-trigger').click()
        const guide = page.locator('dialog.mcp-guide-dialog')
        assert.ok(await guide.isVisible())
        await page.keyboard.press('Escape')
        await guide.waitFor({ state: 'hidden' })
        assert.equal(await panel.locator('.remote-config-text').count(), 0)
        assert.equal(await panel.locator('.remote-token-input, .remote-url').count(), 0)
        assert.ok(await panel.locator('.remote-port input').isEnabled())
      }
    }
    if (scenario === 'empty-policies') {
      assert.ok((await page.locator('#remote-panel-policies tbody').innerText()).includes(messages.gateway.noPolicies))
    }
    if (scenario === 'defaults-init-failed') {
      const panel = page.locator('#remote-panel-policies')
      await panel.getByRole('alert').getByText(messages.gateway.defaultsLoadFailed, { exact: true }).waitFor()
      assert.ok((await panel.locator('tbody').innerText()).includes(messages.gateway.noPolicies))
    }
    if (scenario === 'defaults-retry-success') {
      const panel = page.locator('#remote-panel-policies')
      assert.equal(await panel.getByRole('alert').count(), 0)
      assert.ok((await panel.locator('tbody').innerText()).includes('SSH Read-Only'))
    }
    if (remoteTab === 'mcp' && !scenario) {
      const panel = page.locator('#remote-panel-mcp')
      assert.equal(await panel.locator('.remote-mcp-card').count(), 2)
      const guide = page.locator('dialog.mcp-guide-dialog')
      assert.ok(await guide.isHidden())
      await page.getByTestId('mcp-guide-trigger').click()
      assert.ok(await guide.isVisible())
      assert.notEqual(await guide.evaluate(el => getComputedStyle(el).backgroundColor), 'rgba(0, 0, 0, 0)')
      assert.equal(await guide.locator('[data-guide-task]').count(), 12)
      await guide.locator('[data-guide-task="db_schema"]').click()
      await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-mcp-guide-light.png`), animations: 'disabled' })
      await guide.getByRole('button', { name: messages.app.common.close }).click()
      await guide.waitFor({ state: 'hidden' })
      const content = panel.locator('.remote-config-text')
      const before = await content.boundingBox()
      await panel.getByRole('button', { name: messages.gateway.agentPrompt, exact: true }).click()
      assert.match(await content.innerText(), /list_resources/)
      assert.equal((await content.boundingBox()).height, before.height)
      await page.screenshot({ path: path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}gateway-mcp-prompt-light.png`), animations: 'disabled' })
      await panel.getByRole('button', { name: 'JSON', exact: true }).click()
      assert.match(await content.innerText(), /<TOKEN>/)
    }
    assert.deepEqual(errors, [], 'Gateway interactions must render without errors')
    const destination = path.join(output, `screenshot-v2-${locale === 'zh-CN' ? 'cn-' : ''}${name}${remoteTab ? `-${remoteTab}` : ''}${scenario ? `-${scenario}` : ''}${provider ? `-${provider}` : ''}${bottom ? '-license' : ''}${accent ? `-${accent}` : ''}-light.png`)
    await page.screenshot({ path: destination, animations: 'disabled' })
    console.log(`Saved ${destination}`)
  }
} finally {
  await browser?.close()
  await server.close()
}
