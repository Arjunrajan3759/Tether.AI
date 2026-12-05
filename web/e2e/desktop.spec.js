import { test, expect, chromium } from '@playwright/test'
import http from 'node:http'
import net from 'node:net'
import { execFileSync, spawn } from 'node:child_process'
import { mkdtemp, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve, sep, basename } from 'node:path'
import { fileURLToPath } from 'node:url'

test.skip(process.platform !== 'win32', 'Native WebView2 host is Windows-only; headless builds remain portable.')
const repo = fileURLToPath(new URL('../../', import.meta.url))
let root, binary, provider, child, browser, apiAddress, debugAddress, output = ''

async function freeAddress() {
  const server = net.createServer()
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  const address = `127.0.0.1:${server.address().port}`
  await new Promise(resolve => server.close(resolve))
  return address
}

async function launch() {
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('TETHER_') && !key.toUpperCase().startsWith('WEBVIEW2_')))
  child = spawn(binary, ['--desktop', '--listen', apiAddress], {
    cwd: root, windowsHide: true,
    env: { ...env, TETHER_HOME: root, TETHER_DEV: '0', WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS: `--remote-debugging-port=${debugAddress.split(':').at(-1)}` },
  })
  child.stdout.on('data', chunk => { output += chunk })
  child.stderr.on('data', chunk => { output += chunk })
  child.on('error', error => { output += error.message })
  for (let attempt = 0; attempt < 150; attempt++) {
    if (child.exitCode !== null) throw new Error(`Native host exited: ${output}`)
    try {
      const response = await fetch(`http://${debugAddress}/json/version`)
      if (response.ok) break
    } catch {}
    if (attempt === 149) throw new Error(`Native renderer did not start: ${output}`)
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  browser = await chromium.connectOverCDP(`http://${debugAddress}`)
  const page = browser.contexts()[0].pages()[0]
  await expect(page).toHaveURL(`http://${apiAddress}/`)
  return page
}

async function closeNative(page) {
  const exited = new Promise(resolve => child.once('exit', code => resolve(code)))
  // Exercise the native close handler, message-loop exit and backend draining.
  await page.evaluate(() => { setTimeout(() => window.tetherCloseWindow(), 50) })
  const code = await Promise.race([exited, new Promise((_, reject) => { const timer = setTimeout(() => reject(new Error('Native app did not exit')), 10000); timer.unref() })])
  expect(code).toBe(0)
  browser = null
  await expect.poll(async () => { try { await fetch(`http://${apiAddress}/api/health`); return true } catch { return false } }).toBe(false)
}

test.beforeAll(async () => {
  test.setTimeout(60000)
  root = await mkdtemp(join(tmpdir(), 'tether-native-e2e-'))
  binary = join(root, 'tether.exe')
  execFileSync(process.env.GO || 'go', ['build', '-o', binary, './cmd/tether'], { cwd: repo, env: { ...process.env, CGO_ENABLED: '0' }, timeout: 45000 })
  provider = http.createServer(async (request, response) => {
    if (request.url === '/v1/models') { response.end('{"data":[{"id":"native-echo"}]}'); return }
    if (request.url !== '/v1/chat/completions') { response.writeHead(404); response.end(); return }
    for await (const _ of request) {}
    response.writeHead(200, { 'Content-Type': 'text/event-stream' })
    response.end('data: {"choices":[{"delta":{"content":"Hello from the native app"}}]}\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve => provider.listen(0, '127.0.0.1', resolve))
  await writeFile(join(root, 'config.yaml'), `providers:\n  ollama: ""\n  lmstudio: ""\n  llamacpp: ""\n  localai: ""\n  textgen: ""\n  koboldcpp: ""\n  tabbyapi: ""\n  custom:\n    - name: fixture\n      url: http://127.0.0.1:${provider.address().port}\n`)
  apiAddress = await freeAddress()
  debugAddress = await freeAddress()
})

test.afterAll(async () => {
  if (browser) await browser.close().catch(() => {})
  if (child && child.exitCode === null) { const exited = new Promise(resolve => child.once('exit', resolve)); child.kill(); await exited }
  if (provider) { provider.closeAllConnections(); await new Promise(resolve => provider.close(resolve)) }
  if (root && resolve(root).startsWith(resolve(tmpdir()) + sep) && basename(root).startsWith('tether-native-e2e-')) await rm(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 })
})

test('native window loads chat, saves theme/history across relaunch, and close stops its backend', async () => {
  test.setTimeout(60000)
  let page = await launch()
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.evaluate(() => localStorage.setItem('tether.theme', 'light'))
  await page.reload()
  const toggle = page.getByRole('button', { name: 'Dark mode', exact: true })
  await expect(toggle).toHaveAttribute('aria-pressed', 'false')
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  await page.getByLabel('Model', { exact: true }).selectOption('fixture/native-echo')
  await page.getByLabel('Message', { exact: true }).fill('Hello native app')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello from the native app')
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  await page.screenshot({ path: join(repo, '.tether', 'native-dark.png'), fullPage: true })
  await closeNative(page)
  page = await launch()
  await expect(page.getByRole('button', { name: 'Dark mode', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello from the native app')
  await closeNative(page)
  expect(errors).toEqual([])
})
