import { selectModel } from './helpers.js'
import { officeFixture } from './office-fixtures.js'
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
      response.end(JSON.stringify({ data: [{ id: 'echo-a' }, { id: 'echo-b' }, { id: 'llava-fixture' }] }))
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
  const titledChat = page.getByRole('navigation', { name: 'Conversations' }).getByRole('button', { name: 'hello', exact: true })
  await expect(titledChat.locator('span')).toHaveText('hello')
  await expect(titledChat).toHaveAttribute('title', 'fixture/echo-a')
  expect(upstreamRequests.at(-1).model).toBe('echo-a')
  expect(upstreamRequests.at(-1).messages.filter(message => message.role === 'system')).toEqual([])
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'hello', exact: true }).click()
  await expect(page.getByRole('article', { name: 'user message' }).getByText('hello', { exact: true })).toBeVisible()
  await expect(page.getByRole('article', { name: 'assistant message' }).getByText('Hello world', { exact: true })).toBeVisible()
  const switched = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/echo-b')
  const second = await (await switched).json()
  expect(second.id).not.toBe(first.id)
  expect(second.model_id).toBe('fixture/echo-b')
  await expect(page.getByRole('navigation', { name: 'Conversations' }).locator('button.conversation')).toHaveCount(2)
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'hello', exact: true }).click()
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
  await page.getByRole('button', { name: 'trigger error', exact: true }).click()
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
  await page.getByRole('button', { name: '/echo hello', exact: true }).click()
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
  await firstRow.hover()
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
    const refreshed = page.waitForResponse(response => response.url() === `${origin}/api/models`)
    await page.getByRole('button', { name: 'Refresh models', exact: true }).click()
    expect((await refreshed).ok()).toBe(true)
    await page.getByRole('button', { name: '+ New chat', exact: true }).click()
    await expect(page.getByRole('article')).toHaveCount(0)
    const title = `delete trial ${theme}`
    await input.fill(title)
    await input.press('Enter')
    await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello world')
    await expect(input).toBeEnabled()
    const row = page.locator('.conversation-row').filter({ has: page.getByRole('button', { name: title, exact: true }) })
    await row.hover()
    await row.getByRole('button', { name: `Delete ${title}`, exact: true }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete chat', exact: true }).click()
    await expect(row).toHaveCount(0)
    await page.getByRole('button', { name: 'Clear all chats', exact: true }).click()
    await page.getByRole('dialog').getByRole('button', { name: 'Delete all chats', exact: true }).click()
    await expect(page.locator('.conversation-row')).toHaveCount(0)
    await expect(page.getByRole('article')).toHaveCount(0)
  }
})

test('narrow drawer is keyboard accessible and themed without horizontal layout overflow', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 })
  await page.goto(origin)
  for (const theme of ['light', 'dark']) {
    await page.getByRole('button', { name: 'Open chat sidebar', exact: true }).click()
    await page.getByRole('button', { name: `${theme === 'light' ? 'Light' : 'Dark'} theme`, exact: true }).click()
    await page.keyboard.press('Escape')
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
  await expect(input).toBeEnabled()
  await expect.poll(() => code.evaluate(element => ({ scrolls: element.scrollWidth > element.clientWidth, mode: getComputedStyle(element).overflowX }))).toEqual({ scrolls: true, mode: 'auto' })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.getByRole('button', { name: 'Model', exact: true }).click()
  const menu = await page.getByRole('listbox').boundingBox()
  expect(menu.x).toBeGreaterThanOrEqual(0)
  expect(menu.x + menu.width).toBeLessThanOrEqual(320)
})

test('M2 text uploads preserve drafts, show status/preview, persist, and stay with their conversation', async ({ page }) => {
  await page.goto(origin)
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  await input.fill('What is the project codename?')
  const created = page.waitForResponse(response => response.url() === `${origin}/api/conversations` && response.request().method() === 'POST')
  let releaseUpload
  const gate = new Promise(resolve => { releaseUpload = resolve })
  await page.route('**/api/conversations/*/attachments', async route => {
    if (route.request().method() === 'POST') await gate
    await route.continue()
  })
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('The project codename is ORCHID.\nA second line.') })
  const conversation = await (await created).json()
  await expect(page.getByRole('button', { name: 'Send', exact: true })).toBeDisabled()
  await expect(page.getByText('Preparing attachments… You can send when they are ready.')).toBeVisible()
  releaseUpload()
  const chip = page.getByRole('listitem', { name: 'Attachment notes.txt', exact: true })
  await expect(chip.getByRole('status')).toHaveText('Ready')
  await expect(input).toHaveValue('What is the project codename?')
  await chip.getByText('View extracted text').click()
  await expect(chip.locator('pre')).toHaveText('The project codename is ORCHID.\nA second line.')
  await page.getByRole('button', { name: 'Dark theme', exact: true }).click()
  await page.screenshot({ path: join(repo, '.tether', 'm2-attachments-dark.png'), fullPage: true })
  await page.getByRole('button', { name: 'Send', exact: true }).click()
  await expect(input).toBeEnabled()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello')
  const payload = upstreamRequests.at(-1)
  expect(payload.messages.filter(message => message.content.includes('ORCHID'))).toHaveLength(1)
  expect(payload.messages.find(message => message.content.includes('ORCHID')).role).toBe('user')
  expect(payload.messages.find(message => message.content.includes('ORCHID')).content).toContain('[Attachment: notes.txt')
  expect(payload.messages.at(-1).content).toBe('What is the project codename?')
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'What is the project codename?', exact: true }).click()
  await expect(chip.getByRole('status')).toHaveText('Ready')
  await selectModel(page, 'fixture/echo-b')
  await expect(chip).toHaveCount(0)
  const original = await (await page.request.get(`${origin}/api/conversations/${conversation.id}/attachments`)).json()
  expect(original.attachments).toHaveLength(1)
  await page.getByRole('button', { name: 'What is the project codename?', exact: true }).click()
  await expect(chip).toBeVisible()
  await chip.getByRole('button', { name: 'Remove attachment notes.txt', exact: true }).click()
  await expect(chip).toHaveCount(0)
  await input.fill('A later message without the file')
  await input.press('Enter')
  await expect(page.getByRole('article', { name: 'assistant message' })).toHaveCount(2)
  await expect(input).toBeEnabled()
  expect(upstreamRequests.at(-1).messages.some(message => message.content.includes('ORCHID'))).toBe(false)
})

function browserPDFFixture() {
  const objects = [
    '<< /Type /Catalog /Pages 2 0 R >>',
    '<< /Type /Pages /Count 2 /Kids [3 0 R 5 0 R] >>',
    '<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> /Contents 4 0 R >>',
    '',
    '<< /Type /Page /Parent 2 0 R /Resources << /Font << /F1 << /Type /Font /Subtype /Type1 /BaseFont /Helvetica >> >> >> /Contents 6 0 R >>',
    '',
  ]
  for (const [index, text] of [[3, 'PDF page one: ORCHID'], [5, 'PDF page two: VIOLET']]) {
    const stream = `BT /F1 12 Tf (${text}) Tj ET`
    objects[index] = `<< /Length ${Buffer.byteLength(stream)} >>\nstream\n${stream}\nendstream`
  }
  let pdf = '%PDF-1.4\n'
  const offsets = [0]
  objects.forEach((object, index) => { offsets.push(Buffer.byteLength(pdf)); pdf += `${index + 1} 0 obj\n${object}\nendobj\n` })
  const xref = Buffer.byteLength(pdf)
  pdf += `xref\n0 ${offsets.length}\n0000000000 65535 f \n`
  pdf += offsets.slice(1).map(offset => `${String(offset).padStart(10, '0')} 00000 n \n`).join('')
  pdf += `trailer\n<< /Size ${offsets.length} /Root 1 0 R >>\nstartxref\n${xref}\n%%EOF\n`
  return Buffer.from(pdf)
}

test('M2 PDFs and dropped text show provenance, extraction errors are visible, and uploads fit narrow screens', async ({ page }) => {
  await page.goto(origin)
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'report.pdf', mimeType: 'application/pdf', buffer: browserPDFFixture() })
  const pdf = page.getByRole('listitem', { name: 'Attachment report.pdf', exact: true })
  await expect(pdf.getByRole('status')).toHaveText('Ready')
  await pdf.getByText('View extracted text').click()
  await expect(pdf.locator('pre').nth(0)).toContainText('PDF page one: ORCHID')
  await expect(pdf.locator('pre').nth(1)).toContainText('PDF page two: VIOLET')
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'broken.pdf', mimeType: 'application/pdf', buffer: Buffer.from('%PDF-1.4\nnot a valid document') })
  const broken = page.getByRole('listitem', { name: 'Attachment broken.pdf', exact: true })
  await expect(broken.getByRole('status')).toHaveText('Could not process')
  await expect(broken.getByRole('alert')).toContainText('Extraction failed')
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'bad.exe', mimeType: 'application/octet-stream', buffer: Buffer.from('program') })
  await expect(page.getByRole('alert').filter({ hasText: 'bad.exe' })).toBeFocused()
  await expect(page.getByRole('alert').filter({ hasText: 'bad.exe' })).toContainText('allowed format')
  await page.evaluate(() => {
    const transfer = new DataTransfer()
    transfer.items.add(new File(['Dropped text stays local.'], 'drop.txt', { type: 'text/plain' }))
    document.querySelector('form.composer').dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: transfer }))
  })
  await expect(page.getByRole('listitem', { name: 'Attachment drop.txt', exact: true }).getByRole('status')).toHaveText('Ready')
  await page.setViewportSize({ width: 390, height: 844 })
  await expect(page.getByRole('button', { name: 'Attach text, PDF, Office or images', exact: true })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: join(repo, '.tether', 'm2-attachments-narrow.png'), fullPage: true })
  await input.fill('Use the attached documents')
  await input.press('Enter')
  await expect(input).toBeEnabled()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello')
  const context = upstreamRequests.at(-1).messages.filter(message => message.content.startsWith('[Attachment:')).map(message => message.content).join('\n')
  expect(context).toContain('report.pdf — page 1')
  expect(context).toContain('report.pdf — page 2')
  expect(context).toContain('Dropped text stays local.')
  expect(context).not.toContain('broken.pdf')
})

async function browserImageFixture(page) {
  const encoded = await page.evaluate(() => {
    const canvas = document.createElement('canvas')
    canvas.width = 96; canvas.height = 64
    const context = canvas.getContext('2d')
    context.fillStyle = '#4d7c72'; context.fillRect(0, 0, 96, 64)
    context.fillStyle = '#ffffff'; context.beginPath(); context.arc(25, 30, 13, 0, Math.PI * 2); context.fill()
    context.font = '12px sans-serif'; context.fillText('LOCAL', 44, 35)
    return canvas.toDataURL('image/png').split(',')[1]
  })
  return Buffer.from(encoded, 'base64')
}

test('M3 thumbnails persist, text-only requests omit images, and vision requests contain bounded image parts', async ({ page }) => {
  await page.goto(origin)
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  const image = await browserImageFixture(page)
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'local.png', mimeType: 'image/png', buffer: image })
  const chip = page.getByRole('listitem', { name: 'Attachment local.png', exact: true })
  await expect(chip.getByRole('status')).toHaveText('Ready')
  const thumbnail = chip.getByRole('img', { name: 'Thumbnail of local.png', exact: true })
  await expect(thumbnail).toBeVisible()
  await expect.poll(() => thumbnail.evaluate(element => element.complete && element.naturalWidth > 0)).toBe(true)
  expect(await thumbnail.getAttribute('src')).toMatch(/^data:image\/jpeg;base64,/)
  await expect(page.getByText('This model cannot inspect images.', { exact: false })).toBeVisible()
  await input.fill('Describe the attached image')
  await input.press('Enter')
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello')
  await expect(input).toBeEnabled()
  let payload = upstreamRequests.at(-1)
  expect(payload.messages.every(message => typeof message.content === 'string')).toBe(true)
  expect(payload.messages.some(message => message.content.includes('selected model does not support vision'))).toBe(true)
  expect(JSON.stringify(payload)).not.toContain('data:image')
  await selectModel(page, 'fixture/llava-fixture')
  await expect(chip).toHaveCount(0)
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'local.png', mimeType: 'image/png', buffer: image })
  await expect(chip.getByRole('status')).toHaveText('Ready')
  await expect(thumbnail).toBeVisible()
  await expect(page.getByText('This model cannot inspect images.', { exact: false })).toHaveCount(0)
  await page.getByRole('button', { name: 'Dark theme', exact: true }).click()
  await expect(page.locator('html')).toHaveAttribute('data-theme', 'dark')
  await page.waitForTimeout(180) // Capture the settled theme transition for visual QA.
  await page.screenshot({ path: join(repo, '.tether', 'm3-vision-thumbnail-dark.png'), fullPage: true })
  await input.fill('Describe the attached image with vision')
  await input.press('Enter')
  await expect(input).toBeEnabled()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello')
  payload = upstreamRequests.at(-1)
  const parts = payload.messages.flatMap(message => Array.isArray(message.content) ? message.content : [])
  const images = parts.filter(part => part.type === 'image_url')
  expect(images).toHaveLength(1)
  expect(images[0].image_url.url).toMatch(/^data:image\/jpeg;base64,/)
  expect(Buffer.from(images[0].image_url.url.split(',')[1], 'base64').length).toBeLessThanOrEqual(524288)
  expect(parts.find(part => part.type === 'text').text).toContain('[Attachment: local.png')
  await page.reload()
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'Describe the attached image with vision', exact: true }).click()
  await expect(thumbnail).toBeVisible()
  await expect.poll(() => thumbnail.evaluate(element => element.complete && element.naturalWidth > 0)).toBe(true)
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: join(repo, '.tether', 'm3-vision-thumbnail-narrow.png'), fullPage: true })
  await chip.getByRole('button', { name: 'Remove attachment local.png', exact: true }).click()
  await expect(chip).toHaveCount(0)
})

test('M3 image-count failures are explicit and malformed images never show a thumbnail', async ({ page }) => {
  await page.goto(origin)
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  const image = await browserImageFixture(page)
  await page.getByLabel('Attach files', { exact: true }).setInputFiles(Array.from({ length: 9 }, (_, index) => ({ name: `photo-${index + 1}.png`, mimeType: 'image/png', buffer: image })))
  await expect(page.getByRole('img', { name: /^Thumbnail of photo-/ })).toHaveCount(8)
  await expect(page.getByRole('alert')).toContainText('remove an image before attaching more than eight images')
  await expect(page.getByRole('listitem', { name: 'Attachment photo-9.png', exact: true })).toHaveCount(0)
  await page.getByRole('button', { name: 'Remove attachment photo-1.png', exact: true }).click()
  await expect(page.getByRole('listitem', { name: 'Attachment photo-1.png', exact: true })).toHaveCount(0)
  const broken = Buffer.concat([Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]), Buffer.from('invalid image contents')])
  await page.getByLabel('Attach files', { exact: true }).setInputFiles({ name: 'broken.png', mimeType: 'image/png', buffer: broken })
  const chip = page.getByRole('listitem', { name: 'Attachment broken.png', exact: true })
  await expect(chip.getByRole('status')).toHaveText('Could not process')
  await expect(chip.getByRole('alert')).toContainText('invalid image header')
  await expect(chip.getByRole('img')).toHaveCount(0)
})

test('M4 Office uploads show text previews, persist and reach inference with provenance', async ({ page }) => {
  await page.goto(origin)
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  await input.fill('Use the Office documents')
  await page.getByLabel('Attach files', { exact: true }).setInputFiles(['docx', 'pptx', 'xlsx'].map(kind => officeFixture(kind)))
  for (const kind of ['docx', 'pptx', 'xlsx']) {
    const chip = page.getByRole('listitem', { name: `Attachment notes.${kind}`, exact: true })
    await expect(chip.getByRole('status')).toHaveText('Ready')
    await chip.getByText('View extracted text', { exact: true }).first().click()
    await expect(chip.locator('pre').first()).toContainText(kind === 'xlsx' ? 'Budget' : 'OFFICE_BROWSER_ORCHID')
  }
  await expect(input).toHaveValue('Use the Office documents')
  await input.press('Enter')
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello world')
  const payload = upstreamRequests.at(-1)
  const block = payload.messages.find(message => message.content.includes('OFFICE_BROWSER_ORCHID'))
  expect(block.role).toBe('user')
  for (const kind of ['docx', 'pptx', 'xlsx']) expect(block.content).toContain(`[Attachment: notes.${kind}`)
  expect(block.content).toContain('page 1')
  expect(payload.messages.every(message => typeof message.content === 'string')).toBe(true)
  expect(payload.messages.at(-1).content).toBe('Use the Office documents')
  await page.reload()
  await page.getByRole('button').filter({ hasText: 'Use the Office documents' }).first().click()
  await expect(page.getByRole('listitem', { name: /^Attachment notes\./ })).toHaveCount(3)
  await page.getByRole('button', { name: 'Dark theme', exact: true }).click()
  await page.waitForTimeout(180)
  await page.screenshot({ path: join(repo, '.tether', 'm4-office-dark.png'), fullPage: true })
  await page.setViewportSize({ width: 390, height: 844 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true)
  await page.screenshot({ path: join(repo, '.tether', 'm4-office-narrow.png'), fullPage: true })
  await page.getByRole('button', { name: 'Remove attachment notes.docx', exact: true }).click()
  await expect(page.getByRole('listitem', { name: 'Attachment notes.docx', exact: true })).toHaveCount(0)
  await page.setViewportSize({ width: 1440, height: 900 })
  await selectModel(page, 'fixture/echo-b')
  await expect(page.getByRole('listitem', { name: /^Attachment notes\./ })).toHaveCount(0)
})

test('M4 malformed Office files fail visibly and subsequent valid uploads still work', async ({ page }) => {
  await page.goto(origin)
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  await page.getByLabel('Attach files', { exact: true }).setInputFiles(['docx', 'pptx', 'xlsx'].map(kind => officeFixture(kind, true)))
  for (const kind of ['docx', 'pptx', 'xlsx']) {
    const chip = page.getByRole('listitem', { name: `Attachment notes.${kind}`, exact: true })
    await expect(chip.getByRole('status')).toHaveText('Could not process')
    await expect(chip.getByRole('alert')).toBeVisible()
    await expect(chip.locator('pre')).toHaveCount(0)
  }
  await input.fill('Reply after invalid Office uploads')
  await input.press('Enter')
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello world')
  expect(JSON.stringify(upstreamRequests.at(-1))).not.toContain('OFFICE_BROWSER_ORCHID')
  await page.getByRole('button', { name: 'Remove attachment notes.docx', exact: true }).click()
  await expect(page.getByRole('listitem', { name: 'Attachment notes.docx', exact: true })).toHaveCount(0)
  await page.getByLabel('Attach files', { exact: true }).setInputFiles(officeFixture('docx'))
  await expect(page.getByRole('listitem', { name: 'Attachment notes.docx', exact: true }).getByRole('status')).toHaveText('Ready')
})
