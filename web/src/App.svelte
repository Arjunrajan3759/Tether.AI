<script>
  import { onMount, tick } from 'svelte'
  import { api, streamChat } from './api.js'
  import ToolCall from './ToolCall.svelte'

  let models = $state([])
  let providerStatus = $state([])
  let conversations = $state([])
  let current = $state(null)
  let messages = $state([])
  let selectedModel = $state('')
  let draft = $state('')
  let loading = $state(true)
  let working = $state(false)
  let streaming = $state(false)
  let error = $state('')
  let developerMode = $state(false)
  let theme = $state(document.documentElement.dataset.theme || 'light')
  function toggleTheme() {
    theme = theme === 'dark' ? 'light' : 'dark'
    document.documentElement.dataset.theme = theme
    try { localStorage.setItem('tether.theme', theme) } catch {}
  }
  let picker, composer, bottom, log
  let abortController
  let followOutput = true
  function toolResultText(content) {
    try { const result = JSON.parse(content); return result.error?.message || JSON.stringify(result, null, 2) } catch { return content }
  }
  const locked = $derived(loading || working || streaming)

  function remember(id) {
    try { localStorage.setItem('tether.conversation', id) } catch {}
  }
  async function refreshModels() {
    try {
      const data = await api('/api/models')
      models = data.models
      providerStatus = data.provider_status
    } catch (failure) { error = failure.message }
  }
  async function refreshConversations() {
    conversations = (await api('/api/conversations')).conversations
  }
  async function openConversation(id) {
    working = true
    error = ''
    try {
      const data = await api(`/api/conversations/${encodeURIComponent(id)}`)
      current = data.conversation
      messages = data.messages
      selectedModel = current.model_id
      remember(id)
      followOutput = true
      await scrollToEnd()
    } catch (failure) { error = failure.message }
    finally { working = false }
  }
  async function newConversation() {
    if (!selectedModel) { picker?.focus(); return }
    working = true
    error = ''
    try {
      current = await api('/api/conversations', {
        method: 'POST', body: JSON.stringify({ model_id: selectedModel }),
      })
      messages = []
      draft = ''
      remember(current.id)
      await refreshConversations()
      await tick()
      composer?.focus()
    } catch (failure) {
      error = failure.message
      selectedModel = current?.model_id || ''
    } finally { working = false }
  }
  async function changeModel() {
    if (selectedModel && selectedModel !== current?.model_id) await newConversation()
  }
  async function scrollToEnd() {
    await tick()
    if (followOutput) bottom?.scrollIntoView({ block: 'end' })
  }
  async function send(event) {
    event.preventDefault()
    if (!current || locked || !draft.trim()) return
    const text = draft.trim()
    const id = current.id
    const previousCount = messages.length
    error = ''
    draft = ''
    streaming = true
    followOutput = true
    messages = [...messages, { id: 'sending-user', role: 'user', content: text },
      { id: 'sending-assistant', role: 'assistant', content: '', partial: false, tool_calls: [] }]
    abortController = new AbortController()
    try {
      await streamChat(id, text, abortController.signal, token => {
        messages.find(item => item.id === 'sending-assistant').content += token
        scrollToEnd()
      }, {
        onToolCall(call) {
          const assistant = messages.find(item => item.id === 'sending-assistant')
          const index = assistant.tool_calls.findIndex(item => item.id === call.id)
          if (index < 0) assistant.tool_calls.push(call)
          else assistant.tool_calls[index] = call
          scrollToEnd()
        },
        onToolResult(result) {
          messages.push({ id: `sending-tool-${result.tool_call_id}`, role: 'tool', content: result.content, tool_call_id: result.tool_call_id })
          scrollToEnd()
        },
      })
    } catch (failure) {
      error = failure.name === 'AbortError' ? 'Response stopped.' : failure.message
    } finally {
      try {
        // A disconnected stream may still be committing its partial response.
        let data
        for (let attempt = 0; attempt < 12; attempt++) {
          data = await api(`/api/conversations/${encodeURIComponent(id)}`)
          if (data.messages.length >= previousCount + 2) break
          await new Promise(resolve => setTimeout(resolve, 50))
        }
        current = data.conversation
        messages = data.messages
        if (messages.length === previousCount) draft = text
        await refreshConversations()
        await scrollToEnd()
      } catch (failure) { error = failure.message }
      streaming = false
      abortController = null
      await tick()
      composer?.focus()
    }
  }
  onMount(() => {
    let disposed = false
    ;(async () => {
      try {
        await Promise.all([refreshModels(), refreshConversations(), api('/api/health').then(info => { developerMode = info.dev === true })])
        let id
        try { id = localStorage.getItem('tether.conversation') } catch {}
        if (!disposed && id && conversations.some(item => item.id === id)) await openConversation(id)
      } catch (failure) { error = failure.message }
      finally { loading = false }
    })()
    return () => { disposed = true; abortController?.abort() }
  })
</script>

<svelte:head><title>Tether.AI · Local chat</title></svelte:head>

<div class="workspace">
  <aside aria-label="Chat sidebar">
    <a class="brand" href="/" aria-label="Tether.AI home"><span class="brand-mark" aria-hidden="true">t.</span>Tether<span class="brand-suffix">.AI</span></a>
    <p class="eyebrow">YOUR LOCAL WORKSPACE</p>
    <button class="new-chat" onclick={newConversation} disabled={locked}>+ New chat</button>
    <nav aria-label="Conversations">
      <h2>Conversations <span>{conversations.length}</span></h2>
      {#if loading}<p class="muted">Loading history…</p>{/if}
      {#each conversations as item (item.id)}
        <button class:active={current?.id === item.id} class="conversation" aria-current={current?.id === item.id ? 'page' : undefined} onclick={() => openConversation(item.id)} disabled={locked}>
          <span title={item.title || 'New chat'}>{item.title || 'New chat'}</span><small title={item.model_id}>{item.model_id}</small>
        </button>
      {:else}{#if !loading}<p class="muted">Your conversations will appear here.</p>{/if}{/each}
    </nav>
    <section class="providers" aria-label="Provider status">
      <h2>Providers <button class="text-button" onclick={refreshModels} disabled={locked} aria-label="Refresh models">Refresh</button></h2>
      {#each providerStatus as provider (provider.name)}
        <p><span class="status-dot" class:available={provider.ok} aria-hidden="true"></span><span>{provider.name}</span><small title={provider.error || ''}>{provider.ok ? 'Ready' : 'Unavailable'}</small></p>
      {/each}
    </section>
    <p class="local-note">Your conversations stay on this device.</p>
  </aside>
  <main>
    <header>
      <div class="model-field"><label for="model">Model</label>
        <select id="model" bind:this={picker} bind:value={selectedModel} onchange={changeModel} disabled={locked}>
          <option value="" disabled>Choose a local model</option>
          {#if selectedModel && !models.some(item => item.id === selectedModel)}<option value={selectedModel}>{selectedModel} (unavailable)</option>{/if}
          {#each models as model (model.id)}<option value={model.id}>{model.name} · {model.provider}</option>{/each}
        </select>
      </div>
      <div class="header-actions">
        {#if developerMode}<span class="dev-badge" role="status" aria-label="Developer mode">Dev mode</span>{/if}
        <span class="workspace-label">LOCAL CHAT</span>
        <button class="theme-toggle" aria-label="Dark mode" aria-pressed={theme === 'dark'} title={`Switch to ${theme === 'dark' ? 'light' : 'dark'} mode`} onclick={toggleTheme}>
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
            {#if theme === 'dark'}<path d="M20.9 13.2A9 9 0 0 1 10.8 3.1 9 9 0 1 0 20.9 13.2Z" />{:else}<circle cx="12" cy="12" r="4" /><path d="M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.4 1.4m11.2 11.2L19 19M5 19l1.4-1.4M17.6 6.4 19 5" />{/if}
          </svg>
          <span>{theme === 'dark' ? 'Dark' : 'Light'}</span>
        </button>
      </div>
    </header>
    {#if error}<div class="error" role="alert">{error}</div>{/if}
    <div class="messages" role="log" aria-label="Conversation messages" bind:this={log} onscroll={() => { followOutput = log.scrollHeight - log.scrollTop - log.clientHeight < 100 }}>
      {#if !current}
        <div class="empty-state"><div class="empty-mark" aria-hidden="true">t.</div><p class="eyebrow">A DIRECT LINE TO YOUR MODELS</p><h1>A little closer.<br />A lot more local.</h1><p>Choose a model above to start a conversation.</p>{#if !loading && !models.length}<p class="muted">Start a local model provider, then refresh models.</p>{/if}</div>
      {:else if !messages.length}
        <div class="empty-state"><h1>What’s on your mind?</h1><p>Your conversation with {current.model_id} is ready.</p></div>
      {/if}
      {#each messages as message (message.id)}
        <article class:user={message.role === 'user'} aria-label={`${message.role} message`}>
          <div class="message-label">{message.role === 'user' ? 'You' : message.role === 'assistant' ? 'Tether' : message.role === 'tool' ? 'Tool result' : message.role}</div>
          <div class="message-content">{message.role === 'tool' ? toolResultText(message.content) : message.content || (streaming && message.role === 'assistant' && !message.tool_calls?.length ? 'Thinking…' : '')}</div>
          {#each message.tool_calls || [] as call (call.id)}<ToolCall {call} partial={message.partial} />{/each}
          {#if message.partial}<small class="partial">Incomplete response</small>{/if}
        </article>
      {/each}
      <div bind:this={bottom}></div>
    </div>
    <form class="composer" onsubmit={send}>
      <label class="sr-only" for="message">Message</label>
      <textarea id="message" bind:this={composer} bind:value={draft} placeholder={current ? 'Message your model…' : 'Choose a model to get started'} rows="2" disabled={!current || loading || working || streaming} onkeydown={(event) => { if (event.key === 'Enter' && !event.shiftKey && !event.isComposing) { event.preventDefault(); send(event) } }}></textarea>
      <div class="composer-actions"><span class="muted" role="status">{streaming ? 'Generating response…' : 'Enter to send · Shift + Enter for a new line'}</span>
        {#if streaming}<button type="button" onclick={() => abortController?.abort()}>Stop response</button>{:else}<button type="submit" class="send" disabled={!current || locked || !draft.trim()}>Send <span aria-hidden="true">↑</span></button>{/if}
      </div>
    </form>
  </main>
</div>
