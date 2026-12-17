<script>
  import { onMount, tick } from 'svelte'
  import Fjord from './Fjord.svelte'
  import { Music, Trash2, ArrowUp, ArrowDown, Activity, ArrowDownToLine, ArrowRight, Bell, Check, ChevronRight, CircleAlert, File, FileArchive, Film, Folder, HardDrive, Link2, LogIn, LogOut, Play, Plus, Search, Settings, Upload, X } from '@lucide/svelte'
  import { request, bytes, formatDate } from './api.js'

  const stages = ['Queued', 'Downloading', 'Packing', 'Uploading', 'Ready']
  const statusLabels = { pending: 'Queued', started: 'Finding peers', downloading: 'Downloading', zipping: 'Packing ZIP', uploading: 'Uploading', completed: 'Ready', failed: 'Failed', stopped: 'Cancelled' }
  const stageIndex = { pending: 0, started: 0, downloading: 1, zipping: 2, uploading: 3, completed: 4 }
  const terminal = ['completed', 'failed', 'stopped']
  let path = $state(window.location.pathname)
  let originQuery = $state(window.location.search)
  let library = $state(null), libraryError = $state(''), loadingLibrary = $state(true)
  let searchLibrary = $state(''), sort = $state('date'), order = $state('desc')
  let authenticated = $state(false), isAdmin = $state(false), username = $state('')
  let jobs = $state({}), online = $state(false), transfersOnly = $state(false)
  let input = $state(''), uploadMode = $state(false), torrentFile = $state(null), zipped = $state(false)
  let selecting = $state(false), selectedItems = $state([])
  function exitSelection() { selecting = false; selectedItems = [] }
  const itemKey = item => `${item.type}:${item.id}`
  let searchDelay, searchRequest, searching = $state(false)
  let hiddenSources = $state([]), minSeeders = $state(0), resultSort = $state('seeders')
  let searchResults = $state(null), selection = $state(null), picks = $state([])
  let results = $derived((searchResults?.results || []).filter(r => !hiddenSources.includes(r.source) && r.seeders >= (minSeeders || 0)).sort((a,b) => resultSort === 'name' ? a.name.localeCompare(b.name) : resultSort === 'size' ? b.size_bytes - a.size_bytes : b.seeders - a.seeders))
  function stopSearch() { clearTimeout(searchDelay); searchRequest?.abort(); searching = false }
  function typeSource(event) {
    stopSearch(); selection = null; sourceError = ''; feedback = ''; searchResults = null
    const text = event.currentTarget.value.trim()
    if (text.length >= 3 && !magnet(text)) searchDelay = setTimeout(() => searchTorrents(text), 350)
  }
  async function searchTorrents(text) {
    stopSearch()
    const controller = new AbortController()
    searchRequest = controller
    searching = true; sourceError = ''; feedback = ''; selection = null
    try {
      const data = await request(`/search?${new URLSearchParams({ q: text })}`, { signal: controller.signal })
      if (!controller.signal.aborted) searchResults = data
    } catch (error) { if (!controller.signal.aborted) sourceError = error.message }
    finally { if (!controller.signal.aborted) searching = false }
  }
  let sourceBusy = $state(false), sourceError = $state(''), feedback = $state('')
  let pageData = $state(null), pageError = $state(''), pageLoading = $state(false), pageBusy = $state(false)
  let actionError = $state(''), actionBusy = $state(false)
  let player = $state(null), dialog, addField = $state(null), confirmAction = $state(null)
  let libraryRequest, pageRequest, retryTimer, socket, disposed = false
  let selectedBytes = $derived(selection?.files.filter(file => picks.includes(file.index)).reduce((total, file) => total + file.size, 0) || 0)
  let visibleJobs = $derived(Object.values(jobs).sort((a, b) => Number(terminal.includes(a.status)) - Number(terminal.includes(b.status))))
  let active = $derived(visibleJobs.find(job => !terminal.includes(job.status)))
  let activeCount = $derived(visibleJobs.filter(job => !terminal.includes(job.status)).length)
  let view = $derived(path === '/settings/verify' ? 'verify' : path === '/settings' ? 'settings' : path === '/admin' ? 'admin' : path === '/login' || path === '/register' ? 'auth' : 'library')
  let category = $state('All')
  const fileKind = item => item.type === 'folder' ? 'Folders' : item.mediaUrl ? 'Media' : /\.(zip|7z|rar|tar|gz)$/i.test(item.name) ? 'Archives' : 'Other'
  let files = $derived((library?.items || []).filter(item => category === 'All' || fileKind(item) === category))
  let folderPath = $derived(path.startsWith('/contents/') ? path : '/')
  const magnet = text => /^magnet:\?/i.test(text.trim())

  function navigate(to, transfer = false) {
    history.pushState({}, '', to)
    syncLocation(transfer)
    window.scrollTo(0, 0)
  }
  function syncLocation(transfer = window.location.hash === '#transfers') {
    path = window.location.pathname
    originQuery = window.location.search
    transfersOnly = transfer
    exitSelection(); confirmAction = null; stopSearch()
    category = 'All'
    const query = new URLSearchParams(originQuery)
    searchLibrary = query.get('q') || ''
    sort = query.get('sort') || 'date'
    order = query.get('order') || 'desc'
    actionError = ''
    if (path === '/' || path.startsWith('/contents/')) loadLibrary()
    else loadPage()
  }
  function follow(event, to, transfer = false) {
    if (event.button || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
    event.preventDefault()
    navigate(to, transfer)
  }
  function identity(data) {
    const before = authenticated
    authenticated = !!data.authenticated
    isAdmin = !!data.isAdmin
    if (data.username || !authenticated) username = data.username || ''
    if (before !== authenticated) { exitSelection(); jobs = {}; reconnect() }
  }
  function libraryParams() {
    return new URLSearchParams({ q: searchLibrary.trim(), sort, order })
  }
  async function loadLibrary() {
    libraryRequest?.abort()
    pageRequest?.abort()
    const controller = new AbortController()
    libraryRequest = controller
    loadingLibrary = true
    libraryError = ''
    try {
      const data = await request(`${path.startsWith('/contents/') ? path : '/'}?${libraryParams()}`, { signal: controller.signal })
      if (controller.signal.aborted) return
      library = data
      identity(data)
    } catch (error) { if (!controller.signal.aborted) libraryError = error.message }
    finally { if (!controller.signal.aborted) loadingLibrary = false }
  }
  function filterLibrary(event) {
    event?.preventDefault()
    const query = libraryParams()
    history.replaceState({}, '', `${folderPath}?${query}`)
    originQuery = `?${query}`
    loadLibrary()
  }
  async function loadPage() {
    pageRequest?.abort()
    libraryRequest?.abort()
    const controller = new AbortController()
    pageRequest = controller
    pageData = null
    pageError = ''
    pageLoading = true
    try {
      const data = await request(path + originQuery, { signal: controller.signal })
      if (controller.signal.aborted) return
      if ('authenticated' in data) identity(data)
      else if (path === '/settings' || path === '/settings/verify' || path === '/admin') {
        authenticated = true
        if (path === '/admin') isAdmin = true
      }
      pageData = data
    } catch (error) { if (!controller.signal.aborted) pageError = error.message }
    finally { if (!controller.signal.aborted) pageLoading = false }
  }
  async function authSubmit(event) {
    event.preventDefault()
    const body = new URLSearchParams(new FormData(event.currentTarget))
    pageBusy = true; pageError = ''
    try { identity(await request(path, { method: 'POST', body })); navigate('/') }
    catch (error) { pageError = error.message }
    finally { pageBusy = false }
  }
  async function logout() {
    actionError = ''
    try { identity(await request('/logout', { method: 'POST' })); navigate('/') }
    catch (error) { actionError = error.message }
  }
  function connect() {
    if (disposed) return
    const current = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`)
    socket = current
    current.onopen = () => {
      if (socket !== current) return
      online = true
      jobs = Object.fromEntries(Object.entries(jobs).filter(([, job]) => terminal.includes(job.status)))
    }
    current.onmessage = event => {
      if (socket !== current) return
      try {
        const update = JSON.parse(event.data)
        if (update.type === 'torrent update' && update.id) jobs = { ...jobs, [update.id]: update }
        if (update.type === 'upload refresh' && (path === '/' || path.startsWith('/contents/'))) loadLibrary()
      } catch { /* Ignore unknown messages. */ }
    }
    current.onclose = () => {
      if (socket !== current) return
      online = false
      if (!disposed) retryTimer = setTimeout(connect, 3000)
    }
  }
  function reconnect() { clearTimeout(retryTimer); socket?.close(); connect() }
  onMount(() => {
    syncLocation()
    connect()
    const pop = () => syncLocation()
    addEventListener('popstate', pop)
    return () => { disposed = true; stopSearch(); clearTimeout(retryTimer); socket?.close(); libraryRequest?.abort(); pageRequest?.abort(); removeEventListener('popstate', pop) }
  })

  async function focusIntake() {
    if (view !== 'library' || transfersOnly) navigate('/')
    await tick(); addField?.focus()
  }
  function changeMode(fileMode) {
    stopSearch(); uploadMode = fileMode; searchResults = null; selection = null; sourceError = ''; feedback = ''
  }
  let dragging = $state(false)
  function chooseTorrent(files) {
    dragging = false
    if (sourceBusy) return
    selection = null; feedback = ''; sourceError = ''
    torrentFile = null
    if (files.length !== 1 || !/\.torrent$/i.test(files[0].name) || files[0].size > 4 * 1024 * 1024) {
      sourceError = 'Choose one .torrent file up to 4 MB.'
      return
    }
    torrentFile = files[0]
  }
  function sourceForm(source, preview, indices) {
    const body = source.file ? new FormData() : new URLSearchParams()
    if (source.file) body.set('torrent-file', source.file)
    else body.set('magnet-link', source.magnet)
    if (zipped) body.set('is-zipped', 'on')
    if (preview && source.file) body.set('action', 'preview')
    if (indices) { body.set('selection', 'explicit'); for (const index of indices) body.append('files', String(index)) }
    return body
  }
  async function useSource(source, preview = false, indices) {
    if (!source.file && !magnet(source.magnet || '')) { sourceError = 'Enter a magnet link or choose a torrent file.'; return }
    if (source.file && (!/\.torrent$/i.test(source.file.name) || source.file.size > 4 * 1024 * 1024)) { sourceError = 'Choose a .torrent file up to 4 MB.'; return }
    sourceError = ''; feedback = ''; sourceBusy = true
    try {
      const endpoint = source.file ? '/downloads/torrent' : preview ? '/downloads/preview' : '/downloads'
      const data = await request(endpoint, { method: 'POST', body: sourceForm(source, preview, indices) })
      if (preview) { selection = { ...data, source }; picks = data.files.map(file => file.index) }
      else { feedback = data.message || 'Added to queue.'; selection = null; if (!searchResults) input = ''; torrentFile = null }
    } catch (error) { sourceError = error.message }
    finally { sourceBusy = false }
  }
  function currentSource() { return uploadMode ? { file: torrentFile } : { magnet: input.trim() } }
  async function intake(event) {
    event.preventDefault()
    if (uploadMode || magnet(input)) return useSource(currentSource())
    if (input.trim().length < 3) { sourceError = 'Enter at least three characters to search.'; return }
    await searchTorrents(input.trim())
  }
  function togglePick(index) { picks = picks.includes(index) ? picks.filter(value => value !== index) : [...picks, index] }
  async function cancelDownload(job) {
    actionError = ''
    try { await request(`/downloads/${encodeURIComponent(job.id)}`, { method: 'DELETE' }) }
    catch (error) { actionError = error.message }
  }
  async function openMedia(item) {
    actionError = ''
    try { player = await request(item.mediaUrl || `/media/${encodeURIComponent(item.id)}`); await tick(); dialog?.showModal() }
    catch (error) { actionError = error.message }
  }
  function askDelete(item) { confirmAction = { item }; actionError = '' }
  async function deleteItems() {
    if (!confirmAction) return
    if (confirmAction.bulk) {
      actionBusy = true; actionError = ''; confirmAction = null
      libraryRequest?.abort()
      const failed = []
      try {
        for (const item of selectedItems) {
          const params = libraryParams()
          params.set('folder', library.folderId); params.set('type', item.type)
          try { library = await request(`/contents/${encodeURIComponent(item.id)}?${params}`, {method:'DELETE'}) }
          catch (error) { if (error.status !== 404) failed.push(item) }
        }
        selectedItems = failed
        if (failed.length) actionError = `Could not delete ${failed.length} item(s). They remain selected for retry.`
        else exitSelection()
        await loadLibrary()
      } finally { actionBusy = false }
      return
    }
    const item = confirmAction.item
    const params = libraryParams()
    params.set('folder', library?.folderId || '')
    if (item) params.set('type', item.type)
    actionBusy = true; actionError = ''
    try {
      const next = await request(`/contents${item ? `/${encodeURIComponent(item.id)}` : ''}?${params}`, { method: 'DELETE' })
      if (library?.folderId !== next.folderId) navigate('/')
      library = next
      confirmAction = null
    } catch (error) { actionError = error.message; confirmAction = null }
    finally { actionBusy = false }
  }
  async function settingsSubmit(event) {
    event.preventDefault()
    const submitter = event.submitter?.value || 'save'
    const body = new URLSearchParams(new FormData(event.currentTarget))
    const endpoint = view === 'verify' ? '/settings/verify' : submitter === 'test' ? '/settings/test' : '/settings'
    if (endpoint === '/settings') body.set('action', submitter)
    pageBusy = true; pageError = ''
    try {
      const data = await request(endpoint, { method: 'POST', body })
      if (view === 'verify') { history.replaceState({}, '', '/settings'); path = '/settings'; originQuery = '' }
      pageData = data
    } catch (error) { pageError = error.message }
    finally { pageBusy = false }
  }
</script>

{#snippet transferTrack(job)}
  {#if !job || stageIndex[job.status] !== undefined}
    <ol class="track" aria-label={job ? `Stage: ${statusLabels[job.status]}` : 'Transfer stages'}>
      {#each stages as stage, i}
        <li class:passed={job && i < stageIndex[job.status]} class:doing={job && i === stageIndex[job.status]} aria-current={job && i === stageIndex[job.status] ? 'step' : undefined}><span></span>{stage}</li>
      {/each}
    </ol>
  {/if}
{/snippet}

<a class="skip" href="#content">Skip to content</a>
<div class="shell">
  <aside class="rail" aria-label="Workspace navigation">
    <a class="brand" href="/" onclick={event => follow(event, '/')}><svg width="36" height="34" viewBox="0 0 36 34" fill="none" aria-hidden="true"><path d="m2 10 16-8 16 8-16 8z" fill="#8fbcbb"/><path d="m2 16 16 8 16-8M2 23l16 8 16-8" stroke="#88c0d0" stroke-width="3.5" stroke-linejoin="round"/></svg><span>Seedrlike</span></a>
    <button type="button" class="rail-add" onclick={focusIntake}><Plus size={19}/> Add download</button>
    <nav aria-label="Main">
      <a href="/" class:current={view === 'library' && !transfersOnly} aria-current={view === 'library' && !transfersOnly ? 'page' : undefined} onclick={event => follow(event, '/')}><Folder size={18}/> <span>Library</span></a>
      <a href="/#transfers" class:current={view === 'library' && transfersOnly} aria-current={transfersOnly ? 'page' : undefined} onclick={event => follow(event, '/#transfers', true)}><Activity size={18}/> <span>Transfers</span>{#if activeCount}<small>{activeCount}</small>{/if}</a>
      {#if authenticated || view === 'settings' || view === 'verify'}<a href="/settings" class:current={view === 'settings' || view === 'verify'} onclick={event => follow(event, '/settings')}><Settings size={18}/> <span>Settings</span></a>{/if}
      {#if isAdmin || view === 'admin'}<a href="/admin" class:current={view === 'admin'} onclick={event => follow(event, '/admin')}><HardDrive size={18}/> <span>Capacity</span></a>{/if}
    </nav>
    <div class="rail-bottom">
      <p class="connection"><span class:online></span>{online ? 'Live updates on' : 'Connecting to updates'}</p>
      {#if authenticated}<button class="rail-account" onclick={logout}><LogOut size={17}/><span>{username ? `Sign out · ${username}` : 'Sign out'}</span></button>
      {:else}<a class="rail-account" href="/login" onclick={event => follow(event, '/login')}><LogIn size={17}/> Sign in</a>{/if}
    </div>
  </aside>

  <main id="content" tabindex="-1">
    <div class="content">
      {#if actionError}<p class="error" role="alert"><CircleAlert size={17}/>{actionError}</p>{/if}
      {#if view === 'library'}
        {#if transfersOnly}
          <div class="heading section-head" data-enter><div><h1>Transfers</h1><p>Follow downloads from the queue to your library.</p></div><button class="primary" onclick={focusIntake}><Plus size={18}/> Add download</button></div>
        {:else}
          <h1 class="sr-only">Download workspace</h1>
        {/if}
        {#if !transfersOnly}
          <div class="workbench">
          <section class="intake" aria-labelledby="intake-title">
            <div class="intake-head"><h2 id="intake-title">New download</h2></div>
            <div class="source-switch" aria-label="Download source"><button type="button" aria-pressed={!uploadMode} disabled={sourceBusy} onclick={() => changeMode(false)}><Link2 size={16}/> Magnet or search</button><button type="button" aria-pressed={uploadMode} disabled={sourceBusy} onclick={() => changeMode(true)}><Upload size={16}/> Upload .torrent</button></div>
            <form onsubmit={intake}>
              <label class="sr-only" for="download-source">{uploadMode ? 'Torrent file' : 'Magnet link or search term'}</label>
              <div class="input-row">
                {#if uploadMode}
                  <label class="drop-target" class:dragging ondragover={e => { e.preventDefault(); dragging = true }} ondragleave={() => dragging = false} ondrop={e => { e.preventDefault(); chooseTorrent(e.dataTransfer.files) }}>
                    <input bind:this={addField} id="download-source" type="file" accept=".torrent" disabled={sourceBusy} onchange={e => { chooseTorrent(e.currentTarget.files); e.currentTarget.value = '' }}/>
                    <Upload size={19}/><span>{torrentFile ? torrentFile.name : 'Drop a .torrent file or browse'}<small>{torrentFile ? `${bytes(torrentFile.size)} · Choose another file` : 'One file, up to 4 MB'}</small></span>
                  </label>
                {:else}<input bind:this={addField} id="download-source" bind:value={input} autocomplete="off" placeholder="Search torrents or paste a magnet link" disabled={sourceBusy} oninput={typeSource}/>{/if}
                <button class="primary" disabled={sourceBusy || (uploadMode && !torrentFile)} type="submit">{#if uploadMode || magnet(input)}<ArrowDownToLine size={17}/> {uploadMode ? 'Add to queue' : 'Download all'}{:else}<Search size={17}/> Search torrents{/if}</button>
              </div>
              <div class="intake-options"><label class="check"><input type="checkbox" bind:checked={zipped}/> Bundle as ZIP</label>{#if (uploadMode && torrentFile) || (!uploadMode && magnet(input))}<button type="button" class="subtle" disabled={sourceBusy} onclick={() => useSource(currentSource(), true)}>Choose files <ChevronRight size={15}/></button>{/if}</div>
            </form>
            {#if searching || sourceBusy}<p class="note" role="status">{searching ? 'Searching torrents…' : 'Processing download…'}</p>{/if}
            {#if sourceError}<p class="error" role="alert"><CircleAlert size={17}/>{sourceError}</p>{/if}
            {#if feedback}<p class="success" role="status"><Check size={17}/>{feedback}</p>{/if}
            {#if searchResults}
              <div class="inset"><div class="section-head"><h3>Torrent results</h3><button class="icon" aria-label="Close search results" onclick={() => { stopSearch(); searchResults = null }}><X size={18}/></button></div>
                <div class="result-filters">
                  {#each [...new Set(searchResults.results.map(r => r.source).filter(Boolean))] as source}
                    <label class="check"><input type="checkbox" checked={!hiddenSources.includes(source)} onchange={() => hiddenSources = hiddenSources.includes(source) ? hiddenSources.filter(s => s !== source) : [...hiddenSources,source]}/>{source}</label>
                  {/each}
                  <label>Min seeders <input type="number" min="0" bind:value={minSeeders}/></label>
                  <label>Sort <select bind:value={resultSort}><option value="seeders">Seeders</option><option value="size">Size</option><option value="name">Name</option></select></label>
                </div>
                {#each results as result}
                  <div class="result"><div><strong>{result.name}</strong><small>{result.size || bytes(result.size_bytes)} · {result.seeders ?? 0} seeders{result.source ? ` · ${result.source}` : ''}</small></div><div class="buttons"><button class="secondary" disabled={sourceBusy} onclick={() => useSource({magnet: result.magnet}, true)}>Choose files</button><button class="primary" disabled={sourceBusy} onclick={() => useSource({magnet: result.magnet})}>Download all</button></div></div>
                {:else}<p class="note">No torrents match that search.</p>{/each}
              </div>
            {/if}
            {#if selection}
              <div class="inset"><div class="section-head"><div><h3>Choose files</h3><p>{selection.name}</p></div><button class="icon" aria-label="Close file selection" onclick={() => selection = null}><X size={18}/></button></div>
                <div class="buttons"><button class="subtle" onclick={() => picks = selection.files.map(file => file.index)}>Select all</button><button class="subtle" onclick={() => picks = []}>Clear selection</button></div>
                <div class="pick-list">{#each selection.files as file (file.index)}<label class="check"><input type="checkbox" checked={picks.includes(file.index)} onchange={() => togglePick(file.index)}/><span>{file.name}</span><small>{bytes(file.size)}</small></label>{/each}</div>
                <div class="section-head"><span>{picks.length} selected · {bytes(selectedBytes)}</span><button class="primary" disabled={!picks.length || sourceBusy} onclick={() => useSource(selection.source, false, picks)}>Download selected</button></div>
              </div>
            {/if}
          </section>
          {#if active || !online}
          <section class="relay" aria-labelledby="relay-title">
            <Fjord/>
            <div class="relay-heading"><Activity size={19}/><h2 id="relay-title">Transfer preview</h2><span class="relay-state" class:online>{online ? 'Live' : 'Reconnecting'}</span></div>
            {#if active}
              <div class="relay-detail"><strong>{active.name || 'Torrent download'}</strong><p>{statusLabels[active.status] || active.status}{active.total_size ? ` · ${bytes(active.bytes_completed)} / ${bytes(active.total_size)}` : ''}</p></div>
              {@render transferTrack(active)}
              <div class="relay-stats"><b>{Math.round(active.progress || 0)}%</b>{active.speed && active.speed !== '-' ? ` · ${active.speed}` : ''}{active.eta ? ` · ETA ${active.eta}` : ''}</div>
            {:else}
              <div class="relay-detail"><strong>No active transfers</strong><p>Start a download to follow it here.</p></div>
              {@render transferTrack(null)}
            {/if}
            <a class="relay-link" href="/#transfers" onclick={event => follow(event, '/#transfers', true)}>View all transfers {#if activeCount}<span class="count">{activeCount}</span>{/if}<ArrowRight size={17}/></a>
          </section>
          {:else}<a class="idle" href="/#transfers" onclick={event => follow(event, '/#transfers', true)}><Activity size={18}/> No active downloads <ChevronRight size={16}/></a>{/if}
          </div>
        {/if}
        {#if transfersOnly}
          <section class="transfer" id="transfers" aria-labelledby="transfer-heading"><div class="section-head"><h2 id="transfer-heading">Transfer activity</h2><span class="quiet">{activeCount} active</span></div>
          {#each visibleJobs as job (job.id)}
            <article class="job"><div class="section-head"><div><h3>{job.name || 'Torrent download'}</h3><p>{statusLabels[job.status] || job.status}{job.total_size ? ` · ${bytes(job.bytes_completed)} / ${bytes(job.total_size)}` : ''}{job.speed && !terminal.includes(job.status) ? ` · ${job.speed}` : ''}{job.eta && job.eta !== '-' && !terminal.includes(job.status) ? ` · ${job.eta}` : ''}</p></div>{#if authenticated && job.can_cancel}<button class="secondary" onclick={() => cancelDownload(job)}>Cancel</button>{/if}</div>
              {@render transferTrack(job)}
              {#if ['downloading','zipping','uploading'].includes(job.status)}<progress max="100" value={Number(job.progress) || 0} aria-label={`${statusLabels[job.status]} progress`}></progress>{/if}
            </article>
          {:else}<div class="empty"><Activity size={28}/><h3>No transfers to show</h3><p>{online ? 'New downloads appear here as soon as they enter the queue.' : 'Waiting for a live connection.'}</p></div>{/each}</section>
        {/if}
        {#if !transfersOnly}
          <section class="library" aria-labelledby="library-heading">
            <div class="section-head library-head"><div><h2 id="library-heading">Library {#if library && !loadingLibrary}<span class="count">{library.items.length}</span>{/if}</h2>{#if folderPath !== '/'}<div class="crumb"><a href="/" onclick={event => follow(event, '/')}>Library</a><ChevronRight size={14}/><span>{library?.folderName || 'Folder'}</span></div>{/if}</div>{#if authenticated}<div class="buttons">{#if selecting}
              <span aria-live="polite">{selectedItems.length} selected</span>
              <button class="danger" disabled={actionBusy || !selectedItems.length} onclick={() => confirmAction = {bulk:true}}>Delete selected</button>
              <button class="secondary" disabled={actionBusy} onclick={exitSelection}>Done</button>
            {:else}<button class="secondary" onclick={() => selecting = true}><Check size={16}/> Select</button><button class="secondary" onclick={() => askDelete(null)}><Trash2 size={15}/> Clean up stale files</button>{/if}</div>{/if}</div>
            <div class="tools">
              <div class="categories" aria-label="Filter by file type">
                {#each ['All','Folders','Media','Archives','Other'] as kind}
                  <button aria-pressed={category === kind} onclick={() => category = kind}>{kind}</button>
                {/each}
              </div>
              <form class="filters" onsubmit={filterLibrary}>
                <label class="search-field"><span class="sr-only">Search library</span><input type="search" bind:value={searchLibrary} placeholder="Search library"/></label>
                <button class="icon" type="submit" aria-label="Search library"><Search size={17}/></button>
                <label><span class="sr-only">Sort files</span><select value={sort} onchange={e => { sort = e.currentTarget.value; filterLibrary() }}><option value="date">Date added</option><option value="name">Name</option><option value="size">Size</option></select></label>
                <button type="button" class="icon" aria-label={order === 'desc' ? 'Sort ascending' : 'Sort descending'} onclick={() => { order = order === 'desc' ? 'asc' : 'desc'; filterLibrary() }}>{#if order === 'desc'}<ArrowDown size={17}/>{:else}<ArrowUp size={17}/>{/if}</button>
              </form>
            </div>
            {#if libraryError}<div class="empty"><CircleAlert size={25}/><h3>Could not load files</h3><p>{libraryError}</p><button class="secondary" onclick={loadLibrary}>Try again</button></div>
            {:else if loadingLibrary && !library}<p class="table-note" role="status">Loading your library…</p>
            {:else if !files.length}<div class="empty"><Folder size={30}/><h3>{category !== 'All' || searchLibrary ? 'No matching files' : 'No files here yet'}</h3><p>{category !== 'All' || searchLibrary ? 'Try another name or file type.' : 'Completed downloads will appear here.'}</p>{#if category !== 'All' || searchLibrary}<button class="secondary" onclick={() => { category = 'All'; searchLibrary = ''; filterLibrary() }}>Clear filters</button>{/if}</div>
            {:else}<div class="table-wrap" aria-busy={loadingLibrary}><table><thead><tr><th scope="col">Name</th><th scope="col">Size</th><th scope="col">Date added</th><th scope="col"><span class="sr-only">Actions</span></th></tr></thead><tbody>
              {#each files as item (`${item.type}:${item.id}`)}<tr><td><div class="file">{#if authenticated && selecting}<input type="checkbox" aria-label={'Select ' + item.name} disabled={actionBusy} checked={selectedItems.some(s => itemKey(s) === itemKey(item))} onchange={e => selectedItems = e.currentTarget.checked ? [...selectedItems,item] : selectedItems.filter(s => itemKey(s) !== itemKey(item))}/>{/if}<span class="file-icon" data-kind={fileKind(item)}>{#if item.type === 'folder'}<Folder size={19}/>{:else if /\.(mp3|aac|m4a|ogg|flac|wav|opus)$/i.test(item.name)}<Music size={19}/>{:else if item.mediaUrl}<Film size={19}/>{:else if fileKind(item) === 'Archives'}<FileArchive size={19}/>{:else}<File size={19}/>{/if}</span>{#if item.type === 'folder'}<a href={'/contents/' + encodeURIComponent(item.id)} onclick={event => follow(event, '/contents/' + encodeURIComponent(item.id))}>{item.name}</a>{:else}<span>{item.name}</span>{/if}</div></td><td>{bytes(item.size)}</td><td>{formatDate(item.dateAdded)}</td><td><div class="row-actions">{#if item.mediaUrl}<button class="icon" title="Play" aria-label={'Play ' + item.name} onclick={() => openMedia(item)}><Play size={17}/></button>{/if}{#if item.downloadUrl}<a class="icon" title="Download" aria-label={'Download ' + item.name} href={item.downloadUrl} target="_blank" rel="noreferrer"><ArrowDownToLine size={17}/></a>{/if}{#if !selecting && (item.canDelete ?? authenticated)}<button class="icon" title="Delete" aria-label={'Delete ' + item.name} onclick={() => askDelete(item)}><Trash2 size={17}/></button>{/if}</div></td></tr>{/each}
            </tbody></table></div>{/if}
          </section>
        {/if}
      {:else if view === 'auth'}
        <div class="heading" data-enter><h1>{path === '/login' ? 'Sign in' : 'Create an account'}</h1><p>Manage your downloads and email preferences.</p></div>
        <form class="form-panel" onsubmit={authSubmit}><label>Username<input name="username" required autocomplete="username"/></label><label>Password<input name="password" type="password" required autocomplete={path === '/login' ? 'current-password' : 'new-password'}/></label>{#if path === '/login'}<label class="check"><input type="checkbox" name="remember_me"/> Keep me signed in for 30 days</label>{/if}{#if pageError}<p class="error" role="alert">{pageError}</p>{/if}<button class="primary" disabled={pageBusy}>{path === '/login' ? 'Sign in' : 'Create account'} <ArrowRight size={17}/></button><p>{#if path === '/login'}New to Seedrlike? <a href="/register" onclick={event => follow(event, '/register')}>Create an account</a>{:else}Already registered? <a href="/login" onclick={event => follow(event, '/login')}>Sign in</a>{/if}</p></form>
      {:else}
        <div class="heading" data-enter><h1>{view === 'admin' ? 'Capacity' : view === 'verify' ? 'Verify email' : 'Email notifications'}</h1><p>{view === 'admin' ? 'Review disk space, active jobs, and recent outcomes.' : view === 'verify' ? 'Confirm that Seedrlike can send notifications to this address.' : 'Choose when Seedrlike sends you a download update.'}</p></div>
        {#if pageLoading}<p class="table-note" role="status">Loading…</p>{/if}
        {#if pageError}<p class="error" role="alert"><CircleAlert size={17}/>{pageError}</p>{/if}
        {#if !pageLoading && !pageData && !authenticated}<a class="primary" href="/login" onclick={event => follow(event, '/login')}>Sign in <ArrowRight size={17}/></a>{/if}
        {#if pageData && view === 'admin'}
          <section class="admin" aria-label="Capacity details"><div class="facts"><div><span>Disk available</span><strong>{pageData.diskAvailable ? bytes(pageData.diskFree) : 'Unavailable'}</strong><small>{pageData.diskAvailable ? `of ${bytes(pageData.diskTotal)}` : 'No disk reading'}</small></div><div><span>Reserved for transfers</span><strong>{pageData.queueAvailable ? bytes(pageData.reservedBytes) : 'Unavailable'}</strong><small>{pageData.queueAvailable ? `of ${bytes(pageData.budgetBytes)} budgeted` : 'No queue reading'}</small></div><div><span>Transfer speed</span><strong>{pageData.queueAvailable ? `${bytes(pageData.throughput)}/s` : 'Unavailable'}</strong><small>Across active transfers</small></div></div>
          <div class="section-head"><h2>Active jobs</h2><button class="secondary" onclick={loadPage}>Refresh</button></div>
          <div class="table-wrap"><table><thead><tr><th>Download</th><th>Stage</th><th>Size</th><th>Reserved</th></tr></thead><tbody>{#each pageData.tasks || [] as task (task.id)}<tr><td>{task.name || task.id}</td><td>{statusLabels[task.status] || task.status}</td><td>{bytes(task.size)}</td><td>{bytes(task.reserved)}</td></tr>{:else}<tr><td colspan="4">No active jobs.</td></tr>{/each}</tbody></table></div>
          <h2>Outcomes · last 30 days</h2><div class="table-wrap"><table><thead><tr><th>Status</th><th>Jobs</th><th>Bytes</th></tr></thead><tbody>{#each pageData.outcomes || [] as outcome}<tr><td>{statusLabels[outcome.status] || outcome.status}</td><td>{outcome.jobs}</td><td>{bytes(outcome.bytes)}</td></tr>{:else}<tr><td colspan="3">No outcome data available.</td></tr>{/each}</tbody></table></div><p class="note">Updated {pageData.updatedAt}</p></section>
        {:else if pageData}
          <form class="form-panel" onsubmit={settingsSubmit}><input type="hidden" name="csrf" value={pageData.csrf}/>{#if view === 'verify'}<input type="hidden" name="token" value={new URLSearchParams(originQuery).get('token') || ''}/><button class="primary" disabled={pageBusy}><Check size={17}/> Verify email</button>{:else}<label>Email address<input type="email" name="email" value={pageData.email} autocomplete="email"/></label><span class="quiet">{pageData.verified ? 'Email verified' : 'Not verified'}</span><label class="check"><input type="checkbox" name="completed" checked={pageData.completed}/> Notify me when a download is ready</label><label class="check"><input type="checkbox" name="failed" checked={pageData.failed}/> Notify me when a download fails</label><div class="buttons"><button class="primary" value="save" disabled={pageBusy}><Check size={16}/> Save settings</button><button class="secondary" value="verify" disabled={pageBusy}>Send verification email</button><button class="secondary" value="test" disabled={pageBusy || !pageData.verified}><Bell size={16}/> Send test email</button>{#if pageData.email}<button class="subtle" value="unset" disabled={pageBusy}>Remove email address</button>{/if}</div>{/if}{#if pageData.message}<p class="success" role="status">{pageData.message}</p>{/if}</form>
        {/if}
      {/if}

    </div>
  </main>
</div>

<dialog bind:this={dialog} onclose={() => player = null} aria-label="Media player">{#if player}<div class="section-head"><h2>{player.name}</h2><button class="icon" aria-label="Close player" onclick={() => dialog.close()}><X size={20}/></button></div>{#if player.kind === 'video'}<!-- svelte-ignore a11y_media_has_caption --><video controls src={player.streamURL}></video>{:else}<audio controls src={player.streamURL}></audio>{/if}<a href={player.downloadURL} class="secondary" target="_blank" rel="noreferrer"><ArrowDownToLine size={17}/> Download original</a>{/if}</dialog>
{#if confirmAction}<div class="confirm" role="alert"><div><strong>{confirmAction.bulk ? `Delete ${selectedItems.length} selected item(s)?` : confirmAction.item ? 'Delete this item?' : 'Clean up stale content?'}</strong><p>{confirmAction.bulk ? 'Selected folders and their contents will be removed.' : confirmAction.item ? confirmAction.item.name : 'This removes accessible items older than seven days.'}</p></div><div class="buttons"><button class="secondary" onclick={() => confirmAction = null} disabled={actionBusy}>Keep files</button><button class="danger" onclick={deleteItems} disabled={actionBusy}>Delete {confirmAction.bulk ? 'items' : confirmAction.item ? 'item' : 'stale files'}</button></div></div>{/if}
