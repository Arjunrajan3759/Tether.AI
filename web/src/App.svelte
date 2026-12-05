<script>
  import logo from './assets/tether-logo-lockup-inverted.svg'
  import { onMount, tick } from 'svelte'
  import { api, streamChat } from './api.js'
  import ToolCall from './ToolCall.svelte'
  import MessageContent from './MessageContent.svelte'
  import ModelPicker from './ModelPicker.svelte'
  import Icon from './Icon.svelte'
  import Attachments from './Attachments.svelte'

  let drawerOpen = $state(false), drawerToggle, sidebar
  const historyGroups = $derived([
    { label: 'Today', items: conversations.filter(item => new Date(item.updated_at).toDateString() === new Date().toDateString()) },
    { label: 'Earlier', items: conversations.filter(item => new Date(item.updated_at).toDateString() !== new Date().toDateString()) },
  ])
  function closeDrawer() { drawerOpen = false; tick().then(() => drawerToggle?.focus()) }
  async function openDrawer() { drawerOpen = true; await tick(); sidebar?.querySelector('button')?.focus() }
  function drawerKeyboard(event) {
    if (!drawerOpen || confirmDialog?.open) return
    if (event.key === 'Escape') { event.preventDefault(); closeDrawer() }
    if (event.key === 'Tab') {
      const targets = [...sidebar.querySelectorAll('a, button:not(:disabled)')].filter(item => item.getClientRects().length)
      const first = targets[0], last = targets.at(-1)
      if (event.shiftKey && document.activeElement === first) { event.preventDefault(); last?.focus() }
      else if (!event.shiftKey && document.activeElement === last) { event.preventDefault(); first?.focus() }
    }
  }

  let models = $state([]), providerStatus = $state([]), conversations = $state([])
  let current = $state(null), selectedModel = $state(''), freshDraft = $state('')
  let sessions = $state({})
  let loading = $state(true), working = $state(false), clearing = $state(false), error = $state('')
  let developerMode = $state(false), theme = $state(document.documentElement.dataset.theme || 'light')
  let deletion = $state(null), confirmDialog, composer, bottom, log
  let filePicker, errorBanner = $state(null)
  let followOutput = true, viewVersion = 0, listVersion = 0, disposed = false
  const active = $derived(current ? sessions[current.id] : null)
  const messages = $derived(active?.messages || [])
  const streaming = $derived(active?.streaming || false)
  const draft = $derived(active?.draft ?? freshDraft)
  const locked = $derived(loading || working || clearing || streaming)
  const processedTypes = ['text/plain', 'text/markdown', 'text/csv', 'application/json', 'application/pdf', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', 'application/vnd.openxmlformats-officedocument.presentationml.presentation', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', 'image/png', 'image/jpeg', 'image/gif', 'image/webp']
  const attachmentPending = $derived(active?.uploading || active?.attachments.some(file => ['pending', 'processing'].includes(file.status) && processedTypes.includes(file.mime)))
  const supportsVision = $derived(models.find(model => model.id === selectedModel)?.metadata?.supports_vision === 'true')

  function toggleTheme() {
    theme = theme === 'dark' ? 'light' : 'dark'
    document.documentElement.dataset.theme = theme
    try { localStorage.setItem('tether.theme', theme) } catch {}
  }
  function setDraft(value) { if (active) active.draft = value; else freshDraft = value }
  function sessionFor(metadata) {
    if (!sessions[metadata.id]) sessions[metadata.id] = { messages: [], attachments: [], uploading: false, attachmentVersion: 0, polling: false, uploadController: null, draft: '', streaming: false, loaded: false, error: '', removed: false, controller: null }
    return sessions[metadata.id]
  }
  async function refreshAttachments(id) {
    const session = sessions[id]
    if (!session || session.removed || session.uploading || session.polling || disposed) return
    const version = session.attachmentVersion
    session.polling = true
    try {
      const data = await api(`/api/conversations/${encodeURIComponent(id)}/attachments`)
      if (!session.removed && !disposed && !session.uploading && version === session.attachmentVersion) session.attachments = data.attachments
    } finally { session.polling = false }
  }
  async function attachFiles(files) {
    if (locked || active?.uploading || !selectedModel || !files.length) return
    const savedDraft = draft
    let metadata = current
    if (!metadata) metadata = await createConversation()
    if (!metadata) return
    const id = metadata.id, session = sessionFor(metadata)
    session.draft = savedDraft
    session.uploading = true
    session.attachmentVersion++
    session.error = ''
    session.uploadController = new AbortController()
    const mimeByExtension = { txt: 'text/plain', md: 'text/markdown', csv: 'text/csv', json: 'application/json', log: 'text/plain', pdf: 'application/pdf', docx: 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', pptx: 'application/vnd.openxmlformats-officedocument.presentationml.presentation', xlsx: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet', png: 'image/png', jpg: 'image/jpeg', jpeg: 'image/jpeg', gif: 'image/gif', webp: 'image/webp' }
    try {
      for (const file of files) {
        if (session.removed || disposed) break
        const localId = `upload-${crypto.randomUUID()}`
        session.attachments.push({ id: localId, filename: file.name, size_bytes: file.size, mime: file.type || mimeByExtension[file.name.split('.').at(-1).toLowerCase()] || 'application/octet-stream', status: 'uploading' })
        const form = new FormData()
        form.append('file', new Blob([file], { type: mimeByExtension[file.name.split('.').at(-1).toLowerCase()] || file.type || 'application/octet-stream' }), file.name)
        try {
          const uploaded = await api(`/api/conversations/${encodeURIComponent(id)}/attachments`, { method: 'POST', body: form, signal: session.uploadController.signal })
          if (!session.removed && !disposed) session.attachments = session.attachments.map(item => item.id === localId ? uploaded : item)
        } catch (failure) {
          if (!session.removed && !disposed) {
            session.attachments = session.attachments.filter(item => item.id !== localId)
            session.error = `${file.name}: ${failure.message}`
            await tick(); if (current?.id === id) errorBanner?.focus()
          }
        }
      }
    } finally {
      session.uploading = false
      session.uploadController = null
      if (!session.removed && !disposed) await refreshAttachments(id).catch(failure => { session.error = failure.message })
    }
  }
  async function removeAttachment(file) {
    const id = current?.id, session = active
    if (!id || !session || locked || session.uploading) return
    session.attachmentVersion++
    try {
      await api(`/api/attachments/${encodeURIComponent(file.id)}`, { method: 'DELETE' })
      if (!session.removed && !disposed) session.attachments = session.attachments.filter(item => item.id !== file.id)
    } catch (failure) { if (!session.removed) session.error = failure.message }
  }
  function droppedFiles(event) {
    if (!event.dataTransfer?.types.includes('Files')) return
    event.preventDefault()
    if (event.type === 'drop') attachFiles([...event.dataTransfer.files])
  }
  async function refreshModels() {
    try { const data = await api('/api/models'); models = data.models; providerStatus = data.provider_status }
    catch (failure) { error = failure.message }
  }
  async function refreshConversations() {
    const version = listVersion
    const data = await api('/api/conversations')
    if (!disposed && version === listVersion && !clearing) conversations = data.conversations
  }
  async function scrollToEnd(id = current?.id) {
    await tick()
    if (id === current?.id && followOutput) bottom?.scrollIntoView({ block: 'end' })
  }
  function newConversation() {
    viewVersion++
    current = null
    freshDraft = ''
    working = false
    error = ''
    followOutput = true
    tick().then(() => composer?.focus())
  }
  async function createConversation() {
    if (!selectedModel) return null
    const version = ++viewVersion
    working = true
    error = ''
    try {
      const metadata = await api('/api/conversations', { method: 'POST', body: JSON.stringify({ model_id: selectedModel }) })
      sessionFor(metadata).loaded = true
      if (version === viewVersion) { current = metadata; freshDraft = ''; followOutput = true }
      await refreshConversations()
      return version === viewVersion ? metadata : null
    } catch (failure) { if (version === viewVersion) { error = failure.message; if (current) selectedModel = current.model_id }; return null }
    finally { if (version === viewVersion) working = false }
  }
  async function changeModel(id) {
    selectedModel = id
    try { localStorage.setItem('tether.model', id) } catch {}
    if (!current || id !== current.model_id) await createConversation()
  }
  async function openConversation(id) {
    const metadata = conversations.find(item => item.id === id)
    if (!metadata || clearing) return
    const version = ++viewVersion
    current = metadata
    selectedModel = metadata.model_id
    error = ''
    followOutput = true
    const session = sessionFor(metadata)
    if (session.loaded || session.streaming) { working = false; refreshAttachments(id).catch(failure => { session.error = failure.message }); await scrollToEnd(id); return }
    working = true
    try {
      const data = await api(`/api/conversations/${encodeURIComponent(id)}`)
      if (session.removed || disposed) return
      session.messages = data.messages
      session.loaded = true
      await refreshAttachments(id)
      if (version === viewVersion) { current = data.conversation; await scrollToEnd(id) }
    } catch (failure) { if (version === viewVersion) error = failure.message }
    finally { if (version === viewVersion) working = false }
  }
  function toolResultText(content) {
    try { const result = JSON.parse(content); return result.error?.message || JSON.stringify(result, null, 2) } catch { return content }
  }
  async function send(event) {
    event.preventDefault()
    if (locked || attachmentPending || !draft.trim() || !selectedModel) return
    const text = draft.trim()
    let metadata = current
    if (!metadata) metadata = await createConversation()
    if (!metadata) return
    const id = metadata.id, session = sessionFor(metadata)
    const previousCount = session.messages.length
    session.draft = ''
    session.error = ''
    error = ''
    session.streaming = true
    session.loaded = true
    session.controller = new AbortController()
    session.messages.push({ id: `user-${id}`, role: 'user', content: text }, { id: `assistant-${id}`, role: 'assistant', content: '', tool_calls: [] })
    const assistant = () => session.messages.find(item => item.id === `assistant-${id}`)
    let published = false
    function publishTitle() { if (!published) { published = true; refreshConversations().catch(() => {}) } }
    try {
      await streamChat(id, text, session.controller.signal, token => {
        if (!session.removed) { assistant().content += token; publishTitle(); scrollToEnd(id) }
      }, {
        onToolCall(call) {
          if (session.removed) return
          publishTitle()
          const calls = assistant().tool_calls, index = calls.findIndex(item => item.id === call.id)
          if (index < 0) calls.push(call); else calls[index] = call
          scrollToEnd(id)
        },
        onToolResult(result) {
          if (session.removed) return
          session.messages.push({ id: `tool-${result.tool_call_id}`, role: 'tool', content: result.content, tool_call_id: result.tool_call_id })
          scrollToEnd(id)
        },
      })
    } catch (failure) {
      if (!session.removed) session.error = failure.name === 'AbortError' ? 'Response stopped.' : failure.message
    } finally {
      if (!session.removed && !disposed) {
        try {
          let data
          for (let attempt = 0; attempt < 16; attempt++) {
            data = await api(`/api/conversations/${encodeURIComponent(id)}`)
            if (session.removed || disposed) break
            if (data.messages.length >= previousCount + 2) break
            await new Promise(resolve => setTimeout(resolve, 75))
          }
          if (!session.removed && !disposed) {
            session.messages = data.messages
            if (current?.id === id) current = data.conversation
            if (data.messages.length === previousCount) session.draft = text
            await refreshConversations()
            await scrollToEnd(id)
          }
        } catch (failure) { if (!session.removed) session.error = failure.message }
      }
      session.streaming = false
      session.controller = null
      if (current?.id === id && !disposed && !session.removed) { await tick(); composer?.focus() }
    }
  }
  async function askDelete(item = null) {
    deletion = item ? { id: item.id, title: item.title || 'New chat' } : { id: null, title: 'all chats' }
    await tick()
    confirmDialog.showModal()
  }
  async function deleteChats() {
    if (!deletion || clearing) return
    const target = deletion.id
    const affected = Object.entries(sessions).filter(([id]) => !target || id === target)
    clearing = true
    listVersion++
    viewVersion++
    for (const [, session] of affected) { session.removed = true; session.controller?.abort(); session.uploadController?.abort() }
    try {
      await api(target ? `/api/conversations/${encodeURIComponent(target)}` : '/api/conversations', { method: 'DELETE' })
      for (const [id] of affected) delete sessions[id]
      conversations = target ? conversations.filter(item => item.id !== target) : []
      if (!target || current?.id === target) newConversation()
      confirmDialog.close()
      deletion = null
    } catch (failure) {
      for (const [, session] of affected) session.removed = false
      error = failure.message
      confirmDialog.close()
      deletion = null
    } finally { clearing = false; working = false }
  }
  onMount(() => {
    try { localStorage.removeItem('tether.conversation') } catch {}
    ;(async () => {
      try {
        await Promise.all([refreshModels(), refreshConversations(), api('/api/health').then(info => { developerMode = info.dev === true })])
        let remembered
        try { remembered = localStorage.getItem('tether.model') } catch {}
        if (!disposed) selectedModel = models.some(model => model.id === remembered) ? remembered : models[0]?.id || ''
      } catch (failure) { error = failure.message }
      finally { if (!disposed) loading = false }
    })()
    const poll = setInterval(() => {
      for (const [id, session] of Object.entries(sessions)) {
        if (session.attachments.some(file => ['processing', 'pending'].includes(file.status) && processedTypes.includes(file.mime))) refreshAttachments(id).catch(failure => { if (!session.removed) session.error = failure.message })
      }
    }, 500)
    return () => { disposed = true; clearInterval(poll); for (const session of Object.values(sessions)) { session.controller?.abort(); session.uploadController?.abort() } }
  })
</script>

<svelte:head><title>Tether.AI · Local chat</title></svelte:head>
<svelte:window onkeydown={drawerKeyboard} onresize={() => { if (window.innerWidth >= 760) drawerOpen = false }} />

<div class="app workspace">
  {#if drawerOpen}<button class="drawer-backdrop" aria-label="Close sidebar" tabindex="-1" onclick={closeDrawer}></button>{/if}
  <aside class="side" aria-label="Chat sidebar" id="chat-sidebar" class:drawer-open={drawerOpen} bind:this={sidebar}>
    <div class="brand-row"><a class="brand" href="/" aria-label="Tether.AI home"><img class="brand-lockup" src={logo} alt="Tether" width="174" height="62" /></a><button class="drawer-close icon-button" aria-label="Close chat sidebar" onclick={closeDrawer}><Icon name="close" /></button></div>
    <button class="new new-chat" aria-label="+ New chat" onclick={() => { newConversation(); if (drawerOpen) closeDrawer() }} disabled={loading || clearing}><Icon name="plus" size={16} />New chat</button>
    <nav class="list" aria-label="Conversations">
      {#if loading}<p class="muted">Loading history…</p>{/if}
      {#each historyGroups as group (group.label)}
      {#if group.items.length}<div class="group">{group.label}</div>{/if}
      {#each group.items as item (item.id)}
        <div class="item conversation-row" class:active={current?.id === item.id}>
          <button class:active={current?.id === item.id} class="row conversation" title={item.model_id} aria-current={current?.id === item.id ? 'page' : undefined} onclick={() => { openConversation(item.id); if (drawerOpen) closeDrawer() }} disabled={clearing}>
            <span>{item.title || 'New chat'}</span>
            {#if sessions[item.id]?.streaming}<span class="chat-activity">Responding…</span>{/if}
          </button>
          <button class="del delete-chat" aria-label={`Delete ${item.title || 'New chat'}`} title="Delete chat" onclick={() => askDelete(item)} disabled={clearing}><Icon name="close" size={14} /></button>
        </div>
      {/each}{/each}
      {#if !loading && !conversations.length}<p class="muted history-empty">Your conversations will appear here.</p>{/if}
    </nav>
    <button class="clear clear-chats" onclick={() => askDelete()} disabled={loading || clearing || !conversations.length}>Clear all chats</button>
    <div class="foot sidebar-footer">
      <section class="providers" aria-label="Provider status">
        {#each providerStatus as provider, index (provider.name)}
          <div class="status"><span class="dot" class:unavailable={!provider.ok} aria-hidden="true"></span><span class="provider-description" title={provider.error || ''}><span class="provider-name">{provider.name}</span> · <span>{provider.ok ? 'Ready' : 'Unavailable'}</span></span>{#if index === 0}<button class="refresh refresh-models" onclick={refreshModels} disabled={loading || clearing} aria-label="Refresh models" title="Refresh providers"><Icon name="refresh" size={14} /></button>{/if}</div>
        {:else}<button class="refresh refresh-models" onclick={refreshModels} disabled={loading || clearing} aria-label="Refresh models" title="Refresh providers"><Icon name="refresh" size={14} /></button>{/each}
      </section>
        <div class="toggle theme-toggle" role="group" aria-label="Theme">
          <button aria-label="Light theme" aria-pressed={theme === 'light'} title="Light theme" onclick={() => { if (theme !== 'light') toggleTheme() }}><Icon name="sun" size={17} /></button>
          <button aria-label="Dark theme" aria-pressed={theme === 'dark'} title="Dark theme" onclick={() => { if (theme !== 'dark') toggleTheme() }}><Icon name="moon" size={17} /></button>
        </div>
    </div>
  </aside>
  <main class="main" inert={drawerOpen}>
    <header class="top">
      <button class="drawer-toggle icon-button" bind:this={drawerToggle} aria-label="Open chat sidebar" aria-controls="chat-sidebar" aria-expanded={drawerOpen} onclick={openDrawer}><Icon name="menu" /></button>
      <ModelPicker {models} value={selectedModel} disabled={loading || working || clearing} onchange={changeModel} />
      <div class="header-actions">
        {#if developerMode}<span class="dev-badge" role="status" aria-label="Developer mode">Dev mode</span>{/if}

      </div>
    </header>
    {#if error || active?.error}<div class="error" role="alert" tabindex="-1" bind:this={errorBanner}>{error || active.error}</div>{/if}
    <div class="scroll messages" role="log" aria-label="Conversation messages" bind:this={log} onscroll={() => { followOutput = log.scrollHeight - log.scrollTop - log.clientHeight < 100 }}>
      <div class="col message-column">
      {#if !messages.length}
        <div class="empty-state"><img class="brand-lockup empty-logo" src={logo} alt="Tether" width="174" height="62" /><p class="eyebrow">A direct line to your models</p><h1>A little closer.<br />A lot more local.</h1><p>{selectedModel ? 'A fresh conversation. What’s on your mind?' : 'Choose a model above to start a conversation.'}</p>{#if !loading && !models.length}<p class="muted">Start a local model provider, then refresh models.</p>{/if}</div>
      {/if}
      {#each messages as message (message.id)}
        <article class:bot={message.role !== 'user'} class:user={message.role === 'user'} aria-label={`${message.role} message`}>
          <div class="sr message-label">{message.role === 'user' ? 'You' : message.role === 'assistant' ? 'Tether' : message.role === 'tool' ? 'Tool result' : message.role}</div>
          {#if message.role === 'assistant' && message.content}<MessageContent content={message.content} />
          {:else}<div class="message-content">{message.role === 'tool' ? toolResultText(message.content) : message.content || (streaming && message.role === 'assistant' && !message.tool_calls?.length ? 'Thinking…' : '')}</div>{/if}
          {#each message.tool_calls || [] as call (call.id)}<ToolCall {call} partial={message.partial} />{/each}
          {#if message.partial}<small class="partial">Incomplete response</small>{/if}
        </article>
      {/each}
      </div>
      <div bind:this={bottom}></div>
    </div>
    <footer class="dock composer-area">
    <Attachments files={active?.attachments || []} disabled={locked || active?.uploading} onremove={removeAttachment} {supportsVision} />
    <form class="composer" aria-label="Message composer" onsubmit={send} ondragover={droppedFiles} ondrop={droppedFiles}>
      <input class="sr" type="file" tabindex="-1" aria-label="Attach files" accept=".txt,.md,.csv,.json,.log,.pdf,.docx,.pptx,.xlsx,.png,.jpg,.jpeg,.gif,.webp" multiple bind:this={filePicker} onchange={event => { attachFiles([...event.currentTarget.files]); event.currentTarget.value = '' }} />
      <label class="sr" for="message">Message</label>
      <textarea id="message" bind:this={composer} value={draft} oninput={(event) => setDraft(event.currentTarget.value)} placeholder={selectedModel ? 'Message your model…' : 'Choose a model to get started'} rows="2" disabled={!selectedModel || locked} onkeydown={(event) => { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); send(event) } }}></textarea>
      <div class="composer-actions">
        <button type="button" class="attach-button icon-button" aria-label="Attach text, PDF, Office or images" title="Attach text, PDFs, Office files or images, or drop them on the message box" onclick={() => filePicker?.click()} disabled={!selectedModel || locked || active?.uploading}><Icon name="paperclip" /></button>
        {#if streaming}<button type="button" class="send stop" aria-label="Stop response" title="Stop response" onclick={() => active?.controller?.abort()}><Icon name="stop" /></button>{:else}<button type="submit" class="send" aria-label="Send" title="Send" disabled={!selectedModel || locked || attachmentPending || !draft.trim()}><Icon name="arrow" /></button>{/if}
      </div>
    </form>
    <p class="hint composer-hint" role="status">{attachmentPending ? 'Preparing attachments… You can send when they are ready.' : streaming ? 'Generating response… · Stays on this device' : 'Enter to send · Shift + Enter for a new line · Stays on this device'}</p>
    </footer>
  </main>
</div>

<dialog class="delete-dialog" bind:this={confirmDialog} aria-labelledby="delete-heading" oncancel={(event) => { if (clearing) event.preventDefault() }} onclose={() => { deletion = null }}>
  <h2 id="delete-heading">{deletion?.id ? 'Delete this chat?' : 'Clear all chats?'}</h2>
  <p>{deletion?.id ? `“${deletion.title}” and its complete history will be permanently deleted.` : 'All conversations and their complete histories will be permanently deleted.'} Active responses will stop. This cannot be undone.</p>
  <div class="dialog-actions"><button onclick={() => confirmDialog.close()} disabled={clearing}>Cancel</button><button class="danger-button" onclick={deleteChats} disabled={clearing}>{clearing ? 'Deleting…' : deletion?.id ? 'Delete chat' : 'Delete all chats'}</button></div>
</dialog>
