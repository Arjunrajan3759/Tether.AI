<script>
  let { name, size = 18 } = $props()
  const paths = {
    paperclip: 'm21 11-8 8a6 6 0 0 1-8.5-8.5l9-9a4 4 0 0 1 5.7 5.7l-9 9a2 2 0 0 1-2.8-2.8L16 5',
    plus: 'M12 5v14M5 12h14', arrow: 'M12 19V5m-7 7 7-7 7 7',
    chevron: 'm6 9 6 6 6-6', close: 'm6 6 12 12M6 18 18 6',
    menu: 'M4 6h16M4 12h16M4 18h16',
    refresh: 'M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5',
    trash: 'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7',
    moon: 'M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5Z',
    sun: 'M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4',
    copy: 'M9 9h11v11H9ZM5 15H3V3h12v2', stop: 'M6 6h12v12H6Z',
  }
</script>

<svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width={name === 'arrow' ? 2.2 : ['sun', 'moon'].includes(name) ? 1.8 : 2} stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  {#if name === 'sun'}<circle cx="12" cy="12" r="4" />{/if}
  <path d={paths[name] || ''} />
</svg>
