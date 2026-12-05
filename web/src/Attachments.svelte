<script>
  import Icon from './Icon.svelte'
  let { files = [], disabled = false, onremove, supportsVision = false } = $props()
  function size(bytes) { return bytes < 1024 ? `${bytes} B` : bytes < 1048576 ? `${(bytes / 1024).toFixed(1)} KB` : `${(bytes / 1048576).toFixed(1)} MB` }
  function type(file) { return ({ 'text/plain': 'Text', 'text/markdown': 'Markdown', 'text/csv': 'CSV', 'application/json': 'JSON', 'application/pdf': 'PDF', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document': 'DOCX', 'application/vnd.openxmlformats-officedocument.presentationml.presentation': 'PPTX', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet': 'XLSX', 'image/png': 'PNG', 'image/jpeg': 'JPEG', 'image/gif': 'GIF (first frame)', 'image/webp': 'WebP' })[file.mime] || 'File' }
  function imageFile(file) { return ['image/png', 'image/jpeg', 'image/gif', 'image/webp'].includes(file.mime) }
  function jpeg(url) { return typeof url === 'string' && url.startsWith('data:image/jpeg;base64,') }
  function status(file) {
    if (file.status === 'uploading') return 'Uploading…'
    if (file.status === 'error') return 'Could not process'
    if (file.status === 'ready') return 'Ready'
    if (!imageFile(file) && !['text/plain', 'text/markdown', 'text/csv', 'application/json', 'application/pdf', 'application/vnd.openxmlformats-officedocument.wordprocessingml.document', 'application/vnd.openxmlformats-officedocument.presentationml.presentation', 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'].includes(file.mime)) return 'Format support coming later'
    return 'Processing…'
  }
</script>

{#if files.length}
  <section class="attachment-panel" aria-label="Conversation attachments">
    <ul class="attachment-list">
      {#each files as file (file.id)}
        <li class="attachment-chip" aria-label={`Attachment ${file.filename}`}>
          <div class="attachment-summary">
            <span class="attachment-name" title={file.filename}>{file.filename}</span>
            <button type="button" class="remove-attachment" aria-label={`Remove attachment ${file.filename}`} disabled={disabled || file.status === 'uploading'} onclick={() => onremove(file)}><Icon name="close" size={15} /></button>
          </div>
          <p class="attachment-meta">{type(file)} · {size(file.size_bytes)} · <span role="status">{status(file)}</span></p>
          {#if file.error}<p class="attachment-error" role="alert">{file.error}</p>{/if}
          {#if file.status === 'ready'}
            {#each file.extracted || [] as part}
              {#if part.type === 'image_url' && jpeg(part.meta?.thumbnail)}
                <img class="attachment-thumbnail" src={part.meta.thumbnail} alt={`Thumbnail of ${file.filename}`} loading="lazy" decoding="async" />
                {#if jpeg(part.image_url)}<details class="attachment-preview"><summary>View prepared image</summary><img class="attachment-image-preview" src={part.image_url} alt={`Prepared image ${file.filename}`} loading="lazy" /></details>{/if}
              {/if}
            {/each}
            {#if file.extracted?.some(part => part.type === 'text')}<details class="attachment-preview">
              <summary>View extracted text</summary>
              {#each file.extracted || [] as part}
                {#if part.type === 'text'}{#if part.meta?.page}<small>Page {part.meta.page}</small>{/if}<pre>{part.text}</pre>{/if}
              {/each}
            </details>{/if}
          {/if}
        </li>
      {/each}
    </ul>
    {#if !supportsVision && files.some(file => imageFile(file) && file.status === 'ready')}<p class="attachment-vision-note" role="status">This model cannot inspect images. Use a vision-capable model in a new chat and attach the images there.</p>{/if}
  </section>
{/if}
