import { test, expect } from '@playwright/test'
import { createServer as createViteServer } from 'vite'
import http from 'node:http'
import net from 'node:net'
import { execFileSync, spawn } from 'node:child_process'
import { mkdtemp, mkdir, writeFile, readFile, cp, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve, sep, basename } from 'node:path'
import { fileURLToPath } from 'node:url'
import { createHash } from 'node:crypto'

const repo = fileURLToPath(new URL('../../', import.meta.url))
const web = join(repo, 'web')
let root, frontend, binary, provider, vite, binaryDigest
const modes = {}
const requests = []

async function freeAddress() {
  const listener = net.createServer()
  await new Promise(resolve => listener.listen(0, '127.0.0.1', resolve))
  const address = `127.0.0.1:${listener.address().port}`
  await new Promise(resolve => listener.close(resolve))
  return address
}

async function startMode(name, dev, flags, target, providerOrigin) {
  const home = join(root, name)
  await mkdir(home)
  await writeFile(join(home, 'config.yaml'), `dev_frontend: ${target}\nproviders:\n  ollama: ""\n  lmstudio: ""\n  llamacpp: ""\n  localai: ""\n  textgen: ""\n  koboldcpp: ""\n  tabbyapi: ""\n  custom:\n    - name: fixture\n      url: ${providerOrigin}\n`)
  const address = await freeAddress()
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('TETHER_')))
  const child = spawn(binary, ['--listen', address, ...flags], { cwd: root, env: { ...env, TETHER_HOME: home, TETHER_DEV: dev }, windowsHide: true })
  const mode = { child, home, origin: `http://${address}`, output: '' }
  modes[name] = mode
  child.stdout.on('data', chunk => { mode.output += chunk })
  child.stderr.on('data', chunk => { mode.output += chunk })
  child.on('error', error => { mode.output += error.message })
  for (let attempt = 0; attempt < 100; attempt++) {
    try { if ((await fetch(`${mode.origin}/api/health`)).ok) return mode } catch {}
    if (child.exitCode !== null) break
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  throw new Error(`${name} did not start: ${mode.output}`)
}

test.beforeAll(async () => {
  test.setTimeout(60000)
  root = await mkdtemp(join(tmpdir(), 'tether-dev-e2e-'))
  const parent = join(web, '.tether')
  await mkdir(parent, { recursive: true })
  frontend = await mkdtemp(join(parent, 'dev-front-'))
  for (const name of ['src', 'public', 'index.html', 'package.json', 'svelte.config.js']) {
    await cp(join(web, name), join(frontend, name), { recursive: true })
  }
  binary = join(root, process.platform === 'win32' ? 'tether.exe' : 'tether')
  execFileSync(process.env.GO || 'go', ['build', '-o', binary, './cmd/tether'], { cwd: repo, env: { ...process.env, CGO_ENABLED: '0' }, timeout: 45000 })
  binaryDigest = createHash('sha256').update(await readFile(binary)).digest('hex')
  provider = http.createServer(async (request, response) => {
    if (request.url === '/v1/models') { response.setHeader('Content-Type', 'application/json'); response.end(JSON.stringify({ data: [{ id: 'alpha' }, { id: 'beta' }] })); return }
    if (request.url !== '/v1/chat/completions') { response.writeHead(404); response.end(); return }
    let body = ''
    for await (const chunk of request) body += chunk
    requests.push(JSON.parse(body))
    response.writeHead(200, { 'Content-Type': 'text/event-stream' })
    response.end(`data: ${JSON.stringify({ choices: [{ delta: { content: 'mode invariant reply' } }] })}\n\ndata: [DONE]\n\n`)
  })
  await new Promise(resolve => provider.listen(0, '127.0.0.1', resolve))
  const providerOrigin = `http://127.0.0.1:${provider.address().port}`
  const viteAddress = await freeAddress()
  const target = `http://${viteAddress}`
  await startMode('flag', '0', ['--dev'], target, providerOrigin)
  await startMode('env', '1', [], target, providerOrigin)
  await startMode('production', '0', [], target, providerOrigin)
  vite = await createViteServer({
    configFile: join(web, 'vite.config.js'), root: frontend, logLevel: 'error', clearScreen: false,
    server: { host: '127.0.0.1', port: Number(viteAddress.split(':').at(-1)), strictPort: true, fs: { allow: [repo] }, proxy: { '/api': modes.flag.origin } },
  })
  await vite.listen()
})

test.afterAll(async () => {
  if (vite) await vite.close()
  for (const mode of Object.values(modes)) {
    if (mode.child.exitCode === null) {
      const exited = new Promise(resolve => mode.child.once('exit', resolve))
      mode.child.kill()
      await exited
    }
  }
  if (provider) { provider.closeAllConnections(); await new Promise(resolve => provider.close(resolve)) }
  // Every recursive deletion is restricted to a verified test-created directory.
  if (frontend && resolve(frontend).startsWith(resolve(join(web, '.tether')) + sep) && basename(frontend).startsWith('dev-front-')) await rm(frontend, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
  if (root && resolve(root).startsWith(resolve(tmpdir()) + sep) && basename(root).startsWith('tether-dev-e2e-')) await rm(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
})

test('8.1/8.4: flag and env activate the live proxy and gate debug routes', async () => {
  for (const name of ['flag', 'env', 'production']) {
    const mode = modes[name]
    const health = JSON.parse(execFileSync('curl', ['--silent', '--show-error', '--fail', '--max-time', '5', `${mode.origin}/api/health`], { encoding: 'utf8' }))
    expect(health.dev).toBe(name !== 'production')
    const debug = await fetch(`${mode.origin}/api/debug/status`)
    expect(debug.status).toBe(name === 'production' ? 404 : 200)
    expect((await fetch(`${mode.origin}/api/debug/missing`)).status).toBe(404)
    const html = await (await fetch(mode.origin)).text()
    expect(html.includes('/@vite/client')).toBe(name !== 'production')
  }
})

test('8.2: live Svelte edit updates through Go proxy/HMR without rebuilding or restarting', async ({ page }) => {
  const errors = []
  page.on('pageerror', error => errors.push(error.message))
  await page.goto(modes.flag.origin)
  await expect(page.getByRole('status', { name: 'Developer mode' })).toBeVisible()
  await expect(page.getByRole('link', { name: 'Tether.AI home' }).getByRole('img', { name: 'Tether', exact: true })).toBeVisible()
  await page.evaluate(() => { window.__phase8Marker = 'same document' })
  const source = join(frontend, 'src', 'App.svelte')
  const original = await readFile(source, 'utf8')
  await writeFile(source, original.replace('alt="Tether"', 'alt="LIVE EDIT VERIFIED"'))
  await expect(page.getByRole('img', { name: 'LIVE EDIT VERIFIED', exact: true })).toBeVisible({ timeout: 10000 })
  expect(await page.evaluate(() => window.__phase8Marker)).toBe('same document')
  expect(createHash('sha256').update(await readFile(binary)).digest('hex')).toBe(binaryDigest)
  expect(modes.flag.child.exitCode).toBeNull()
  expect(errors).toEqual([])
  await page.screenshot({ path: join(repo, '.tether', 'phase8-dev-mode.png'), fullPage: true })
})

test('8.3: skill edits update the actual binary API without restart', async () => {
  for (const name of ['flag', 'env']) {
    const mode = modes[name]
    const file = join(mode.home, 'skills', 'example-echo', 'skill.yaml')
    const original = await readFile(file, 'utf8')
    await writeFile(file, original.replace('description: Echo text supplied by the user.', `description: Reloaded in ${name} mode.`))
    await expect.poll(async () => (await (await fetch(`${mode.origin}/api/skills`)).json()).skills[0].description).toBe(`Reloaded in ${name} mode.`)
    expect(mode.child.exitCode).toBeNull()
  }
})

test('8.5: production serves embedded assets, has no dev badge, and never reloads skills', async ({ page }) => {
  const mode = modes.production
  const before = await (await fetch(`${mode.origin}/api/skills`)).json()
  const file = join(mode.home, 'skills', 'example-echo', 'skill.yaml')
  const original = await readFile(file, 'utf8')
  await writeFile(file, original.replace('description: Echo text supplied by the user.', 'description: Must not reload in production.'))
  await new Promise(resolve => setTimeout(resolve, 500))
  expect(await (await fetch(`${mode.origin}/api/skills`)).json()).toEqual(before)
  await page.goto(mode.origin)
  await expect(page.getByRole('link', { name: 'Tether.AI home' }).getByRole('img', { name: 'Tether', exact: true })).toBeVisible()
  await expect(page.getByRole('status', { name: 'Developer mode' })).toHaveCount(0)
  await expect(page.getByRole('img', { name: 'LIVE EDIT VERIFIED', exact: true })).toHaveCount(0)
})

test('8.6: dev and production retain identical chat data and model-switch rules', async () => {
  const results = []
  for (const name of ['production', 'flag']) {
    const mode = modes[name]
    const create = async modelId => {
      const response = await fetch(`${mode.origin}/api/conversations`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ model_id: modelId, title: 'mode parity' }) })
      expect(response.status).toBe(201)
      return response.json()
    }
    const first = await create('fixture/alpha')
    const stream = await fetch(`${mode.origin}/api/chat/stream`, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ conversation_id: first.id, message: 'mode parity' }) })
    const text = await stream.text()
    expect(text).toContain('event: token')
    expect(text).toContain('event: done')
    expect(text).not.toContain('event: error')
    const second = await create('fixture/beta')
    expect(second.id).not.toBe(first.id)
    const detail = await (await fetch(`${mode.origin}/api/conversations/${first.id}`)).json()
    expect(detail.conversation.model_id).toBe('fixture/alpha')
    expect(detail.messages.map(message => message.role)).toEqual(['user', 'assistant'])
    results.push({ conversationKeys: Object.keys(detail.conversation).sort(), messages: detail.messages.map(({ role, content, partial, tool_calls, tool_call_id }) => ({ role, content, partial, tool_calls, tool_call_id })) })
  }
  expect(results[0]).toEqual(results[1])
  expect(requests.at(-1)).toEqual(requests.at(-2))
})
