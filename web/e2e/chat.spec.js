import { selectModel } from './helpers.js'
import { test, expect } from '@playwright/test'
import http from 'node:http'
import net from 'node:net'
import { mkdtemp, writeFile, mkdir, rm, readFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve, sep, basename } from 'node:path'
import { fileURLToPath } from 'node:url'
import { execFileSync, spawn } from 'node:child_process'

const repo = fileURLToPath(new URL('../../', import.meta.url))
let root, provider, processHandle, origin, output = ''
const upstreamRequests = []

test.beforeAll(async () => {
  test.setTimeout(60000)
  root = await mkdtemp(join(tmpdir(), 'tether-e2e-'))
  const binary = join(root, process.platform === 'win32' ? 'tether.exe' : 'tether')
  execFileSync(process.env.GO || 'go', ['build', '-o', binary, './cmd/tether'], {
    cwd: repo, env: { ...process.env, CGO_ENABLED: '0' }, timeout: 45000,
  })
  provider = http.createServer(async (request, response) => {
    if (request.url === '/v1/models') {
      response.setHeader('Content-Type', 'application/json')
      response.end(JSON.stringify({ data: [{ id: 'echo-a' }, { id: 'echo-b' }] }))
      return
    }
    if (request.url !== '/v1/chat/completions') { response.writeHead(503); response.end(); return }
    let body = ''
    for await (const chunk of request) body += chunk
    const payload = JSON.parse(body)
    upstreamRequests.push(payload)
    const text = payload.messages.at(-1).content
    if (text === 'trigger error') { response.writeHead(500); response.end(); return }
    response.writeHead(200, { 'Content-Type': 'text/event-stream' })
    if (text === 'request a tool' && payload.tools?.length) {
      const frame = tool => response.write(`data: ${JSON.stringify({ choices: [{ delta: { tool_calls: [tool] } }] })}\n\n`)
      frame({ index: 0, id: 'call_browser', type: 'function', function: { name: 'echo_text', arguments: '{"text":' } })
      const timer = setTimeout(() => {
        frame({ index: 0, function: { arguments: '"hello"}' } })
        response.end('data: [DONE]\n\n')
      }, 600)
      response.on('close', () => clearTimeout(timer))
      return
    }
    const token = content => response.write(`data: ${JSON.stringify({ choices: [{ delta: { content } }] })}\n\n`)
    if (text === 'long code sample') {
      token('```text\n' + 'unbroken-code-line-'.repeat(40) + '\n```')
      response.end('data: [DONE]\n\n')
      return
    }
    if (text === 'format sample') {
      token('# A useful answer\n\nRun these commands:\n\n```powershell\nuv run pytest\ngit switch main\n```\n\n```cpp\nint main() { return 0; }\n```\n\n## An essay\n\nA paragraph with **important ideas** and a list.\n\n- First point\n- Second point\n\n<img src="http://example.invalid/leak" onerror="window.__xss=1"><script>window.__xss=1</script>')
      response.end('data: [DONE]\n\n')
      return
    }
    if (text === 'slow background') {
      token('Background start')
      const timer = setTimeout(() => { token(' complete'); response.end('data: [DONE]\n\n') }, 6000)
      response.on('close', () => clearTimeout(timer))
      return
    }
    token(text === 'stop please' ? 'Partial text' : 'Hello')
    if (text === 'stop please') return
    const timer = setTimeout(() => { token(' world'); response.end('data: [DONE]\n\n') }, 1000)
    response.on('close', () => clearTimeout(timer))
  })
  await new Promise(resolve => provider.listen(0, '127.0.0.1', resolve))
  const endpoint = `http://127.0.0.1:${provider.address().port}`
  const home = join(root, 'home')
  await mkdir(home)
  await writeFile(join(home, 'config.yaml'), `tool_support:\n  fixture/echo-a: true\nproviders:\n  ollama: ""\n  lmstudio: ""\n  llamacpp: ""\n  localai: ""\n  textgen: ""\n  koboldcpp: ""\n  tabbyapi: ""\n  custom:\n    - name: fixture\n      url: ${endpoint}\n    - name: offline\n      url: ${endpoint}/offline\n`)
  await mkdir(join(home, 'skills', 'example-echo'), { recursive: true })
  await writeFile(join(home, 'skills', 'example-echo', 'skill.yaml'), await readFile(join(repo, 'skills', 'example-echo', 'skill.yaml')))
  await mkdir(join(home, 'skills', 'tool-preview'))
  await writeFile(join(home, 'skills', 'tool-preview', 'skill.yaml'), 'name: tool-preview\ndescription: Preview tool requests\ntools:\n  - name: echo_text\n    description: Echo text\n    parameters:\n      type: object\n      properties:\n        text:\n          type: string\nrunner: none\n')
  const listener = net.createServer()
  await new Promise(resolve => listener.listen(0, '127.0.0.1', resolve))
  const address = `127.0.0.1:${listener.address().port}`
  await new Promise(resolve => listener.close(resolve))
  origin = `http://${address}`
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('TETHER_')))
  processHandle = spawn(binary, ['--listen', address], { cwd: root, env: { ...env, TETHER_HOME: home, TETHER_DEV: '0' }, windowsHide: true })
  processHandle.stdout.on('data', chunk => { output += chunk })
  processHandle.stderr.on('data', chunk => { output += chunk })
  for (let attempt = 0; attempt < 100; attempt++) {
    try { if ((await fetch(`${origin}/api/health`)).ok) return } catch {}
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  throw new Error(`Tether did not become ready: ${output}`)
})

test.afterAll(async () => {
  if (processHandle && processHandle.exitCode === null) {
    const exited = new Promise(resolve => processHandle.once('exit', resolve))
    processHandle.kill()
    await exited
  }
  if (provider) { provider.closeAllConnections(); await new Promise(resolve => provider.close(resolve)) }
  // Recursive cleanup is restricted to this test's verified temporary directory.
  if (root && resolve(root).startsWith(resolve(tmpdir()) + sep) && basename(root).startsWith('tether-e2e-')) {
    await rm(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  }
})

test('5.1–5.6: models, selection, incremental chat, switching, refresh and origin isolation', async ({ page }) => {
  const network = []
  const errors = []
  page.on('request', request => network.push(request.url()))
  page.on('pageerror', error => errors.push(error.message))
  await page.goto(origin)
  await expect(page.getByRole('button', { name: 'Model', exact: true })).toContainText('echo-a')
  await expect(page.getByRole('region', { name: 'Provider status' }).getByText('Ready', { exact: true })).toBeVisible()
  await expect(page.getByText('Unavailable', { exact: true })).toBeVisible()
  const created = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/echo-a')
  const first = await (await created).json()
  expect(first.title).toBe('New chat')
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  await page.getByLabel('Message', { exact: true }).fill('hello')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  const assistant = page.getByRole('article', { name: 'assistant message' })
  await expect(assistant.getByText('Hello', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Stop response' })).toBeVisible()
  await expect(assistant.getByText('Hello world', { exact: true })).toBeVisible()
  await expect(page.getByRole('button', { name: 'Stop response' })).toHaveCount(0)
  const titledChat = page.getByRole('navigation', { name: 'Conversations' }).getByRole('button', { name: 'hello fixture/echo-a', exact: true })
  await expect(titledChat.locator('span')).toHaveText('hello')
  await expect(titledChat.locator('small')).toHaveText('fixture/echo-a')
  expect(upstreamRequests.at(-1).model).toBe('echo-a')
  expect(upstreamRequests.at(-1).messages.filter(message => message.role === 'system')).toEqual([])
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'hello fixture/echo-a', exact: true }).click()
  await expect(page.getByRole('article', { name: 'user message' }).getByText('hello', { exact: true })).toBeVisible()
  await expect(page.getByRole('article', { name: 'assistant message' }).getByText('Hello world', { exact: true })).toBeVisible()
  const switched = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/echo-b')
  const second = await (await switched).json()
  expect(second.id).not.toBe(first.id)
  expect(second.model_id).toBe('fixture/echo-b')
  await expect(page.getByRole('navigation', { name: 'Conversations' }).locator('button.conversation')).toHaveCount(2)
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'hello fixture/echo-a', exact: true }).click()
  await expect(assistant.getByText('Hello world', { exact: true })).toBeVisible()
  expect((await (await page.request.get(`${origin}/api/conversations/${first.id}`)).json()).conversation.model_id).toBe('fixture/echo-a')
  expect(network.filter(url => new URL(url).origin !== origin)).toEqual([])
  expect(errors).toEqual([])
  await page.screenshot({ path: join(repo, '.tether', 'phase5-chat.png'), fullPage: true })
})

test('theme follows system initially, toggles by keyboard and persists across refresh', async ({ browser }) => {
  const context = await browser.newContext({ colorScheme: 'dark' })
  const page = await context.newPage()
  try {
    await page.goto(origin)
    const toggle = page.getByRole('button', { name: 'Dark theme', exact: true })
    await expect(toggle).toHaveAttribute('aria-pressed', 'true')
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
    await page.screenshot({ path: join(repo, '.tether', 'theme-dark.png'), fullPage: true })
    await page.getByRole('button', { name: 'Light theme', exact: true }).focus()
    await page.keyboard.press('Space')
    await expect(toggle).toHaveAttribute('aria-pressed', 'false')
    await expect(page.locator('html')).toHaveAttribute('data-theme', 'light')
    await page.reload()
    await expect(toggle).toHaveAttribute('aria-pressed', 'false')
    await page.screenshot({ path: join(repo, '.tether', 'theme-light.png'), fullPage: true })
    expect(await page.evaluate(() => localStorage.getItem('tether.theme'))).toBe('light')
  } finally { await context.close() }
})

test('provider failure and stopped responses retain usable persisted history', async ({ page }) => {
  await page.goto(origin)
  await selectModel(page, 'fixture/echo-a')
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  await input.fill('trigger error')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('alert')).toContainText('HTTP 500')
  await expect(input).toBeEnabled()
  await input.fill('stop please')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByText('Partial text', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Stop response' }).click()
  await expect(input).toBeEnabled()
  expect(upstreamRequests.at(-1).messages.some(message => message.role === 'system' && message.content.includes('repeat'))).toBe(false)
  await page.reload()
  await page.getByRole('button', { name: 'trigger error fixture/echo-a', exact: true }).click()
  await expect(page.getByText('Partial text', { exact: true })).toBeVisible()
  await expect(page.getByText('Incomplete response', { exact: true })).toHaveCount(2)
})

test('7.2–7.5: slash interception, visible tool requests/results, durable refresh and unknown-capability fallback', async ({ page }) => {
  const network = []
  const errors = []
  page.on('request', request => network.push(request.url()))
  page.on('pageerror', error => errors.push(error.message))
  await page.goto(origin)
  await selectModel(page, 'fixture/echo-a')
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  await input.fill('/echo hello')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' }).getByText('Hello world', { exact: true })).toBeVisible()
  await expect(input).toBeEnabled()
  expect(upstreamRequests.at(-1).messages.at(-1).content).toBe('hello')
  expect(upstreamRequests.at(-1).messages.some(message => message.role === 'system' && message.content.includes('invoked skill'))).toBe(true)
  expect(upstreamRequests.at(-1).tools[0].type).toBe('function')
  expect(upstreamRequests.at(-1).tools[0].function.name).toBe('echo_text')
  await input.fill('request a tool')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  const call = page.getByRole('region', { name: 'Tool call echo_text' })
  await expect(call).toBeVisible()
  await expect(page.getByRole('button', { name: 'Stop response' })).toBeVisible()
  await expect(call.locator('pre')).toContainText('hello')
  await expect(page.getByRole('article', { name: 'tool message' })).toContainText('Tool execution is not enabled in this version.')
  await expect(input).toBeEnabled()
  await page.reload()
  await page.getByRole('button', { name: '/echo hello fixture/echo-a', exact: true }).click()
  await expect(call.locator('pre')).toContainText('hello')
  await expect(page.getByRole('article', { name: 'tool message' })).toContainText('Tool execution is not enabled in this version.')
  await page.screenshot({ path: join(repo, '.tether', 'phase7-tools.png'), fullPage: true })
  await selectModel(page, 'fixture/echo-b')
  await expect(input).toBeEnabled()
  await input.fill('request a tool')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' }).getByText('Hello world', { exact: true })).toBeVisible()
  await expect(input).toBeEnabled()
  expect(upstreamRequests.at(-1).tools).toBeUndefined()
  await expect(page.getByRole('region', { name: 'Tool call echo_text' })).toHaveCount(0)
  expect(network.filter(url => new URL(url).origin !== origin)).toEqual([])
  expect(errors).toEqual([])
})

test('background replies stay with their chat while navigating, and individual deletion removes history', async ({ page }) => {
  await page.request.delete(`${origin}/api/conversations`)
  await page.goto(origin)
  const firstCreated = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/echo-a')
  const first = await (await firstCreated).json()
  await page.getByLabel('Message', { exact: true }).fill('slow background')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByText('Background start', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: '+ New chat', exact: true }).click()
  await expect(page.getByRole('article')).toHaveCount(0)
  const secondCreated = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/echo-b')
  const second = await (await secondCreated).json()
  await page.getByLabel('Message', { exact: true }).fill('hello from second')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello world')
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  await page.getByLabel('Message', { exact: true }).fill('unsent second draft')
  const firstRow = page.locator('.conversation-row').filter({ hasText: 'slow background' })
  const secondRow = page.locator('.conversation-row').filter({ hasText: 'hello from second' })
  await firstRow.locator('.conversation').click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Background start')
  await secondRow.locator('.conversation').click()
  await expect(page.getByLabel('Message', { exact: true })).toHaveValue('unsent second draft')
  await expect(page.getByRole('article', { name: 'assistant message' })).not.toContainText('Background')
  await expect.poll(async () => (await (await page.request.get(`${origin}/api/conversations/${first.id}`)).json()).messages.at(-1).content, { timeout: 12000 }).toBe('Background start complete')
  await firstRow.locator('.conversation').click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Background start complete')
  await firstRow.getByRole('button', { name: 'Delete slow background', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete chat', exact: true }).click()
  await expect(firstRow).toHaveCount(0)
  expect((await page.request.get(`${origin}/api/conversations/${first.id}`)).status()).toBe(404)
  expect((await (await page.request.get(`${origin}/api/conversations/${second.id}`)).json()).messages).toHaveLength(2)
})

test('formatted code and essays copy exactly, Markdown is sanitized, and theme reaches scroll surfaces', async ({ page, context }) => {
  await page.request.delete(`${origin}/api/conversations`)
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const external = []
  page.on('request', request => { if (new URL(request.url()).origin !== origin) external.push(request.url()) })
  await page.goto(origin)
  await selectModel(page, 'fixture/echo-a')
  await page.getByLabel('Message', { exact: true }).fill('format sample')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('heading', { name: 'A useful answer' })).toBeVisible()
  await expect(page.getByRole('heading', { name: 'An essay' })).toBeVisible()
  const code = page.getByRole('region', { name: 'powershell code block' })
  await code.getByRole('button', { name: 'Copy powershell code' }).click()
  expect((await page.evaluate(() => navigator.clipboard.readText())).replace(/\r\n/g, '\n')).toBe('uv run pytest\ngit switch main')
  await page.getByRole('button', { name: 'Copy response', exact: true }).click()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toContain('A paragraph with **important ideas**')
  await expect(page.locator('.formatted-message img, .formatted-message script')).toHaveCount(0)
  expect(await page.evaluate(() => window.__xss)).toBeUndefined()
  expect(external).toEqual([])
  await page.getByRole('button', { name: 'Dark theme', exact: true }).click()
  await page.getByRole('button', { name: 'Model', exact: true }).click()
  await expect(page.getByRole('listbox')).toBeVisible()
  const colors = await page.evaluate(() => ({ menu: getComputedStyle(document.querySelector('.model-options')).backgroundColor, surface: getComputedStyle(document.querySelector('.composer')).backgroundColor, scroll: getComputedStyle(document.querySelector('.messages')).scrollbarColor }))
  expect(colors.menu).toBe(colors.surface)
  expect(colors.scroll).not.toBe('auto')
  await page.screenshot({ path: join(repo, '.tether', 'formatted-chat-dark.png'), fullPage: true })
  await page.keyboard.press('Escape')
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(0)
  expect(await page.evaluate(() => localStorage.getItem('tether.conversation'))).toBeNull()
})

test('clear all confirms intent, cancels background responses, and removes old inference context', async ({ page }) => {
  await page.request.delete(`${origin}/api/conversations`)
  await page.goto(origin)
  const created = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/echo-a')
  const old = await (await created).json()
  await page.getByLabel('Message', { exact: true }).fill('slow background')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByText('Background start', { exact: true })).toBeVisible()
  await page.getByRole('button', { name: 'Clear all chats', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Cancel', exact: true }).click()
  expect((await page.request.get(`${origin}/api/conversations/${old.id}`)).ok()).toBe(true)
  await page.getByRole('button', { name: 'Clear all chats', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete all chats', exact: true }).click()
  await expect(page.locator('.conversation-row')).toHaveCount(0)
  await expect(page.getByRole('article')).toHaveCount(0)
  expect((await page.request.get(`${origin}/api/conversations/${old.id}`)).status()).toBe(404)
  await page.getByLabel('Message', { exact: true }).fill('a fresh request')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello world')
  expect(upstreamRequests.at(-1).messages).toEqual([{ role: 'user', content: 'a fresh request' }])
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(0)
  expect((await page.request.get(`${origin}/api/conversations/${old.id}`)).status()).toBe(404)
})

test('calm design keeps chat, stop, tools, persistence and readable tokens in both themes', async ({ page }) => {
  test.setTimeout(60000)
  await page.goto(origin)
  for (const theme of ['light', 'dark']) {
    await page.getByRole('button', { name: `${theme === 'light' ? 'Light' : 'Dark'} theme`, exact: true }).click()
    await selectModel(page, 'fixture/echo-a')
    const input = page.getByLabel('Message', { exact: true })
    await input.fill('first line')
    await input.press('Shift+Enter')
    await expect(input).toHaveValue('first line\n')
    await input.fill('format sample')
    await input.press('Enter')
    await expect(page.getByRole('heading', { name: 'An essay' })).toBeVisible()
    await expect(input).toBeEnabled()
    // Check the palette actually used in the page, including code backgrounds.
    const appearance = await page.evaluate(async () => {
      await document.fonts.ready
      const styles = getComputedStyle(document.documentElement)
      const color = name => styles.getPropertyValue(`--${name}`).trim()
      const luminance = hex => {
        if (hex.length === 4) hex = '#' + [...hex.slice(1)].map(char => char + char).join('')
        const rgb = hex.slice(1).match(/../g).map(value => parseInt(value, 16) / 255).map(value => value <= .04045 ? value / 12.92 : ((value + .055) / 1.055) ** 2.4)
        return rgb[0] * .2126 + rgb[1] * .7152 + rgb[2] * .0722
      }
      const contrast = (a, b) => { const x = luminance(color(a)), y = luminance(color(b)); return (Math.max(x, y) + .05) / (Math.min(x, y) + .05) }
      return {
        ratios: [['text', 'bg'], ['text', 'bubble'], ['muted', 'side'], ['muted', 'code'], ['text2', 'active'], ['codeText', 'code'], ['onAccent', 'accent']].map(([a, b]) => contrast(a, b)),
        fonts: [...document.fonts].filter(font => font.status === 'loaded').map(font => font.family.replace(/["']/g, '')),
        sidebar: document.querySelector('aside').getBoundingClientRect().width,
        composer: document.querySelector('.composer').getBoundingClientRect().width,
      }
    })
    expect(Math.min(...appearance.ratios)).toBeGreaterThanOrEqual(4.5)
    expect(appearance.fonts).toContain('Inter')
    expect(appearance.fonts).toContain('JetBrains Mono')
    expect(appearance.sidebar).toBe(252)
    expect(appearance.composer).toBeLessThanOrEqual(700)
    await page.waitForTimeout(180) // Let the subtle hover/theme transition finish before visual QA.
    await page.screenshot({ path: join(repo, '.tether', `calm-chat-${theme}.png`), fullPage: true })
    await selectModel(page, 'fixture/echo-b')
    await expect(page.getByRole('article')).toHaveCount(0)
    await input.fill('stop please')
    await input.press('Enter')
    await expect(page.getByText('Partial text', { exact: true })).toBeVisible()
    await page.getByRole('button', { name: 'Stop response', exact: true }).click()
    await expect(page.getByText('Incomplete response', { exact: true })).toBeVisible()
    await selectModel(page, 'fixture/echo-a')
    await input.fill('/echo calm trial')
    await input.press('Enter')
    await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello world')
    expect(upstreamRequests.at(-1).messages.at(-1).content).toBe('calm trial')
    await input.fill('request a tool')
    await input.press('Enter')
    await expect(page.getByRole('region', { name: 'Tool call echo_text' })).toBeVisible()
    await expect(page.getByRole('article', { name: 'tool message' })).toBeVisible()
    await expect(input).toBeEnabled()
    await page.reload()
    await expect(page.getByRole('article')).toHaveCount(0)
    await expect(page.locator('html')).toHaveAttribute('data-theme', theme)
    await page.locator('.conversation').filter({ hasText: '/echo calm trial' }).first().click()
    await expect(page.getByRole('article', { name: 'tool message' })).toBeVisible()
  }
})

test('narrow drawer is keyboard accessible and themed without horizontal layout overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(origin)
  for (const theme of ['light', 'dark']) {
    await page.getByRole('button', { name: `${theme === 'light' ? 'Light' : 'Dark'} theme`, exact: true }).click()
    const toggle = page.getByRole('button', { name: 'Open chat sidebar', exact: true })
    await expect(page.getByRole('complementary', { name: 'Chat sidebar' })).toBeHidden()
    await toggle.click()
    await expect(page.getByRole('complementary', { name: 'Chat sidebar' })).toBeVisible()
    await expect(page.getByRole('button', { name: 'Close chat sidebar', exact: true })).toBeFocused()
    await page.waitForTimeout(180)
    await page.screenshot({ path: join(repo, '.tether', `calm-drawer-${theme}.png`), fullPage: true })
    await page.keyboard.press('Escape')
    await expect(toggle).toBeFocused()
    expect(await toggle.evaluate(element => getComputedStyle(element).outlineWidth)).toBe('2px')
    await toggle.click()
    await page.getByRole('button', { name: '+ New chat', exact: true }).click()
    await expect(page.getByRole('article')).toHaveCount(0)
    await expect(toggle).toHaveAttribute('aria-expanded', 'false')
    const input = page.getByLabel('Message', { exact: true })
    await input.fill('format sample')
    await input.press('Enter')
    await expect(page.getByRole('heading', { name: 'An essay' })).toBeVisible()
    await expect(input).toBeEnabled()
    await page.screenshot({ path: join(repo, '.tether', `calm-mobile-${theme}.png`), fullPage: true })
  }
  await page.setViewportSize({ width: 320, height: 640 })
  const input = page.getByLabel('Message', { exact: true })
  await input.fill('long code sample')
  await input.press('Enter')
  const code = page.getByRole('region', { name: 'text code block' }).locator('pre')
  await expect(code).toBeVisible()
  await expect(code).toHaveText('unbroken-code-line-'.repeat(40))
  const overflow = await code.evaluate(element => ({ scrolls: element.scrollWidth > element.clientWidth, mode: getComputedStyle(element).overflowX }))
  expect(overflow).toEqual({ scrolls: true, mode: 'auto' })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.getByRole('button', { name: 'Model', exact: true }).click()
  const menu = await page.getByRole('listbox').boundingBox()
  expect(menu.x).toBeGreaterThanOrEqual(0)
  expect(menu.x + menu.width).toBeLessThanOrEqual(320)
})
