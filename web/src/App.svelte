<script>
  import { onMount, tick } from 'svelte'
  import { api, streamChat } from './api.js'
  import ToolCall from './ToolCall.svelte'
  import MessageContent from './MessageContent.svelte'
  import ModelPicker from './ModelPicker.svelte'
  import Icon from './Icon.svelte'

  let drawerOpen = $state(false), drawerToggle, sidebar
  const historyGroups = $derived([
    { label: 'Today', items: conversations.filter(item => new Date(item.updated_at).toDateString() === new Date().toDateString()) },
    { label: 'Earlier', items: conversations.filter(item => new Date(item.updated_at).toDateString() !== new Date().toDateString()) },
  ])
  function closeDrawer() { drawerOpen = false; tick().then(() => drawerToggle?.focus()) }
  async function openDrawer() { drawerOpen = true; await tick(); sidebar?.querySelector('button')?.focus() }
  function drawerKeyboard(event) {
    if (!drawerOpen) return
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
  let followOutput = true, viewVersion = 0, listVersion = 0, disposed = false
  const active = $derived(current ? sessions[current.id] : null)
  const messages = $derived(active?.messages || [])
  const streaming = $derived(active?.streaming || false)
  const draft = $derived(active?.draft ?? freshDraft)
  const locked = $derived(loading || working || clearing || streaming)

  function toggleTheme() {
    theme = theme === 'dark' ? 'light' : 'dark'
    document.documentElement.dataset.theme = theme
    try { localStorage.setItem('tether.theme', theme) } catch {}
  }
  function setDraft(value) { if (active) active.draft = value; else freshDraft = value }
  function sessionFor(metadata) {
    if (!sessions[metadata.id]) sessions[metadata.id] = { messages: [], draft: '', streaming: false, loaded: false, error: '', removed: false, controller: null }
    return sessions[metadata.id]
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
    if (session.loaded || session.streaming) { working = false; await scrollToEnd(id); return }
    working = true
    try {
      const data = await api(`/api/conversations/${encodeURIComponent(id)}`)
      if (session.removed || disposed) return
      session.messages = data.messages
      session.loaded = true
      if (version === viewVersion) { current = data.conversation; await scrollToEnd(id) }
    } catch (failure) { if (version === viewVersion) error = failure.message }
    finally { if (version === viewVersion) working = false }
  }
  function toolResultText(content) {
    try { const result = JSON.parse(content); return result.error?.message || JSON.stringify(result, null, 2) } catch { return content }
  }
  async function send(event) {
    event.preventDefault()
    if (locked || !draft.trim() || !selectedModel) return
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
    for (const [, session] of affected) { session.removed = true; session.controller?.abort() }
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
    return () => { disposed = true; for (const session of Object.values(sessions)) session.controller?.abort() }
  })
</script>

<svelte:head><title>Tether.AI · Local chat</title></svelte:head>
<svelte:window onkeydown={drawerKeyboard} onresize={() => { if (window.innerWidth >= 760) drawerOpen = false }} />

<div class="workspace">
  {#if drawerOpen}<button class="drawer-backdrop" aria-label="Close sidebar" tabindex="-1" onclick={closeDrawer}></button>{/if}
  <aside aria-label="Chat sidebar" id="chat-sidebar" class:drawer-open={drawerOpen} bind:this={sidebar}>
    <div class="brand-row"><a class="brand" href="/" aria-label="Tether.AI home"><span class="brand-mark" aria-hidden="true">t</span><span class="wordmark">Tether</span></a><button class="drawer-close icon-button" aria-label="Close chat sidebar" onclick={closeDrawer}><Icon name="close" /></button></div>
    <button class="new-chat" aria-label="+ New chat" onclick={() => { newConversation(); if (drawerOpen) closeDrawer() }} disabled={loading || clearing}><Icon name="plus" size={16} />New chat</button>
    <nav aria-label="Conversations">
      {#if loading}<p class="muted">Loading history…</p>{/if}
      {#each historyGroups as group (group.label)}
      {#if group.items.length}<h2 class="history-label">{group.label}</h2>{/if}
      {#each group.items as item (item.id)}
        <div class="conversation-row">
          <button class:active={current?.id === item.id} class="conversation" title={`${item.title || 'New chat'} — ${item.model_id}`} aria-current={current?.id === item.id ? 'page' : undefined} onclick={() => { openConversation(item.id); if (drawerOpen) closeDrawer() }} disabled={clearing}>
            <span title={item.title || 'New chat'}>{item.title || 'New chat'}</span><small title={item.model_id}>{item.model_id}</small>
            {#if sessions[item.id]?.streaming}<span class="chat-activity">Responding…</span>{/if}
          </button>
          <button class="delete-chat" aria-label={`Delete ${item.title || 'New chat'}`} title="Delete chat" onclick={() => askDelete(item)} disabled={clearing}><Icon name="trash" size={15} /></button>
        </div>
      {/each}{/each}
      {#if !loading && !conversations.length}<p class="muted history-empty">Your conversations will appear here.</p>{/if}
    </nav>
    <button class="clear-chats" onclick={() => askDelete()} disabled={loading || clearing || !conversations.length}><Icon name="trash" size={15} />Clear all chats</button>
    <section class="providers" aria-label="Provider status">
      <h2 class="sr-only">Providers</h2><button class="text-button icon-button refresh-models" onclick={refreshModels} disabled={loading || clearing} aria-label="Refresh models" title="Refresh models"><Icon name="refresh" size={16} /></button>
      {#each providerStatus as provider (provider.name)}<p><span class="status-dot" class:available={provider.ok} aria-hidden="true"></span><span>{provider.name}</span><small title={provider.error || ''}>{provider.ok ? 'Ready' : 'Unavailable'}</small></p>{/each}
    </section>
  </aside>
  <main inert={drawerOpen}>
    <header>
      <button class="drawer-toggle icon-button" bind:this={drawerToggle} aria-label="Open chat sidebar" aria-controls="chat-sidebar" aria-expanded={drawerOpen} onclick={openDrawer}><Icon name="menu" /></button>
      <ModelPicker {models} value={selectedModel} disabled={loading || working || clearing} onchange={changeModel} />
      <div class="header-actions">
        {#if developerMode}<span class="dev-badge" role="status" aria-label="Developer mode">Dev mode</span>{/if}
        <button class="theme-toggle" aria-label="Dark mode" aria-pressed={theme === 'dark'} title={`Switch to ${theme === 'dark' ? 'light' : 'dark'} mode`} onclick={toggleTheme}>
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">{#if theme === 'dark'}<path d="M20.9 13.2A9 9 0 0 1 10.8 3.1 9 9 0 1 0 20.9 13.2Z" />{:else}<circle cx="12" cy="12" r="4" /><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.4 1.4m11.2 11.2L19 19M5 19l1.4-1.4M17.6 6.4 19 5" />{/if}</svg>
          <span>{theme === 'dark' ? 'Dark' : 'Light'}</span>
        </button>
      </div>
    </header>
    {#if error || active?.error}<div class="error" role="alert">{error || active.error}</div>{/if}
    <div class="messages" role="log" aria-label="Conversation messages" bind:this={log} onscroll={() => { followOutput = log.scrollHeight - log.scrollTop - log.clientHeight < 100 }}>
      {#if !messages.length}
        <div class="empty-state"><div class="empty-mark" aria-hidden="true">t</div><p class="eyebrow">A direct line to your models</p><h1>A little closer.<br />A lot more local.</h1><p>{selectedModel ? 'A fresh conversation. What’s on your mind?' : 'Choose a model above to start a conversation.'}</p>{#if !loading && !models.length}<p class="muted">Start a local model provider, then refresh models.</p>{/if}</div>
      {/if}
      {#each messages as message (message.id)}
        <article class:user={message.role === 'user'} aria-label={`${message.role} message`}>
          <div class="message-label">{message.role === 'user' ? 'You' : message.role === 'assistant' ? 'Tether' : message.role === 'tool' ? 'Tool result' : message.role}</div>
          {#if message.role === 'assistant' && message.content}<MessageContent content={message.content} />
          {:else}<div class="message-content">{message.role === 'tool' ? toolResultText(message.content) : message.content || (streaming && message.role === 'assistant' && !message.tool_calls?.length ? 'Thinking…' : '')}</div>{/if}
          {#each message.tool_calls || [] as call (call.id)}<ToolCall {call} partial={message.partial} />{/each}
          {#if message.partial}<small class="partial">Incomplete response</small>{/if}
        </article>
      {/each}
      <div bind:this={bottom}></div>
    </div>
    <footer class="composer-area">
    <form class="composer" onsubmit={send}>
      <label class="sr-only" for="message">Message</label>
      <textarea id="message" bind:this={composer} value={draft} oninput={(event) => setDraft(event.currentTarget.value)} placeholder={selectedModel ? 'Message your model…' : 'Choose a model to get started'} rows="2" disabled={!selectedModel || locked} onkeydown={(event) => { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); send(event) } }}></textarea>
      <div class="composer-actions">
        {#if streaming}<button type="button" class="send stop" aria-label="Stop response" title="Stop response" onclick={() => active?.controller?.abort()}><Icon name="stop" /></button>{:else}<button type="submit" class="send" aria-label="Send" title="Send" disabled={!selectedModel || locked || !draft.trim()}><Icon name="arrow" /></button>{/if}
      </div>
    </form>
    <p class="composer-hint muted" role="status">{streaming ? 'Generating response… · Stays on this device' : 'Enter to send · Shift + Enter for a new line · Stays on this device'}</p>
    </footer>
  </main>
</div>

<dialog class="delete-dialog" bind:this={confirmDialog} aria-labelledby="delete-heading" oncancel={(event) => { if (clearing) event.preventDefault() }} onclose={() => { deletion = null }}>
  <h2 id="delete-heading">{deletion?.id ? 'Delete this chat?' : 'Clear all chats?'}</h2>
  <p>{deletion?.id ? `“${deletion.title}” and its complete history will be permanently deleted.` : 'All conversations and their complete histories will be permanently deleted.'} Active responses will stop. This cannot be undone.</p>
  <div class="dialog-actions"><button onclick={() => confirmDialog.close()} disabled={clearing}>Cancel</button><button class="danger-button" onclick={deleteChats} disabled={clearing}>{clearing ? 'Deleting…' : deletion?.id ? 'Delete chat' : 'Delete all chats'}</button></div>
</dialog>
