import assert from 'node:assert/strict'
import { test } from 'node:test'
import { chromium } from 'playwright'
import { createServer } from 'vite'

const root = new URL('..', import.meta.url).pathname

test('bootstrap select preserves values, keyboard, focus, and placement', { timeout: 120000 }, async () => {
  const server = await createServer({
    root,
    server: { host: '127.0.0.1', port: 0 },
  })
  const browser = await chromium.launch({ headless: true })
  try {
    await server.listen()
    const port = server.httpServer.address().port
    const page = await browser.newPage({ viewport: { width: 480, height: 600 } })
    page.setDefaultTimeout(60000)
    const errors = []
    page.on('pageerror', error => errors.push(String(error)))
    page.on('console', message => { if (message.type() === 'error') errors.push(message.text()) })
    await page.goto(`http://127.0.0.1:${port}/tests/select-harness.html`)
    const trigger = page.locator('#demo')
    await trigger.waitFor()
    assert.equal(await trigger.innerText(), 'zero')
    assert.notEqual(await trigger.getAttribute('data-missing'), 'true')

    await page.evaluate(() => window.__set('0'))
    assert.equal(await trigger.innerText(), 'zero-str')
    await page.evaluate(() => window.__set(''))
    assert.equal(await trigger.innerText(), 'empty')
    await page.evaluate(() => window.__set('missing'))
    assert.equal(await trigger.getAttribute('data-missing'), 'true')
    assert.equal(await trigger.getAttribute('aria-required'), 'true')
    await page.evaluate(() => window.__set(0))
    assert.equal(await trigger.innerText(), 'zero')

    await trigger.click()
    const menu = page.locator('.bootstrap-select-menu')
    await menu.waitFor()
    await menu.getByRole('option', { name: 'zero', exact: true }).click()
    assert.equal(await page.evaluate(() => window.__updates()), 0)
    assert.equal(await page.evaluate(() => window.__value()), 0)

    await trigger.click()
    await menu.getByRole('option', { name: 'alpha' }).click({ force: true })
    assert.equal(await page.evaluate(() => window.__value()), 0)
    await menu.getByRole('option', { name: 'zulu' }).click()
    assert.equal(await page.evaluate(() => window.__value()), 'z')
    assert.equal(await page.evaluate(() => window.__updates()), 1)

    await page.evaluate(() => window.__options([
      { value: 'first', label: 'first' },
      { value: 'z', label: 'zulu' },
      { value: 0, label: 'zero' },
    ]))
    assert.equal(await trigger.innerText(), 'zulu')
    assert.equal(await page.evaluate(() => window.__value()), 'z')

    await trigger.focus()
    await page.keyboard.press('ArrowDown')
    await menu.waitFor()
    await page.waitForFunction(() => document.activeElement?.getAttribute('role') === 'option')
    await page.keyboard.press('End')
    assert.equal(await page.evaluate(() => document.activeElement.textContent), 'zero')
    await page.keyboard.press('Home')
    assert.match(await page.evaluate(() => document.activeElement.textContent), /first/)
    await page.keyboard.press('z')
    assert.match(await page.evaluate(() => document.activeElement.textContent), /zulu/)
    await page.keyboard.press('Escape')
    assert.equal(await trigger.getAttribute('aria-expanded'), 'false')
    assert.equal(await page.evaluate(() => document.activeElement.id), 'demo')
    await page.keyboard.press('Escape')
    assert.equal(await trigger.getAttribute('aria-expanded'), 'false')

    await trigger.click()
    await menu.waitFor()
    await page.mouse.click(20, 520)
    await menu.waitFor({ state: 'hidden' })

    await page.setViewportSize({ width: 480, height: 220 })
    await page.evaluate(() => { document.getElementById('spacer').style.height = '160px' })
    await trigger.click()
    await menu.waitFor()
    const placement = await menu.evaluate(el => ({ top: el.style.top, bottom: el.style.bottom }))
    assert.equal(placement.top, 'auto')
    assert.notEqual(placement.bottom, 'auto')
    await page.keyboard.press('Escape')

    await page.setViewportSize({ width: 480, height: 600 })
    await page.evaluate(() => { document.getElementById('spacer').style.height = '0px' })
    await page.evaluate(() => window.__set('a'))
    await page.evaluate(() => window.__options([
      { value: 'a', label: 'adx-jumper', description: '192.0.2.18:22' },
      { value: 'b', label: 'long-host', description: 'ipv6-long-host-name-for-display.internal.example.com:2222' },
      { value: 'c', label: 'staging-server', description: '[2001:db8:85a3::8a2e:370:7334]:22' },
      { value: 'd', label: 'four' }, { value: 'e', label: 'five' }, { value: 'f', label: 'six' },
      { value: 'g', label: 'seven' }, { value: 'h', label: 'eight' }, { value: 'i', label: 'nine' },
    ]))
    await trigger.click()
    await menu.waitFor()
    const metrics = await page.evaluate(() => {
      const trigger = document.getElementById('demo')
      const menu = document.querySelector('.bootstrap-select-menu')
      const options = [...menu.querySelectorAll('.bootstrap-select-option')]
      const rect = trigger.getBoundingClientRect()
      const menuStyle = getComputedStyle(menu)
      const selected = options[0]
      const selectedStyle = getComputedStyle(selected)
      const checkStyle = getComputedStyle(selected.querySelector('.bootstrap-select-check'), '::before')
      const triggerStyle = getComputedStyle(trigger)
      return {
        triggerHeight: rect.height,
        triggerRadius: triggerStyle.borderRadius,
        triggerBottom: rect.bottom,
        menuTop: menu.getBoundingClientRect().top,
        menuRadius: menuStyle.borderRadius,
        menuPadding: menuStyle.paddingTop,
        menuHeight: menu.clientHeight,
        menuScrollHeight: menu.scrollHeight,
        menuBottom: menu.getBoundingClientRect().top + menu.clientTop + menu.clientHeight,
        heights: options.map(option => option.offsetHeight),
        itemBounds: options.map(option => ({ top: option.getBoundingClientRect().top, bottom: option.getBoundingClientRect().bottom })),
        selectedBg: selectedStyle.backgroundColor,
        selectedColor: selectedStyle.color,
        checkContent: checkStyle.content,
        checkColor: checkStyle.color,
        longDescription: options[1].querySelector('.bootstrap-select-desc').textContent,
        ipv6Description: options[2].querySelector('.bootstrap-select-desc').textContent,
        lastBottom: options.at(-1).getBoundingClientRect().bottom,
      }
    })
    assert.equal(metrics.triggerHeight, 32)
    assert.equal(metrics.triggerRadius, '5px')
    assert.equal(metrics.menuRadius, '5px')
    assert.equal(metrics.menuPadding, '3px')
    assert.ok(Math.abs(metrics.menuTop - metrics.triggerBottom - 4) <= 1)
    assert.equal(metrics.heights[0], 40)
    assert.equal(metrics.heights[1], 40)
    assert.equal(metrics.heights[3], 30)
    assert.ok(metrics.menuHeight <= 240)
    assert.ok(metrics.menuScrollHeight > metrics.menuHeight, 'menu should scroll when options exceed max height')
    const whole = metrics.itemBounds.filter(item => item.bottom <= metrics.menuBottom + 0.5).length
    assert.ok(whole > 0 && whole < metrics.heights.length)
    assert.ok(metrics.itemBounds[whole].top >= metrics.menuBottom - 0.5, 'menu must not cut an option in half')
    assert.equal(metrics.checkContent, '"✓"')
    assert.notEqual(metrics.selectedBg, 'rgba(0, 0, 0, 0)')
    assert.notEqual(metrics.selectedColor, 'rgb(255, 255, 255)')
    assert.notEqual(metrics.checkColor, metrics.selectedColor)
    assert.match(metrics.longDescription, /…/)
    assert.ok(metrics.longDescription.endsWith(':2222'))
    assert.ok(metrics.ipv6Description.endsWith(']:22'))
    await page.keyboard.press('Escape')

    await page.evaluate(() => window.__hide())
    await page.evaluate(() => window.dispatchEvent(new Event('scroll')))
    assert.deepEqual(errors, [])
    assert.equal(await page.locator('#demo').count(), 0)
  } finally {
    await browser.close()
    await server.close()
  }
})
