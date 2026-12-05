import { selectModel } from './helpers.js'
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
const shutdownEvidence = []
let cancelledStreams = 0

function processes() {
  const text = execFileSync('powershell.exe', ['-NoProfile', '-Command', 'Get-CimInstance Win32_Process | Select-Object ProcessId,ParentProcessId,Name,CreationDate | ConvertTo-Json -Compress'], { encoding: 'utf8', windowsHide: true, timeout: 20000 })
  return JSON.parse(text)
}

function ownedProcesses() {
  const all = processes()
  const started = item => Number(item.CreationDate.match(/-?\d+/)[0])
  const root = all.find(item => item.ProcessId === child.pid)
  const owned = new Map(root ? [[root.ProcessId, root]] : [])
  for (let changed = true; changed;) {
    changed = false
    for (const item of all) {
      const parent = owned.get(item.ParentProcessId)
      // Windows reuses PIDs. A process older than its alleged parent belongs
      // to a previous PID owner, not this isolated application's process tree.
      if (parent && started(item) >= started(parent) && !owned.has(item.ProcessId)) {
        owned.set(item.ProcessId, item); changed = true
      }
    }
  }
  return all.filter(item => owned.has(item.ProcessId))
}

async function assertExited(owned) {
  await expect.poll(() => {
    const alive = processes()
    return owned.filter(old => alive.some(item => old.ProcessId === item.ProcessId && old.CreationDate === item.CreationDate)).map(item => item.Name)
  }, { timeout: 20000 }).toEqual([])
  shutdownEvidence.push({ processes: owned.map(({ Name, ProcessId }) => ({ Name, ProcessId })), remaining: 0 })
}

async function freeAddress() {
  const server = net.createServer()
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve))
  const address = `127.0.0.1:${server.address().port}`
  await new Promise(resolve => server.close(resolve))
  return address
}

async function launch(managed = false) {
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('TETHER_') && !key.toUpperCase().startsWith('WEBVIEW2_')))
  child = spawn(binary, ['--desktop', '--listen', apiAddress, ...(managed ? ['--managed-ollama'] : [])], {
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
  // The CDP endpoint can answer before WebView2 creates its first page.
  // Synchronize the fixture before asserting the application URL.
  await expect.poll(() => browser.contexts().flatMap(context => context.pages()).length, { timeout: 10000 }).toBeGreaterThan(0)
  const page = browser.contexts().flatMap(context => context.pages())[0]
  await expect(page).toHaveURL(`http://${apiAddress}/`)
  return page
}

async function closeNative(page) {
  const owned = ownedProcesses()
  expect(owned.some(item => item.Name.toLowerCase() === 'msedgewebview2.exe')).toBe(true)
  const exited = new Promise(resolve => child.once('exit', code => resolve(code)))
  // Exercise the native close handler, message-loop exit and backend draining.
  await page.evaluate(() => { setTimeout(() => window.tetherCloseWindow(), 50) })
  const code = await Promise.race([exited, new Promise((_, reject) => { const timer = setTimeout(() => reject(new Error('Native app did not exit')), 10000); timer.unref() })])
  expect(code).toBe(0)
  await assertExited(owned)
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
    let body = ''
    for await (const chunk of request) body += chunk
    response.writeHead(200, { 'Content-Type': 'text/event-stream' })
    if (JSON.parse(body).messages.at(-1).content === 'keep streaming') {
      response.write('data: {"choices":[{"delta":{"content":"Working"}}]}\n\n')
      response.on('close', () => { cancelledStreams++ })
      return
    }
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
  await writeFile(join(repo, '.tether', 'owned-process-shutdown.json'), JSON.stringify(shutdownEvidence, null, 2))
  if (root && resolve(root).startsWith(resolve(tmpdir()) + sep) && basename(root).startsWith('tether-native-e2e-')) await rm(root, { recursive: true, force: true, maxRetries: 10, retryDelay: 200 })
})

test('native window loads chat, saves theme/history across relaunch, and close stops its backend', async () => {
  test.setTimeout(90000)
  let page = await launch()
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.evaluate(() => localStorage.setItem('tether.theme', 'light'))
  await page.reload()
  const toggle = page.getByRole('button', { name: 'Dark theme', exact: true })
  await expect(toggle).toHaveAttribute('aria-pressed', 'false')
  await toggle.click()
  await expect(toggle).toHaveAttribute('aria-pressed', 'true')
  await selectModel(page, 'fixture/native-echo')
  await page.getByLabel('Message', { exact: true }).fill('Hello native app')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello from the native app')
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  await page.screenshot({ path: join(repo, '.tether', 'native-dark.png'), fullPage: true })
  await closeNative(page)
  page = await launch()
  await expect(page.getByRole('button', { name: 'Dark theme', exact: true })).toHaveAttribute('aria-pressed', 'true')
  await expect(page.getByRole('article')).toHaveCount(0)
  await page.getByRole('button', { name: 'Hello native app', exact: true }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Hello from the native app')
  await closeNative(page)
  expect(errors).toEqual([])
})

test('launcher crash terminates its worker and renderers without touching the unrelated provider', async () => {
  test.setTimeout(60000)
  await launch()
  const owned = ownedProcesses()
  const exited = new Promise(resolve => child.once('exit', resolve))
  child.kill()
  await exited
  browser = null
  await assertExited(owned)
  expect((await fetch(`http://127.0.0.1:${provider.address().port}/v1/models`)).ok).toBe(true)
})

test('managed Ollama chat shuts down its private daemon and model runner with the app', async () => {
  test.skip(!process.env.TETHER_TEST_MANAGED_OLLAMA, 'Set TETHER_TEST_MANAGED_OLLAMA=1 with Ollama installed to run the real model ownership gate.')
  test.setTimeout(120000)
  const shared = process.env.TETHER_TEST_OLLAMA_URL
  const sharedBefore = shared ? await (await fetch(`${shared}/api/tags`)).json() : null
  const page = await launch(true)
  const models = await (await fetch(`http://${apiAddress}/api/models`)).json()
  const model = models.models.find(item => item.provider === 'ollama')
  expect(model).toBeTruthy()
  const created = page.waitForResponse(response => response.url() === `http://${apiAddress}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, model.id)
  await created
  await expect(page.getByRole('article', { name: 'assistant message' })).toHaveCount(0)
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  await page.getByLabel('Message', { exact: true }).fill('Reply with the word READY.')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText(/ready/i, { timeout: 90000 })
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled({ timeout: 90000 })
  const owned = ownedProcesses()
  expect(owned.some(item => item.Name.toLowerCase() === 'ollama.exe')).toBe(true)
  expect(owned.some(item => /llama|ollama/i.test(item.Name) && item.Name.toLowerCase() !== 'ollama.exe')).toBe(true)
  await closeNative(page)
  if (shared) expect(await (await fetch(`${shared}/api/tags`)).json()).toEqual(sharedBefore)
})

test('closing during generation cancels inference, saves partial history and removes all owned processes', async () => {
  test.setTimeout(90000)
  let page = await launch()
  const created = page.waitForResponse(response => response.url() === `http://${apiAddress}/api/conversations` && response.request().method() === 'POST')
  await selectModel(page, 'fixture/native-echo')
  const conversation = await (await created).json()
  await expect(page.getByRole('article', { name: 'assistant message' })).toHaveCount(0)
  await expect(page.getByLabel('Message', { exact: true })).toBeEnabled()
  await page.getByLabel('Message', { exact: true }).fill('keep streaming')
  await page.getByRole('button', { name: 'Send', exact: false }).click()
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Working')
  const id = conversation.id
  await closeNative(page)
  expect(cancelledStreams).toBeGreaterThan(0)
  page = await launch()
  const detail = await (await fetch(`http://${apiAddress}/api/conversations/${id}`)).json()
  expect(detail.messages.at(-1)).toMatchObject({ role: 'assistant', content: 'Working', partial: true })
  await closeNative(page)
})
