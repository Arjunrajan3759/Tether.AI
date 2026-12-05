export async function api(path, options = {}) {
  const response = await fetch(path, {
    ...options,
    headers: { ...(options.body instanceof FormData ? {} : { 'Content-Type': 'application/json' }), ...options.headers },
  })
  const data = await response.json()
  if (!response.ok) throw new Error(data.error?.message || `Request failed (${response.status})`)
  return data
}

export async function streamChat(conversationId, message, signal, onToken, events = {}) {
  const response = await fetch('/api/chat/stream', {
    method: 'POST', signal,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ conversation_id: conversationId, message }),
  })
  if (!response.ok) {
    const data = await response.json()
    throw new Error(data.error?.message || 'Could not start the response.')
  }
  if (!response.headers.get('content-type')?.startsWith('text/event-stream') || !response.body) {
    throw new Error('The server did not return a response stream.')
  }
  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''
  try {
    while (true) {
      const { done, value } = await reader.read()
      buffer += decoder.decode(value, { stream: !done })
      let separator
      while ((separator = /\r?\n\r?\n/.exec(buffer))) {
        const frame = buffer.slice(0, separator.index)
        buffer = buffer.slice(separator.index + separator[0].length)
        let type = 'message'
        const data = []
        for (const line of frame.split(/\r?\n/)) {
          if (line.startsWith('event:')) type = line.slice(6).trim()
          if (line.startsWith('data:')) data.push(line.slice(5).replace(/^ /, ''))
        }
        if (!['token', 'tool_call', 'tool_result', 'error', 'done'].includes(type)) continue
        const payload = data.length ? JSON.parse(data.join('\n')) : {}
        if (type === 'token' && typeof payload.content === 'string') onToken(payload.content)
        if (type === 'tool_call') events.onToolCall?.(payload)
        if (type === 'tool_result') events.onToolResult?.(payload)
        if (type === 'error') throw new Error(payload.message || 'The model could not finish its response.')
        if (type === 'done') return
      }
      if (done) throw new Error('The response ended before completion. Partial text was saved.')
    }
  } finally {
    await reader.cancel().catch(() => {})
    reader.releaseLock()
  }
}
