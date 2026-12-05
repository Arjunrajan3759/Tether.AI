<script>
  import { onDestroy } from 'svelte'
  import Icon from './Icon.svelte'
  import { marked } from 'marked'
  import DOMPurify from 'dompurify'
  import CodeBlock from './CodeBlock.svelte'
  import { copyText } from './clipboard.js'
  let { content = '' } = $props()
  let status = $state('')
  let timer
  const parts = $derived.by(() => {
    const tokens = marked.lexer(content, { gfm: true, breaks: true })
    const parts = []
    let group = []
    function flush() {
      if (!group.length) return
      group.links = tokens.links
      const html = DOMPurify.sanitize(marked.parser(group, { gfm: true, breaks: true }), {
        USE_PROFILES: { html: true },
        FORBID_TAGS: ['img', 'iframe', 'style', 'form', 'input', 'button', 'video', 'audio', 'object'],
        FORBID_ATTR: ['style', 'id', 'name'],
      })
      parts.push({ type: 'markdown', html })
      group = []
    }
    for (const token of tokens) {
      if (token.type === 'code') { flush(); parts.push({ type: 'code', code: token.text, language: token.lang || '' }) }
      else group.push(token)
    }
    flush()
    return parts
  })
  async function copy() {
    try { await copyText(content); status = 'Copied' } catch { status = 'Copy failed' }
    clearTimeout(timer)
    timer = setTimeout(() => { status = '' }, 2000)
  }
  onDestroy(() => clearTimeout(timer))
</script>

<div class="formatted-message">
  {#each parts as part}
    {#if part.type === 'code'}<CodeBlock code={part.code} language={part.language} />
    {:else}<div class="markdown-content">{@html part.html}</div>{/if}
  {/each}
  {#if content}<button type="button" class="copy-button copy-response" aria-label="Copy response" onclick={copy}><Icon name="copy" size={15} /><span aria-live="polite">{status || 'Copy response'}</span></button>{/if}
</div>
