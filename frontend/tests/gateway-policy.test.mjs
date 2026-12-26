import assert from 'node:assert/strict'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'
import { fileURLToPath } from 'node:url'
import { existsSync } from 'node:fs'

test('Policy editor keeps presets read-only, edits custom categories and confirms shared saves', async t => {
  const root = fileURLToPath(new URL('../', import.meta.url))
  const server = await createServer({ root, cacheDir: 'node_modules/.vite-policy-test',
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
  await page.locator('#remote-tab-policies').click()
  const panel = page.locator('#remote-panel-policies')
  await page.evaluate(async () => {
    window.gatewayState = await window.go.main.App.GetGateway()
    window.savedPolicies = []
    window.deletedPolicyIds = []
    window.go.main.App = {
      GetGateway: async () => structuredClone(window.gatewayState),
      GetGatewayPolicyDefaults: async kind => structuredClone(
        window.gatewayState.policies.find(policy => policy.type === kind && policy.mode === 'readonly')),
      RetryGatewayPolicyDefaults: async () => structuredClone(window.gatewayState),
      SaveGatewayPolicy: async policy => {
        window.savedPolicies.push(structuredClone(policy))
        const policies = window.gatewayState.policies.slice()
        const categories = policy.customCategories.map((category, index) => ({
          ...category,
          id: category.id || 'generated-' + window.savedPolicies.length + '-' + index,
        }))
        if (policy.id) {
          const index = policies.findIndex(item => item.id === policy.id)
          policies.splice(index, 1, { ...policies[index], ...policy, preset: false, customCategories: categories })
        } else {
          policies.push({ ...policy, id: 'policy-new', preset: false, customCategories: categories })
        }
        window.gatewayState = { ...window.gatewayState, policies }
        return structuredClone(window.gatewayState)
      },
      DeleteGatewayPolicy: async id => {
        window.deletedPolicyIds.push(id)
        window.gatewayState = {
          ...window.gatewayState,
          policies: window.gatewayState.policies.filter(item => item.id !== id),
        }
        return structuredClone(window.gatewayState)
      },
    }
  })

  // The policy table keeps name, type and mode in separate columns.
  assert.equal(await panel.locator('thead th').count(), 6)
  const presetRow = panel.locator('tr[data-policy-row="ssh-readonly"]')
  const unrestrictedRow = panel.locator('tr[data-policy-row="ssh-unrestricted"]')
  const customRow = panel.locator('tr[data-policy-row="policy-adx"]')
  assert.equal((await presetRow.locator('td').nth(0).innerText()).trim(), 'SSH Read-Only')
  assert.equal((await presetRow.locator('td').nth(1).innerText()).trim(), 'SSH')
  assert.equal((await presetRow.locator('td').nth(2).innerText()).trim(), '有限制')
  assert.match(await presetRow.innerText(), /系统预设/)
  assert.equal((await unrestrictedRow.locator('td').nth(0).innerText()).trim(), 'SSH Unrestricted')
  assert.equal((await unrestrictedRow.locator('td').nth(2).innerText()).trim(), '无限制')
  assert.equal((await customRow.locator('td').nth(0).innerText()).trim(), 'ADX 运维')
  assert.equal((await customRow.locator('td').nth(1).innerText()).trim(), 'SSH')
  assert.equal((await customRow.locator('td').nth(2).innerText()).trim(), '有限制')
  assert.match(await customRow.innerText(), /自定义/)

  const openRowMenu = async row => {
    await row.locator('.provider-row-menu .dropdown-toggle').click()
    await page.locator('.dropdown-menu.show').waitFor()
    return page.locator('.dropdown-menu.show')
  }
  let menu = await openRowMenu(presetRow)
  assert.ok((await menu.innerText()).includes('查看'))
  assert.ok((await menu.innerText()).includes('复制为自定义策略'))
  assert.ok(!(await menu.innerText()).includes('编辑'))
  assert.ok(!(await menu.innerText()).includes('删除'))
  await menu.getByRole('button', { name: '查看', exact: true }).click()
  const editor = page.locator('.remote-editor')
  await editor.waitFor()
  assert.ok((await editor.locator('.policy-notice').innerText()).includes('系统预设只读'))
  assert.equal(await editor.locator('input[type=text]').first().isDisabled(), true)
  assert.equal(await editor.locator('input[type=text]').first().inputValue(), 'SSH Read-Only')
  // Name, type and mode are compacted into one row.
  const metaRow = editor.locator('.policy-meta-row')
  assert.equal(await metaRow.locator('input[type=text]').count(), 1)
  assert.equal(await metaRow.locator('.bootstrap-select-trigger').count(), 2)
  const metaTops = await metaRow.locator('.policy-meta-field').evaluateAll(fields => fields.map(field => field.getBoundingClientRect().top))
  assert.ok(Math.max(...metaTops) - Math.min(...metaTops) <= 2, 'name, type and mode should share one row')
  const renderedSshGroupIds = (await editor.locator('[data-command-group]').evaluateAll(rows => rows.map(row => row.getAttribute('data-command-group')))).sort()
  const expectedSshGroupIds = (await page.evaluate(() => window.gatewayState.readonlyGroups.map(group => group.id))).sort()
  assert.deepEqual(renderedSshGroupIds, expectedSshGroupIds)
  assert.ok(renderedSshGroupIds.includes('process'))
  assert.ok(renderedSshGroupIds.includes('kubernetes'))
  assert.ok(renderedSshGroupIds.includes('sudo_dmesg'))
  assert.match(await editor.locator('[data-command-group="process"]').innerText(), /已启用/)
  assert.match(await editor.locator('[data-command-group="kubernetes"]').innerText(), /已停用/)
  assert.match(await editor.locator('[data-command-group="sudo_dmesg"]').innerText(), /已停用/)
  assert.equal(await editor.locator('[data-command-group] button').count(), 0)
  await editor.getByTestId('copy-preset-policy').click()
  await editor.locator('[data-command-group="process"]').waitFor()
  assert.equal(await editor.locator('input[type=text]').first().isDisabled(), false)
  assert.equal(await editor.locator('input[type=text]').first().inputValue(), 'SSH Read-Only 副本')
  assert.equal(await editor.locator('.remote-category-card [data-policy-category]').count(), 0)
  await editor.getByRole('button', { name: '取消', exact: true }).click()
  await editor.waitFor({ state: 'hidden' })

  // Creating a custom policy normalizes category command lines before saving.
  await panel.locator('.provider-toolbar-actions button').click()
  await editor.locator('[data-command-group="process"] .status-badge').getByText('已启用', { exact: true }).waitFor()
  // The legacy command allowlist mode is no longer offered for new policies.
  await editor.locator('.fields .bootstrap-select-trigger').nth(1).click()
  const modeMenu = page.locator('.bootstrap-select-menu.show')
  await modeMenu.waitFor()
  const modeOptions = await modeMenu.locator('.bootstrap-select-option').allInnerTexts()
  assert.ok(modeOptions.some(text => text.includes('有限制')))
  assert.ok(modeOptions.some(text => text.includes('无限制')))
  assert.ok(!modeOptions.some(text => text.includes('命令白名单')))
  assert.ok(!modeOptions.some(text => text.includes('只读')))
  await modeMenu.locator('.bootstrap-select-option').first().click()
  await editor.locator('input[type=text]').first().fill('ADX 运维 2')
  await editor.getByTestId('add-policy-category').click()
  const dialog = page.locator('.policy-category-dialog')
  await dialog.waitFor()
  await dialog.locator('#policy-category-name').fill('其他')
  await dialog.locator('#policy-category-commands').fill('  curl \n\nagentcore\ncurl\nbad cmd')
  await dialog.getByTestId('confirm-policy-category').click()
  assert.match(await dialog.locator('.policy-category-errors').innerText(), /第 5 行/)
  await dialog.locator('#policy-category-commands').fill('  curl \n\nagentcore\ncurl\nflink')
  assert.match(await dialog.locator('.policy-risk-box').innerText(), /curl/)
  await dialog.getByTestId('confirm-policy-category').click()
  await dialog.waitFor({ state: 'hidden' })
  let categoryRows = editor.locator('.remote-category-card [data-policy-category]')
  assert.equal(await categoryRows.count(), 1)
  assert.match(await categoryRows.first().innerText(), /curl, agentcore, flink/)
  assert.equal(await editor.locator('.remote-category-card .policy-risk-box').count(), 1)
  await editor.getByTestId('add-policy-category').click()
  await dialog.locator('#policy-category-name').fill('Flink 管理命令')
  await dialog.locator('#policy-category-commands').fill('flink')
  await dialog.getByTestId('confirm-policy-category').click()
  await dialog.waitFor({ state: 'hidden' })
  await editor.getByRole('button', { name: '保存', exact: true }).click()
  await editor.waitFor({ state: 'hidden' })
  let saved = await page.evaluate(() => window.savedPolicies)
  assert.equal(saved.length, 1)
  assert.equal(saved[0].id, '')
  assert.equal(saved[0].name, 'ADX 运维 2')
  assert.equal(saved[0].preset, false)
  assert.deepEqual(saved[0].customCategories, [
    { id: '', name: '其他', commands: ['curl', 'agentcore', 'flink'] },
    { id: '', name: 'Flink 管理命令', commands: ['flink'] },
  ])

  // Editing a shared policy preserves category IDs, deletes categories and confirms affected servers.
  menu = await openRowMenu(panel.locator('tr[data-policy-row="policy-adx"]'))
  assert.ok((await menu.innerText()).includes('编辑'))
  await menu.getByRole('button', { name: '编辑', exact: true }).click()
  await editor.waitFor()
  categoryRows = editor.locator('.remote-category-card [data-policy-category]')
  assert.equal(await categoryRows.count(), 4)
  await editor.getByRole('button', { name: '编辑分类 其他' }).click()
  await dialog.waitFor()
  await dialog.locator('#policy-category-name').fill('其他 2')
  await dialog.locator('#policy-category-commands').fill('curl\nagentcore\nkubectl')
  await dialog.getByTestId('confirm-policy-category').click()
  await dialog.waitFor({ state: 'hidden' })
  await editor.getByRole('button', { name: '删除分类 Prometheus 命令' }).click()
  const deleteConfirm = editor.locator('.policy-delete-confirm')
  await deleteConfirm.waitFor()
  assert.match(await deleteConfirm.innerText(), /promtool/)
  assert.match(await deleteConfirm.innerText(), /prometheus/)
  await deleteConfirm.getByTestId('confirm-delete-category').click()
  await deleteConfirm.waitFor({ state: 'hidden' })
  assert.equal(await categoryRows.count(), 3)
  await editor.getByRole('button', { name: '保存', exact: true }).click()
  const shared = editor.locator('.policy-shared-confirm')
  await shared.waitFor()
  assert.match(await shared.innerText(), /2 台服务器/)
  assert.match(await shared.innerText(), /adx-test-server-03/)
  assert.match(await shared.innerText(), /adx-dynamic-gateway/)
  await shared.getByRole('button', { name: '取消', exact: true }).click()
  await shared.waitFor({ state: 'hidden' })
  assert.equal((await page.evaluate(() => window.savedPolicies)).length, 1)
  await editor.getByRole('button', { name: '保存', exact: true }).click()
  await shared.getByTestId('confirm-shared-save').click()
  await editor.waitFor({ state: 'hidden' })
  saved = await page.evaluate(() => window.savedPolicies)
  assert.equal(saved.length, 2)
  const update = saved[1]
  assert.equal(update.id, 'policy-adx')
  assert.equal(update.preset, false)
  assert.deepEqual(update.customCategories, [
    { id: 'cat-other', name: '其他 2', commands: ['curl', 'agentcore', 'kubectl'] },
    { id: 'cat-flink', name: 'Flink 管理命令', commands: ['flink'] },
    { id: 'cat-db', name: 'DB 管理命令', commands: ['mysql', 'redis-cli', 'mongosh'] },
  ])
  // The updated list row remains marked as custom.
  assert.match(await panel.locator('tr[data-policy-row="policy-adx"]').innerText(), /自定义/)

  // SQL policies use the read-only mode and keep read-only operations editable.
  await panel.locator('.provider-toolbar-actions button').click()
  await editor.locator('[data-command-group="process"]').waitFor()
  await editor.locator('.fields .bootstrap-select-trigger').first().click()
  await page.locator('.bootstrap-select-menu.show .bootstrap-select-option').filter({ hasText: 'DB' }).click()
  await editor.locator('[data-command-group="sql_query"]').waitFor()
  assert.equal((await editor.locator('.fields .bootstrap-select-trigger').nth(1).innerText()).trim(), '只读')
  const renderedDbGroupIds = (await editor.locator('[data-command-group]').evaluateAll(rows => rows.map(row => row.getAttribute('data-command-group')))).sort()
  const expectedDbGroupIds = (await page.evaluate(() => window.gatewayState.dbReadonlyGroups.map(group => group.id))).sort()
  assert.deepEqual(renderedDbGroupIds, expectedDbGroupIds)
  assert.ok(renderedDbGroupIds.includes('sql_query'))
  assert.equal(await editor.locator('.remote-combinations input[type=checkbox]').count(), 3)
  assert.equal(await editor.locator('.remote-combinations input[type=checkbox]').first().isDisabled(), false)
  assert.equal(await editor.locator('[data-command-group="sql_query"]').getByRole('button').isDisabled(), false)
  await editor.getByRole('button', { name: '取消', exact: true }).click()
  await editor.waitFor({ state: 'hidden' })

  // Deleting an unused custom policy uses the in-app confirm dialog instead of window.confirm.
  menu = await openRowMenu(panel.locator('tr[data-policy-row="policy-new"]'))
  await menu.getByRole('button', { name: '删除', exact: true }).click()
  const deleteDialog = page.locator('.action-confirm-dialog')
  await deleteDialog.waitFor()
  assert.match(await deleteDialog.innerText(), /ADX 运维 2/)
  await deleteDialog.getByTestId('confirm-gateway-delete').click()
  await deleteDialog.waitFor({ state: 'hidden' })
  assert.deepEqual(await page.evaluate(() => window.deletedPolicyIds), ['policy-new'])
  assert.equal(await panel.locator('tr[data-policy-row="policy-new"]').count(), 0)
})
