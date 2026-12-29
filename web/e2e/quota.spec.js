import { test, expect } from '@playwright/test'
import { selectModel } from './helpers.js'
import http from 'node:http'
import net from 'node:net'
import { execFileSync, spawn } from 'node:child_process'
import { mkdtemp, writeFile, rm } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join, resolve, sep, basename } from 'node:path'
import { fileURLToPath } from 'node:url'

const repo = fileURLToPath(new URL('../../', import.meta.url))
let root, provider, child, origin, output = ''

test.beforeAll(async () => {
  test.setTimeout(60000)
  root = await mkdtemp(join(tmpdir(), 'tether-quota-e2e-'))
  const binary = join(root, process.platform === 'win32' ? 'tether.exe' : 'tether')
  execFileSync(process.env.GO || 'go', ['build', '-o', binary, './cmd/tether'], { cwd: repo, env: { ...process.env, CGO_ENABLED: '0' }, timeout: 45000 })
  provider = http.createServer((request, response) => {
    if (request.url === '/v1/models') { response.end('{"data":[{"id":"echo-a"},{"id":"echo-b"},{"id":"echo-c"}]}'); return }
    request.resume()
    response.writeHead(200, { 'Content-Type': 'text/event-stream' })
    response.end('data: {"choices":[{"delta":{"content":"Quota recovery reply"}}]}\n\ndata: [DONE]\n\n')
  })
  await new Promise(resolve => provider.listen(0, '127.0.0.1', resolve))
  await writeFile(join(root, 'config.yaml'), `attachments:\n  max_conversation_bytes: 1048576\n  max_total_bytes: 2097152\nproviders:\n  ollama: ""\n  lmstudio: ""\n  llamacpp: ""\n  localai: ""\n  textgen: ""\n  koboldcpp: ""\n  tabbyapi: ""\n  custom:\n    - name: quota\n      url: http://127.0.0.1:${provider.address().port}\n`)
  const listener = net.createServer()
  await new Promise(resolve => listener.listen(0, '127.0.0.1', resolve))
  origin = `http://127.0.0.1:${listener.address().port}`
  await new Promise(resolve => listener.close(resolve))
  const env = Object.fromEntries(Object.entries(process.env).filter(([key]) => !key.toUpperCase().startsWith('TETHER_')))
  child = spawn(binary, ['--listen', new URL(origin).host], { cwd: root, env: { ...env, TETHER_HOME: root, TETHER_DEV: '0' }, windowsHide: true })
  child.stdout.on('data', chunk => { output += chunk }); child.stderr.on('data', chunk => { output += chunk })
  for (let i = 0; i < 100; i++) {
    try { if ((await fetch(`${origin}/api/health`)).ok) return } catch {}
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  throw new Error(`Quota fixture did not start: ${output}`)
})

test.afterAll(async () => {
  if (child && child.exitCode === null) { const exited = new Promise(resolve => child.once('exit', resolve)); child.kill(); await exited }
  if (provider) { provider.closeAllConnections(); await new Promise(resolve => provider.close(resolve)) }
  if (root && resolve(root).startsWith(resolve(tmpdir()) + sep) && basename(root).startsWith('tether-quota-e2e-')) await rm(root, { recursive: true, force: true, maxRetries: 5, retryDelay: 100 })
})

test('M5 quota failures preserve drafts and accepted files; removal releases both quotas', async ({ page }) => {
  await page.goto(origin)
  const input = page.getByLabel('Message', { exact: true })
  await expect(input).toBeEnabled()
  const picker = page.getByLabel('Attach files', { exact: true })
  const file = name => ({ name, mimeType: 'text/plain', buffer: Buffer.from('quota source') })
  await input.fill('Keep this draft')
  await picker.setInputFiles(file('accepted.txt'))
  await expect(page.getByRole('listitem', { name: 'Attachment accepted.txt', exact: true }).getByRole('status')).toHaveText('Ready')
  await picker.setInputFiles(file('rejected.txt'))
  await expect(page.getByRole('alert')).toContainText('conversation attachment quota reached')
  await expect(input).toHaveValue('Keep this draft')
  await expect(page.getByRole('listitem', { name: 'Attachment rejected.txt', exact: true })).toHaveCount(0)
  await selectModel(page, 'quota/echo-b')
  await expect(input).toBeEnabled()
  await picker.setInputFiles(file('second-chat.txt'))
  await expect(page.getByRole('listitem', { name: 'Attachment second-chat.txt', exact: true }).getByRole('status')).toHaveText('Ready')
  await selectModel(page, 'quota/echo-c')
  await expect(input).toBeEnabled()
  await picker.setInputFiles(file('total-rejected.txt'))
  await expect(page.getByRole('alert')).toContainText('total attachment quota reached')
  await expect(page.getByRole('listitem')).toHaveCount(0)
  // Reopen the first chat through its model label; the unsent draft is preserved.
  await page.getByRole('navigation', { name: 'Conversations' }).locator('button[title="quota/echo-a"]').click()
  await expect(input).toHaveValue('Keep this draft')
  await page.getByRole('button', { name: 'Remove attachment accepted.txt', exact: true }).click()
  await expect(page.getByRole('listitem', { name: 'Attachment accepted.txt', exact: true })).toHaveCount(0)
  await picker.setInputFiles(file('replacement.txt'))
  await expect(page.getByRole('listitem', { name: 'Attachment replacement.txt', exact: true }).getByRole('status')).toHaveText('Ready')
  await input.press('Enter')
  await expect(page.getByRole('article', { name: 'assistant message' })).toContainText('Quota recovery reply')
  await page.reload()
  await page.getByRole('button', { name: 'Keep this draft', exact: true }).click()
  await expect(page.getByRole('listitem', { name: 'Attachment replacement.txt', exact: true }).getByRole('status')).toHaveText('Ready')
})
