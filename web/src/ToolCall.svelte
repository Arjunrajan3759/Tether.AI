<script>
  let { call, partial = false } = $props()
  function formatArguments(value) {
    try { return JSON.stringify(JSON.parse(value), null, 2) } catch { return value || 'Waiting for arguments…' }
  }
</script>

<section class="tool-call" aria-label={`Tool call ${call.function.name || 'pending'}`}>
  <div><span>Tool request</span><code>{call.function.name || 'Receiving tool name…'}</code></div>
  <details open>
    <summary>Arguments</summary>
    <pre>{formatArguments(call.function.arguments)}</pre>
  </details>
  {#if partial}<small>Incomplete tool request</small>{/if}
</section>

<style>
  .tool-call { margin-top: 14px; padding: 14px; border: 1px solid var(--border); border-radius: 8px; background: var(--tool-bg); }
  .tool-call > div { display: flex; gap: 12px; align-items: baseline; flex-wrap: wrap; }
  span, summary, small { color: var(--muted); font-size: 11px; }
  code { font-size: 12px; color: var(--accent); overflow-wrap: anywhere; }
  details { margin-top: 12px; }
  summary { cursor: pointer; }
  pre { font-size: 12px; line-height: 1.7; white-space: pre-wrap; overflow-wrap: anywhere; margin-bottom: 0; }
  small { display: block; margin-top: 10px; }
</style>
