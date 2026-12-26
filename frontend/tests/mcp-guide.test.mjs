import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'

const root = fileURLToPath(new URL('../', import.meta.url))
const LOCALES = ['zh-CN', 'zh-HK', 'zh-TW', 'en', 'ru']

function makeTranslator(data) {
  return (path) => {
    let cur = data
    for (const part of path.split('.')) cur = cur?.[part]
    assert.equal(typeof cur, 'string', `missing translation: ${path}`)
    assert.ok(cur.trim().length > 0, `empty translation: ${path}`)
    return cur
  }
}

test('mcp-guide covers all 19 tools across 12 tasks with valid examples and safe read-only isolation', async (t) => {
  const server = await createServer({
    root,
    cacheDir: 'node_modules/.vite-mcp-guide-unit',
    server: { middlewareMode: true, hmr: false },
    appType: 'custom',
  })
  t.after(() => server.close())
  const {
    MCP_GUIDE_GROUPS,
    MCP_GUIDE_TASKS,
    MCP_TOOL_REFERENCE,
    buildSkillReference,
  } = await server.ssrLoadModule('/src/utils/mcp-guide.js')

  const groupTasks = MCP_GUIDE_GROUPS.flatMap(g => g.tasks)
  assert.equal(groupTasks.length, 12)
  assert.equal(Object.keys(MCP_GUIDE_TASKS).length, 12)
  assert.equal(Object.keys(MCP_TOOL_REFERENCE).length, 19)

  const referenced = new Set()
  for (const task of Object.values(MCP_GUIDE_TASKS)) {
    assert.ok(task.steps.length > 0)
    for (const step of task.steps) {
      assert.ok(MCP_TOOL_REFERENCE[step.tool], `task ${task.id} references unknown tool ${step.tool}`)
      referenced.add(step.tool)
    }
  }
  assert.deepEqual([...referenced].sort(), Object.keys(MCP_TOOL_REFERENCE).sort())

  // Every example must only use documented parameter names, and write tools must never default confirmed: true.
  for (const [name, entry] of Object.entries(MCP_TOOL_REFERENCE)) {
    const allowedParams = new Set(entry.params.map(p => p.name))
    for (const key of Object.keys(entry.example || {})) {
      assert.ok(allowedParams.has(key), `${name} example contains unknown param ${key}`)
    }
    if (entry.write) {
      assert.notEqual(entry.example?.confirmed, true, `${name} write example must never default confirmed=true`)
    }
  }

  for (const lang of LOCALES) {
    const data = JSON.parse(readFileSync(new URL(`../src/locales/${lang}.json`, import.meta.url), 'utf8'))
    const t = makeTranslator(data)
    for (const taskId of groupTasks) {
      const res = buildSkillReference(taskId, t)
      assert.equal(res.ok, true, `${lang}:${taskId} buildSkillReference failed: ${res.error}`)
      assert.ok(res.markdown.length > 40)
      assert.doesNotMatch(res.markdown, /Bearer |Authorization|127\.0\.0\.1:18765|PREVIEW-NOT-A-REAL-TOKEN/)
    }
    // Read-only db_schema must not leak execute_query or desktop write tools.
    const dbSchema = buildSkillReference('db_schema', t).markdown
    assert.ok(dbSchema.includes('describe_table'))
    assert.ok(!dbSchema.includes('execute_query'))
    assert.ok(!dbSchema.includes('save_tunnel'))
    // Read-only view_tunnels must not leak write tools.
    const viewTunnels = buildSkillReference('view_tunnels', t).markdown
    assert.ok(viewTunnels.includes('list_tunnels'))
    assert.ok(!viewTunnels.includes('set_tunnel_running'))
    assert.ok(!viewTunnels.includes('save_tunnel'))
  }
})

test('Calling Guide dialog works offline, never reads MCP token JSON, matches preview to clipboard, and handles copy failure', async (t) => {
  const server = await createServer({
    root,
    cacheDir: 'node_modules/.vite-mcp-guide-test',
    server: { host: '127.0.0.1', port: 0, open: false },
  })
  t.after(() => server.close())
  await server.listen()
  const chrome = process.env.SCREENSHOT_CHROME_PATH || '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome'
  const browser = await chromium.launch({ ...(existsSync(chrome) ? { executablePath: chrome } : {}) })
  t.after(() => browser.close())
  const page = await browser.newPage({ viewport: { width: 1024, height: 768 } })
  page.setDefaultTimeout(6000)
  const origin = 'http://127.0.0.1:' + server.httpServer.address().port
  await page.route('**/*', route => new URL(route.request().url()).origin === origin ? route.continue() : route.abort())

  await page.goto(`${origin}/screenshots/index.html?page=gateway&locale=zh-CN`)
  await page.locator('#remote-panel-mcp').waitFor()

  await page.evaluate(() => {
    window.__copied = []
    window.__clipShouldFail = false
    window.__tokenReads = 0
    window.runtime.ClipboardSetText = text => {
      if (window.__clipShouldFail) return false
      window.__copied.push(text)
      return true
    }
    const origGetJson = window.go.main.App.GetGatewayMCPJSON
    window.go.main.App = new Proxy(window.go.main.App, {
      get(target, prop) {
        if (prop === 'GetGatewayMCPJSON') {
          return async (...args) => {
            window.__tokenReads++
            return origGetJson(...args)
          }
        }
        return target[prop]
      },
    })
  })

  // Open Calling Guide from top-level button -> defaults to view_tunnels.
  await page.getByTestId('mcp-guide-trigger').click()
  const dialog = page.locator('dialog.mcp-guide-dialog')
  await dialog.waitFor()
  assert.equal(await dialog.locator('[data-guide-task="view_tunnels"]').getAttribute('aria-current'), 'true')

  // Switch to db_schema, expand Markdown preview, copy and verify exact match & zero secrets.
  await dialog.locator('[data-guide-task="db_schema"]').click()
  await dialog.getByTestId('skill-preview-details').locator('summary').click()
  const previewText = await dialog.getByTestId('skill-preview-text').innerText()
  await dialog.getByTestId('copy-skill-ref').click()
  await page.waitForFunction(() => window.__copied.length === 1)
  assert.equal(await page.evaluate(() => window.__copied[0].trim()), previewText.trim())
  assert.doesNotMatch(previewText, /PREVIEW-NOT-A-REAL-TOKEN|adx-test-server-03|prod-mysql|18765/)

  // Switching tasks clears "Copied" state.
  await dialog.locator('[data-guide-task="ssh_exec"]').click()
  assert.match(await dialog.getByTestId('copy-skill-ref').innerText(), /复制 Skill 参考/)

  // Clipboard failure shows error and auto-expands preview for manual copy.
  await page.evaluate(() => {
    window.__clipShouldFail = true
    if (navigator.clipboard) navigator.clipboard.writeText = async () => { throw new Error('denied') }
    document.execCommand = () => false
  })
  await dialog.getByTestId('copy-skill-ref').click()
  await dialog.locator('.mcp-guide-copy-error').waitFor()
  assert.equal(await dialog.getByTestId('skill-preview-details').getAttribute('open'), '')

  // Escape closes dialog and restores focus to trigger; GetGatewayMCPJSON was never called.
  await page.keyboard.press('Escape')
  await dialog.waitFor({ state: 'hidden' })
  assert.equal(await page.evaluate(() => document.activeElement?.getAttribute('data-testid')), 'mcp-guide-trigger')
  assert.equal(await page.evaluate(() => window.__tokenReads), 0)
})
