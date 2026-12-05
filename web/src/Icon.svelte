<script>
  let { name, size = 18 } = $props()
  const paths = {
    plus: 'M12 5v14M5 12h14', arrow: 'M12 19V5m-7 7 7-7 7 7',
    chevron: 'm6 9 6 6 6-6', close: 'm6 6 12 12M6 18 18 6',
    menu: 'M4 6h16M4 12h16M4 18h16',
    refresh: 'M20 7v5h-5M4 17v-5h5M6.1 7a7 7 0 0 1 11.6-2L20 8M4 16l2.3 3A7 7 0 0 0 17.9 17',
    trash: 'M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7',
    moon: 'M20 14.5A8 8 0 1 1 9.5 4a6.5 6.5 0 0 0 10.5 10.5Z',
    sun: 'M12 2v2m0 16v2M2 12h2m16 0h2M5 5l1.4 1.4m11.2 11.2L19 19M5 19l1.4-1.4M17.6 6.4 19 5',
    copy: 'M9 9h11v11H9ZM5 15H3V3h12v2', stop: 'M6 6h12v12H6Z',
  }
</script>

<svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  {#if name === 'sun'}<circle cx="12" cy="12" r="4" />{/if}
  <path d={paths[name] || ''} />
</svg>
