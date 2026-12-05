<script>
  import { onDestroy } from 'svelte'
  import Icon from './Icon.svelte'
  import hljs from 'highlight.js/lib/core'
  import cpp from 'highlight.js/lib/languages/cpp'
  import rust from 'highlight.js/lib/languages/rust'
  import python from 'highlight.js/lib/languages/python'
  import javascript from 'highlight.js/lib/languages/javascript'
  import typescript from 'highlight.js/lib/languages/typescript'
  import bash from 'highlight.js/lib/languages/bash'
  import powershell from 'highlight.js/lib/languages/powershell'
  import go from 'highlight.js/lib/languages/go'
  import json from 'highlight.js/lib/languages/json'
  import sql from 'highlight.js/lib/languages/sql'
  import xml from 'highlight.js/lib/languages/xml'
  import css from 'highlight.js/lib/languages/css'
  import DOMPurify from 'dompurify'
  import { copyText } from './clipboard.js'

  for (const [name, grammar] of Object.entries({ cpp, rust, python, javascript, typescript, bash, powershell, go, json, sql, xml, css })) hljs.registerLanguage(name, grammar)
  let { code, language = '' } = $props()
  let status = $state('')
  let timer
  const label = $derived(language.trim().split(/\s+/)[0] || 'text')
  const highlighted = $derived.by(() => {
    const grammar = hljs.getLanguage(label) ? label : 'plaintext'
    return grammar === 'plaintext' ? null : DOMPurify.sanitize(hljs.highlight(code, { language: grammar, ignoreIllegals: true }).value)
  })
  async function copy() {
    try { await copyText(code); status = 'Copied' } catch { status = 'Copy failed' }
    clearTimeout(timer)
    timer = setTimeout(() => { status = '' }, 2000)
  }
  onDestroy(() => clearTimeout(timer))
</script>

<section class="code-block" aria-label={`${label} code block`}>
  <div class="code-toolbar"><span>{label}</span><button type="button" class="copy-button" aria-label={`Copy ${label} code`} onclick={copy}><Icon name="copy" size={15} /><span aria-live="polite">{status || 'Copy'}</span></button></div>
  <pre><code>{#if highlighted !== null}{@html highlighted}{:else}{code}{/if}</code></pre>
</section>
