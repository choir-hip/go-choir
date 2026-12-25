<script>
  import { sessionExpired as shellSessionExpired, setAppContext as shellSetAppContext } from '../../lib/app-sdk';
  import { onDestroy, onMount, tick } from 'svelte';
  import {
    appTitle,
    clampNumber,
    formatTime,
    loadRecentMedia,
    loadMediaPosition,
    loadContextContentItem,
    mediaSourceIdentity,
    recentMediaAppContext,
    rememberRecentMedia,
    resolveMediaSource,
    saveMediaPosition,
    youtubeEmbedURL,
  } from '../../lib/app-sdk';
  import { addLiveEventListener, liveEventKind, liveEventPayload } from '../../lib/app-sdk';

  export let appContext = {};
  export let windowId = '';

  const kind = 'video';

  let item = appContext?.contentItem || null;
  let loading = false;
  let error = '';
  let playbackSpeed = 1;
  let mediaEl = null;
  let mediaCurrentTime = 0;
  let mediaDuration = 0;
  let mediaPlaying = false;
  let restoredPosition = false;
  let selectedContext = null;
  let recentFiles = [];
  let rememberedIdentity = '';
  let removeLiveListener = () => {};

  $: effectiveContext = selectedContext || appContext || {};
  $: source = resolveMediaSource(effectiveContext, item, kind);
  $: embedUrl = source.mediaType === 'video/youtube' || /youtube\.com|youtu\.be/.test(source.sourceUrl)
    ? youtubeEmbedURL(source.sourceUrl)
    : '';
  $: mediaSeekPercent = mediaDuration > 0 ? Math.min(100, Math.max(0, (mediaCurrentTime / mediaDuration) * 100)) : 0;
  $: sourceIdentity = mediaSourceIdentity(source);
  $: if ((source.displayUrl || embedUrl) && sourceIdentity && sourceIdentity !== rememberedIdentity) {
    void rememberCurrentSource();
  }

  async function refreshRecentFiles() {
    recentFiles = await loadRecentMedia(kind);
  }

  async function rememberCurrentSource() {
    rememberedIdentity = sourceIdentity;
    if (await rememberRecentMedia(kind, source)) {
      await refreshRecentFiles();
    }
  }

  function setPlaybackSpeed() {
    if (mediaEl) mediaEl.playbackRate = Number(playbackSpeed) || 1;
  }

  // flush: a pause or the end sends the position now, not on the throttle.
  function updateMediaState(flush = false) {
    if (!mediaEl) return;
    mediaCurrentTime = Number.isFinite(mediaEl.currentTime) ? mediaEl.currentTime : 0;
    mediaDuration = Number.isFinite(mediaEl.duration) ? mediaEl.duration : 0;
    mediaPlaying = !mediaEl.paused;
    saveMediaPosition(kind, { ...source, playbackRate: playbackSpeed }, mediaCurrentTime, mediaDuration, { immediate: flush === true });
  }

  async function restoreMediaPosition() {
    if (!mediaEl || restoredPosition) return;
    const stored = await loadMediaPosition(kind, source);
    const duration = Number.isFinite(mediaEl.duration) ? mediaEl.duration : 0;
    if (stored > 0 && (!duration || stored < duration - 2)) {
      mediaEl.currentTime = stored;
    }
    restoredPosition = true;
    setPlaybackSpeed();
    updateMediaState();
  }

  async function togglePlayback() {
    if (!mediaEl) return;
    try {
      if (mediaEl.paused) {
        await mediaEl.play();
      } else {
        mediaEl.pause();
      }
      updateMediaState();
    } catch (err) {
      error = 'Playback needs a user gesture or a browser-supported source.';
    }
  }

  function seekBy(seconds) {
    if (!mediaEl) return;
    const duration = Number.isFinite(mediaEl.duration) ? mediaEl.duration : 0;
    mediaEl.currentTime = clampNumber((mediaEl.currentTime || 0) + seconds, 0, duration || Number.MAX_SAFE_INTEGER);
    updateMediaState();
  }

  function seekMedia(event) {
    if (!mediaEl || !mediaDuration) return;
    const percent = clampNumber(Number(event.currentTarget.value) || 0, 0, 100);
    mediaEl.currentTime = (mediaDuration * percent) / 100;
    updateMediaState();
  }

  async function loadContentItem() {
    loading = true;
    error = '';
    const result = await loadContextContentItem(effectiveContext, item, appTitle(kind));
    loading = false;
    if (result.authRequired) {
      shellSessionExpired();
      return;
    }
    if (result.error) {
      error = result.error;
      return;
    }
    if (result.item) item = result.item;
  }

  async function openRecentFile(entry) {
    selectedContext = recentMediaAppContext(entry);
    item = null;
    error = '';
    mediaCurrentTime = 0;
    mediaDuration = 0;
    mediaPlaying = false;
    restoredPosition = false;
    shellSetAppContext({ windowId, appContext: selectedContext, title: selectedContext.windowTitle });
    await tick();
    await loadContentItem();
  }

  onMount(() => {
    void refreshRecentFiles();
    void loadContentItem();
    removeLiveListener = addLiveEventListener((message) => {
      if (liveEventKind(message) === 'media.recent.updated') {
        if (liveEventPayload(message).kind === kind) void refreshRecentFiles();
        return;
      }
      if (liveEventKind(message) !== 'media.progress.updated') return;
      const payload = liveEventPayload(message);
      if (payload.kind !== kind || payload.identity !== sourceIdentity || mediaPlaying) return;
      mediaCurrentTime = Number(payload.current_time) || mediaCurrentTime;
      mediaDuration = Number(payload.duration) || mediaDuration;
      if (mediaEl && Math.abs((mediaEl.currentTime || 0) - mediaCurrentTime) > 3) {
        mediaEl.currentTime = mediaCurrentTime;
      }
    });
  });

  onDestroy(() => {
    removeLiveListener();
  });
</script>

<section class="video-app" data-media-app data-media-kind="video" data-video-app>
  {#if loading}
    <p class="video-status">Loading video...</p>
  {:else if error}
    <p class="video-error" role="alert">{error}</p>
  {:else if !source.displayUrl && !embedUrl}
    <div class="video-empty" data-media-empty data-media-recent-empty>
      <p class="video-status">No playable video source is attached to this window.</p>
      {#if recentFiles.length}
        <div class="video-recent" data-media-recent-list>
          <span>Recently opened</span>
          {#each recentFiles as recent}
            <button type="button" data-media-recent-item on:click={() => openRecentFile(recent)}>
              <strong>{recent.title}</strong>
              <small>{recent.filePath || recent.sourceUrl}</small>
            </button>
          {/each}
        </div>
      {/if}
    </div>
  {:else if embedUrl}
    <div class="video-theater video-embed-stage" data-media-stage data-video-embed-stage>
      <details class="video-embed-controls" data-media-toolbar data-video-toolbar data-media-controls>
        <summary aria-label="Video controls" title="Video controls"><span aria-hidden="true">...</span></summary>
        <span data-video-embedded-controls>Embedded player controls active</span>
      </details>
      <iframe
        title={source.title}
        src={embedUrl}
        allow="accelerometer; autoplay; clipboard-write; encrypted-media; gyroscope; picture-in-picture"
        allowfullscreen
        data-video-frame
      />
    </div>
  {:else}
    <div class="video-theater video-stage" data-media-stage data-video-stage>
      <video
        src={source.displayUrl}
        playsinline
        bind:this={mediaEl}
        on:loadedmetadata={restoreMediaPosition}
        on:timeupdate={() => updateMediaState()}
        on:play={() => updateMediaState()}
        on:pause={() => updateMediaState(true)}
        on:ended={() => updateMediaState(true)}
        data-video-player
      >
        <track kind="captions" />
      </video>
      <details class="video-controls" data-media-player data-video-controls data-media-controls>
        <summary aria-label="Video controls" title="Video controls"><span aria-hidden="true">...</span></summary>
        <div class="video-control-panel">
          <div class="video-transport" data-media-transport>
            <button type="button" on:click={() => seekBy(-15)} data-media-skip-back data-video-skip-back>15s back</button>
            <button type="button" class="video-play" on:click={togglePlayback} data-media-play data-video-play>
              {mediaPlaying ? 'Pause' : 'Play'}
            </button>
            <button type="button" on:click={() => seekBy(30)} data-media-skip-forward data-video-skip-forward>30s forward</button>
            <label>
              Speed
              <select bind:value={playbackSpeed} on:change={setPlaybackSpeed} data-media-speed data-video-speed>
                <option value={0.75}>0.75x</option>
                <option value={1}>1x</option>
                <option value={1.25}>1.25x</option>
                <option value={1.5}>1.5x</option>
                <option value={2}>2x</option>
              </select>
            </label>
          </div>
          <div class="video-seek-row">
            <span data-media-current-time>{formatTime(mediaCurrentTime)}</span>
            <input type="range" min="0" max="100" step="0.1" value={mediaSeekPercent} on:input={seekMedia} data-media-seek data-video-seek />
            <span data-media-duration>{formatTime(mediaDuration)}</span>
          </div>
          <p class="video-position-note" data-media-position-status>Playback position syncs across your devices.</p>
        </div>
      </details>
    </div>
  {/if}

  {#if !loading && !error}
    <details class="video-info">
      <summary aria-label="Video info" title="Video info"><span aria-hidden="true">i</span></summary>
      <h2 data-media-title>{source.title}</h2>
      <dl>
        {#if source.sourceUrl}<dt>Source</dt><dd><a href={source.sourceUrl} target="_blank" rel="noreferrer" data-media-open-source>{source.sourceUrl}</a></dd>{/if}
        {#if source.filePath}<dt>File</dt><dd>{source.filePath}</dd>{/if}
        {#if source.mediaType}<dt>Type</dt><dd>{source.mediaType}</dd>{/if}
        {#if item?.content_hash}<dt>Hash</dt><dd>{item.content_hash}</dd>{/if}
      </dl>
    </details>
  {/if}
</section>

<style>
  .video-app {
    position: relative;
    display: block;
    height: 100%;
    min-height: 0;
    color: var(--choir-text-accent);
    background: var(--choir-state-selected);
    overflow: hidden;
  }

  .video-theater {
    position: absolute;
    inset: 0;
    display: grid;
    width: 100%;
    height: 100%;
    min-height: 0;
    place-items: center;
    background:
      radial-gradient(circle at 50% 45%, var(--choir-state-selected), transparent 42%),
      var(--choir-surface-media);
    overflow: hidden;
  }

  .video-stage video,
  .video-embed-stage iframe {
    width: 100%;
    height: 100%;
    min-height: 240px;
    border: 0;
    object-fit: contain;
    background: var(--choir-surface-media);
  }

  .video-embed-controls {
    position: absolute;
    top: 12px;
    right: 12px;
    z-index: 2;
    color: var(--choir-text-accent);
    font-size: 0.82rem;
    width: max-content;
  }

  .video-embed-controls summary,
  .video-controls summary {
    display: grid;
    width: 36px;
    height: 36px;
    place-items: center;
    border: 1px solid var(--choir-border-strong);
    border-radius: 999px;
    background: var(--choir-state-selected);
    backdrop-filter: blur(12px);
    cursor: pointer;
    font-size: 0;
    font-weight: 820;
    list-style: none;
    padding: 0;
  }

  .video-embed-controls summary::-webkit-details-marker,
  .video-controls summary::-webkit-details-marker {
    display: none;
  }

  .video-embed-controls summary span,
  .video-controls summary span {
    font-size: 1rem;
    line-height: 1;
  }

  .video-embed-controls[open] {
    border: 1px solid var(--choir-border-strong);
    border-radius: 12px;
    background: var(--choir-state-selected);
    backdrop-filter: blur(12px);
  }

  .video-controls {
    position: absolute;
    right: 12px;
    bottom: 12px;
    width: max-content;
    color: var(--choir-text-accent);
  }

  .video-controls[open] {
    left: 12px;
    width: auto;
    border: 1px solid var(--choir-border-strong);
    border-radius: 14px;
    background: var(--choir-state-selected);
    box-shadow: 0 18px 60px color-mix(in srgb, var(--choir-shadow-color) 40%, transparent);
    backdrop-filter: blur(12px);
  }

  .video-control-panel {
    display: grid;
    gap: 10px;
    padding: 0 12px 12px;
  }

  .video-embed-controls span {
    display: block;
    padding: 0 10px 8px;
  }

  .video-transport {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 8px;
  }

  .video-transport button,
  .video-transport select {
    min-height: 36px;
    border: 1px solid var(--choir-border-strong);
    border-radius: 999px;
    background: var(--choir-state-selected);
    color: var(--choir-text-accent);
    cursor: pointer;
    font: inherit;
    font-weight: 760;
    padding: 7px 12px;
  }

  .video-transport button:hover,
  .video-transport select:hover {
    background: var(--choir-state-selected);
  }

  .video-transport .video-play {
    min-width: 92px;
    background: var(--choir-state-selected);
  }

  .video-transport label {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--choir-text-accent);
    font-size: 0.84rem;
  }

  .video-seek-row {
    display: grid;
    grid-template-columns: auto minmax(100px, 1fr) auto;
    align-items: center;
    gap: 10px;
    color: var(--choir-text-accent);
    font-variant-numeric: tabular-nums;
  }

  .video-seek-row input[type='range'] {
    width: 100%;
  }

  .video-position-note {
    margin: 0;
    color: var(--choir-text-accent);
    font-size: 0.82rem;
    text-align: center;
  }

  .video-status,
  .video-error {
    place-self: center;
    margin: 0;
    border-radius: 14px;
    padding: 14px 16px;
    background: color-mix(in srgb, var(--choir-text-primary) 6%, transparent);
    color: var(--choir-text-accent);
  }

  .video-error {
    color: var(--choir-status-danger);
  }

  .video-empty {
    display: grid;
    width: min(100% - 24px, 520px);
    height: 100%;
    place-content: center;
    justify-self: center;
    gap: 12px;
  }

  .video-recent {
    display: grid;
    gap: 8px;
    border: 1px solid var(--choir-border-strong);
    border-radius: 16px;
    background: var(--choir-state-selected);
    padding: 12px;
  }

  .video-recent > span {
    color: var(--choir-text-accent);
    font-size: 0.74rem;
    font-weight: 820;
    letter-spacing: 0.08em;
    text-transform: uppercase;
  }

  .video-recent button {
    display: grid;
    gap: 2px;
    border: 1px solid var(--choir-border-strong);
    border-radius: 11px;
    background: color-mix(in srgb, var(--choir-text-primary) 6%, transparent);
    color: var(--choir-text-accent);
    cursor: pointer;
    padding: 9px 10px;
    text-align: left;
  }

  .video-recent button:hover,
  .video-recent button:focus-visible {
    border-color: var(--choir-border-strong);
    background: var(--choir-state-hover);
  }

  .video-recent strong,
  .video-recent small {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .video-recent small {
    color: var(--choir-text-accent);
    font-size: 0.74rem;
  }

  .video-info {
    position: absolute;
    top: 12px;
    left: 12px;
    z-index: 3;
    width: max-content;
    max-width: min(520px, calc(100% - 24px));
    color: var(--choir-text-accent);
  }

  .video-info summary {
    display: grid;
    width: 34px;
    height: 34px;
    place-items: center;
    border: 1px solid var(--choir-border-strong);
    border-radius: 999px;
    background: var(--choir-state-selected);
    backdrop-filter: blur(12px);
    cursor: pointer;
    color: var(--choir-text-accent);
    font-size: 0;
    font-weight: 820;
    list-style: none;
    padding: 0;
  }

  .video-info summary::-webkit-details-marker {
    display: none;
  }

  .video-info summary span {
    font-size: 0.95rem;
    line-height: 1;
  }

  .video-info[open] {
    border: 1px solid var(--choir-border-strong);
    border-radius: 12px;
    padding: 8px 10px;
    background: var(--choir-state-selected);
  }

  .video-info h2 {
    margin: 10px 0;
    color: var(--choir-text-accent);
    font-size: 1rem;
    overflow-wrap: anywhere;
  }

  .video-info dl {
    display: grid;
    grid-template-columns: auto minmax(0, 1fr);
    gap: 6px 10px;
    margin: 0 0 4px;
  }

  .video-info dt {
    color: var(--choir-text-accent);
    font-weight: 760;
  }

  .video-info dd {
    margin: 0;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .video-info a {
    color: var(--choir-text-accent);
  }

  @media (max-width: 720px) {
    .video-controls {
      right: 8px;
      bottom: 8px;
    }

    .video-controls[open] {
      left: 8px;
    }

    .video-transport {
      justify-content: stretch;
    }

    .video-transport button,
    .video-transport label {
      flex: 1 1 104px;
      justify-content: center;
    }

    .video-seek-row {
      grid-template-columns: auto minmax(80px, 1fr) auto;
    }

    .video-info,
    .video-embed-controls {
      top: 8px;
    }

    .video-info {
      left: 8px;
      max-width: calc(100% - 16px);
    }

    .video-embed-controls {
      right: 8px;
    }
  }

  /* A slow machine has no glass (app.css): the same tint on a solid ground, so words never lie on the picture or page beneath. */
  :global(:root[data-slow]) .video-embed-controls summary,
  :global(:root[data-slow]) .video-controls summary,
  :global(:root[data-slow]) .video-embed-controls[open],
  :global(:root[data-slow]) .video-controls[open],
  :global(:root[data-slow]) .video-info summary {
    background: linear-gradient(var(--choir-state-selected), var(--choir-state-selected)), var(--choir-bg);
  }
</style>
