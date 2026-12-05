<script>
  import { tick } from 'svelte'
  import Icon from './Icon.svelte'
  let { models = [], value = '', disabled = false, onchange } = $props()
  let open = $state(false)
  let active = $state(0)
  let trigger = $state(), list = $state()
  const selected = $derived(models.find(model => model.id === value))
  async function show() {
    if (disabled) return
    open = true
    active = Math.max(0, models.findIndex(model => model.id === value))
    await tick()
    list?.focus()
    document.getElementById(`model-option-${active}`)?.scrollIntoView({ block: 'nearest' })
  }
  function choose(model) { open = false; trigger?.focus(); onchange(model.id) }
  async function keydown(event) {
    if (event.key === 'Escape') { event.preventDefault(); open = false; trigger?.focus() }
    else if (event.key === 'Tab') open = false
    else if (['ArrowDown', 'ArrowUp', 'Home', 'End'].includes(event.key)) {
      event.preventDefault()
      active = event.key === 'Home' ? 0 : event.key === 'End' ? models.length - 1 : (active + (event.key === 'ArrowDown' ? 1 : -1) + models.length) % models.length
      await tick()
      document.getElementById(`model-option-${active}`)?.scrollIntoView({ block: 'nearest' })
    } else if (event.key === 'Enter' || event.key === ' ') { event.preventDefault(); if (models[active]) choose(models[active]) }
  }
</script>

<svelte:window onclick={(event) => { if (open && !trigger?.contains(event.target) && !list?.contains(event.target)) open = false }} />
<div class="model-picker">
  <span class="model-label" id="model-label">Model</span>
  <button type="button" class="model model-trigger" bind:this={trigger} aria-label="Model" aria-haspopup="listbox" aria-expanded={open} aria-controls="model-options" {disabled} onclick={() => open ? open = false : show()} onkeydown={(event) => { if (event.key === 'ArrowDown' || event.key === 'ArrowUp') { event.preventDefault(); show() } }}>
    <span class="model-selection">{#if selected}<span class="model-name">{selected.name}</span><span class="model-provider">{selected.provider}</span>{:else}{value ? `${value} (unavailable)` : 'Choose a local model'}{/if}</span><Icon name="chevron" size={14} />
  </button>
  {#if open}
    <div class="model-options" id="model-options" role="listbox" aria-labelledby="model-label" aria-activedescendant={`model-option-${active}`} tabindex="-1" bind:this={list} onkeydown={keydown}>
      {#each models as model, index (model.id)}
        <button type="button" role="option" aria-label={`${model.name} · ${model.provider}`} id={`model-option-${index}`} tabindex="-1" aria-selected={value === model.id} class:highlighted={active === index} onclick={() => choose(model)}>{model.name}<small>{model.provider}</small></button>
      {:else}<p class="muted">No models available. Refresh providers.</p>{/each}
    </div>
  {/if}
</div>
