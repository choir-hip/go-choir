<!--
  PublicLanding — choir.news for a signed-out visitor at `/`.

  A broadsheet's first page, then the desktop below it. Above the fold: the
  masthead, what Choir is in three departments (Autoputer, Autopaper,
  Autoradio), the App Store link, and a prompt bar prefilled with the front
  page. The bar is live: the default prompt paints the front list at once (the
  public front route, no model call); the example chips and any words the
  visitor types ask the paper (GET /api/platform/publications/ask: keyword and
  vector over published stories, no model call, a few hundred milliseconds) and
  lay the answer out as a custom edition whose stories link to their real
  /pub/texture/ routes. Under the edition and the footer, the Choir desktop
  itself sits in a framed viewport: scrolling down enters it, scrolling up
  leaves it, and nothing traps the wheel or the touch.

  This page is for `/` only and for a visitor who is not signed in; App.svelte
  decides that. The desktop arrives through the `desktop` slot and is mounted
  when the visitor is about to reach it, so the front page never waits on it.
-->
<script lang="ts">
  import { createEventDispatcher, onMount } from 'svelte';
  import AutopaperStory from '../packages/autopaper/AutopaperStory.svelte';
  import TetraMark from './TetraMark.svelte';
  import { fieldContentKey, rothkoField } from './surface/field-surface.js';
  import {
    editionTime,
    fetchFrontPage,
    formatWhen,
    FRONT_FIRST_PAGE_SIZE,
    layoutFrontPage,
    rankFrontStories,
    type FrontStory,
  } from './autopaper';
  import {
    askPaper,
    AUTORADIO_APP_STORE_URL,
    chipForPrompt,
    clampPrompt,
    DEFAULT_PROMPT,
    EDITION_STORY_LIMIT,
    editionStatusText,
    EXAMPLE_CHIPS,
    isDefaultPrompt,
  } from './landing-edition.js';

  const dispatch = createEventDispatcher<{ signin: void }>();

  // ---- the front list (the default prompt's edition, shown at first paint) ----

  let frontStories: FrontStory[] = [];
  let frontStatus: 'loading' | 'ready' | 'error' = 'loading';

  async function loadFront() {
    frontStatus = 'loading';
    try {
      const page = await fetchFrontPage('', FRONT_FIRST_PAGE_SIZE);
      frontStories = page.stories;
      frontStatus = 'ready';
    } catch (_err) {
      frontStatus = 'error';
    }
  }

  // ---- the prompt bar ----

  let prompt = DEFAULT_PROMPT;
  /** What the edition shows: the front list, or the answer to the words in `customQuery`. */
  let shownMode: 'front' | 'custom' = 'front';
  let customStories: FrontStory[] = [];
  let customQuery = '';
  /** An ask in flight (loading), or the last ask that failed (error). */
  let askState: 'idle' | 'loading' | 'error' = 'idle';
  let pendingQuery = '';
  let askSeq = 0;
  let askAbort: AbortController | null = null;

  $: appliedChip = chipForPrompt(shownMode === 'front' ? DEFAULT_PROMPT : customQuery);
  $: pendingChip = askState === 'loading' ? chipForPrompt(pendingQuery) : null;
  $: activeChipId = (pendingChip || appliedChip)?.id || '';

  async function runAsk(words: string) {
    askAbort?.abort();
    const controller = new AbortController();
    askAbort = controller;
    const seq = ++askSeq;
    pendingQuery = words;
    askState = 'loading';
    try {
      const rows = (await askPaper(words, { signal: controller.signal })) as FrontStory[];
      if (seq !== askSeq) return;
      customStories = rows;
      customQuery = words;
      shownMode = 'custom';
      askState = 'idle';
    } catch (err) {
      if (seq !== askSeq || (err as Error)?.name === 'AbortError') return;
      askState = 'error';
    }
  }

  function resetToFront() {
    askAbort?.abort();
    askSeq++;
    askState = 'idle';
    shownMode = 'front';
    customStories = [];
    customQuery = '';
    prompt = DEFAULT_PROMPT;
  }

  /** The bar's words, as the visitor sent them: the default prompt (or nothing) is the front page. */
  function submit(text: string) {
    const words = clampPrompt(text);
    if (isDefaultPrompt(words)) {
      resetToFront();
      return;
    }
    prompt = words;
    void runAsk(words);
  }

  function pickChip(chip: (typeof EXAMPLE_CHIPS)[number]) {
    prompt = chip.prompt;
    submit(chip.prompt);
  }

  // ---- Rothko fields: every card, control and frame is addressed by its content ----

  /** The deterministic content a field is derived from (story id + revision, edition, control id). */
  const fk = (kind: string, id = '', revision: string | number = '', promptText = '') =>
    ({ content: fieldContentKey({ kind, id, revision, prompt: promptText }) });
  /** A story card: its publication id and latest revision address the field. */
  const storyField = (story: FrontStory) => fk('story', story.publication_id, story.latest_revision);
  /** A story's artwork is masked by its own field so the card's paint shows through its edges. */
  const figureField = (story: FrontStory) =>
    ({ ...fk('figure', story.publication_id, story.latest_revision), mode: 'mask', target: '.ap-figure-link' });
  /** The edition (front page or the words asked) addresses the prompt bar and the briefs shelf. */
  $: editionKey = shownMode === 'custom' ? customQuery : 'front';

  // ---- what is shown ----

  $: layout = layoutFrontPage(
    shownMode === 'custom'
      ? customStories
      : rankFrontStories(frontStories).slice(0, EDITION_STORY_LIMIT),
  );
  $: shownCount = shownMode === 'custom' ? customStories.length : Math.min(frontStories.length, EDITION_STORY_LIMIT);
  $: edition = editionTime(frontStories);
  $: editionISO = Number.isFinite(edition) ? new Date(edition).toISOString() : '';
  $: busy = askState === 'loading' || (shownMode === 'front' && frontStatus === 'loading');

  const today = new Date();
  const todayLabel = today.toLocaleDateString(undefined, { weekday: 'long', year: 'numeric', month: 'long', day: 'numeric' });
  const todayISO = `${today.getFullYear()}-${String(today.getMonth() + 1).padStart(2, '0')}-${String(today.getDate()).padStart(2, '0')}`;

  // ---- the page, and the desktop below it ----

  let scroller: HTMLElement;
  let desktopSection: HTMLElement;
  let desktopMounted = false;

  function prefersReducedMotion(): boolean {
    return typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
  }

  /**
   * Mount the desktop. Its prompt bar takes the keyboard focus when nothing has
   * it, and the browser scrolls a focused field into view, which would carry the
   * page down to the desktop on its own; the page itself holds the focus first,
   * so the desktop waits until the visitor clicks into it.
   */
  function mountDesktop() {
    if (desktopMounted) return;
    if (typeof document !== 'undefined' && (!document.activeElement || document.activeElement === document.body)) {
      scroller?.focus({ preventScroll: true });
    }
    desktopMounted = true;
  }

  function exploreDesktop() {
    mountDesktop();
    desktopSection?.scrollIntoView({ behavior: prefersReducedMotion() ? 'auto' : 'smooth', block: 'start' });
  }

  function backToFront() {
    scroller?.scrollTo({ top: 0, behavior: prefersReducedMotion() ? 'auto' : 'smooth' });
  }

  onMount(() => {
    let observer: IntersectionObserver | null = null;
    let gone = false;
    // A link to /#desktop opens at the desktop.
    if (window.location.hash === '#desktop') {
      mountDesktop();
      requestAnimationFrame(() => desktopSection?.scrollIntoView({ block: 'start' }));
    }
    // The desktop is watched once the edition has its height: before the front
    // list arrives the page is short and the desktop only looks near.
    void loadFront().then(() => {
      if (gone || desktopMounted) return;
      if (typeof IntersectionObserver === 'undefined') {
        mountDesktop();
        return;
      }
      // Mount the desktop a little before the visitor reaches it.
      observer = new IntersectionObserver(
        (entries) => {
          if (entries.some((entry) => entry.isIntersecting)) {
            mountDesktop();
            observer?.disconnect();
          }
        },
        { root: scroller, rootMargin: '0px 0px 30% 0px' },
      );
      observer.observe(desktopSection);
    });
    return () => {
      gone = true;
      observer?.disconnect();
      askAbort?.abort();
    };
  });
</script>

<div class="pl" bind:this={scroller} tabindex="-1" data-public-landing>
  <div class="pl-page">
    <div class="pl-sheet">
      <nav class="pl-bar" aria-label="Choir">
        <a class="pl-brand" href="/" aria-label="Choir">
          <TetraMark label="" size="1.25rem" />
          <span>Choir</span>
        </a>
        <span class="pl-bar-links">
          <button type="button" class="pl-link" data-landing-explore on:click={exploreDesktop}>Explore Desktop ↓</button>
          <button type="button" class="pl-link pl-link-strong" data-landing-signin on:click={() => dispatch('signin')}>Sign in</button>
        </span>
      </nav>

      <header class="pl-masthead" data-landing-masthead>
        <div class="pl-masthead-mark">
          <TetraMark label="" size="3.5rem" mode={busy ? 'thinking' : 'idle'} />
        </div>
        <h1 class="pl-nameplate">Choir</h1>
        <p class="pl-edition">
          <time class="pl-edition-date" datetime={todayISO}>{todayLabel}</time>
          <span class="pl-tagline">The automatic computer</span>
          {#if editionISO}
            <span class="pl-edition-updated">Updated <time datetime={editionISO}>{formatWhen(editionISO)}</time></span>
          {/if}
        </p>
      </header>

      <section class="pl-hero" aria-label="What Choir is" data-landing-hero>
        <p class="pl-lede">
          Choir is a computer that keeps working when you are not looking at it: it writes the news
          from primary sources, reads it to you, and builds more of itself under your supervision.
        </p>
        <ul class="pl-departments">
          <li use:rothkoField={fk('dept', 'autoputer')}>
            <p class="pl-dept-name">Autoputer</p>
            <p class="pl-dept-body">Your persistent automatic computer. It keeps your files, mail and work, and improves itself in disposable capsules you can inspect and roll back.</p>
          </li>
          <li use:rothkoField={fk('dept', 'autopaper')}>
            <p class="pl-dept-name">Autopaper</p>
            <p class="pl-dept-body">Cited journalism composed from primary sources. Every story is a living page with its versions and its sources one click away.</p>
          </li>
          <li use:rothkoField={fk('dept', 'autoradio')}>
            <p class="pl-dept-name">Autoradio</p>
            <p class="pl-dept-body">A live personal radio made from your paper and your shows: a programme you can talk to, with the story behind every segment.</p>
          </li>
        </ul>
        <p class="pl-actions">
          <a
            class="pl-button pl-button-primary"
            href={AUTORADIO_APP_STORE_URL}
            target="_blank"
            rel="noopener noreferrer"
            data-landing-appstore
            use:rothkoField={{ ...fk('cta', 'appstore'), tone: 'accent' }}
          >Get Autoradio 1 on the App Store</a>
          <button type="button" class="pl-button" data-landing-signin use:rothkoField={fk('cta', 'signin')} on:click={() => dispatch('signin')}>Sign in</button>
          <button type="button" class="pl-button" data-landing-explore use:rothkoField={fk('cta', 'explore')} on:click={exploreDesktop}>Explore Desktop ↓</button>
        </p>
      </section>

      <section class="pl-ask" aria-label="Compose an edition" data-landing-ask>
        <p class="pl-label">Your edition</p>
        <form class="pl-form" use:rothkoField={fk('prompt-bar', editionKey)} on:submit|preventDefault={() => submit(prompt)}>
          <label class="pl-sr" for="pl-prompt">Ask the paper</label>
          <input
            id="pl-prompt"
            class="pl-input"
            type="text"
            name="q"
            autocomplete="off"
            spellcheck="false"
            enterkeyhint="search"
            maxlength="300"
            placeholder={DEFAULT_PROMPT}
            data-landing-prompt
            bind:value={prompt}
          />
          <button class="pl-submit" type="submit" disabled={askState === 'loading'} data-landing-submit use:rothkoField={{ ...fk('cta', 'compose'), tone: 'accent' }}>
            {askState === 'loading' ? 'Composing…' : 'Compose'}
          </button>
        </form>
        <ul class="pl-chips" aria-label="Example editions" data-landing-chips>
          {#each EXAMPLE_CHIPS as chip (chip.id)}
            <li>
              <button
                type="button"
                class="pl-chip"
                class:current={chip.id === activeChipId}
                aria-pressed={chip.id === activeChipId}
                data-landing-chip={chip.id}
                use:rothkoField={{ ...fk('chip', chip.id), tone: chip.id === activeChipId ? 'accent' : 'field' }}
                on:click={() => pickChip(chip)}
              >{chip.label}</button>
            </li>
          {/each}
        </ul>

        <div class="pl-status" data-landing-status role="status" aria-live="polite">
          {#if askState === 'loading'}
            <span class="pl-status-text">Composing an edition for “{pendingQuery}”…</span>
          {:else if askState === 'error'}
            <span class="pl-status-text pl-status-error" data-landing-error>The paper could not be asked just now.</span>
            <button type="button" class="pl-link" on:click={() => submit(prompt)}>Try again</button>
            <button type="button" class="pl-link" on:click={resetToFront}>Reset to front page</button>
          {:else if shownMode === 'custom'}
            <span class="pl-status-text" data-landing-custom-status>{editionStatusText(customQuery, customStories.length)}</span>
            <button type="button" class="pl-link" data-landing-reset on:click={resetToFront}>Reset to front page</button>
            <a class="pl-link" href={AUTORADIO_APP_STORE_URL} target="_blank" rel="noopener noreferrer" data-landing-listen>Listen in Autoradio ↗</a>
          {:else if frontStatus === 'ready'}
            <span class="pl-status-text">Front page · {shownCount} {shownCount === 1 ? 'story' : 'stories'}</span>
          {/if}
        </div>
      </section>

      <main class="pl-edition-body" data-landing-edition aria-busy={busy}>
        {#if shownMode === 'front' && frontStatus === 'loading'}
          <p class="pl-empty" role="status">Loading the front page…</p>
        {:else if shownMode === 'front' && frontStatus === 'error'}
          <p class="pl-empty pl-empty-error" role="alert" data-landing-front-error>
            Could not load stories. <button type="button" class="pl-link" on:click={loadFront}>Try again</button>
          </p>
        {:else if shownCount === 0}
          <p class="pl-empty" data-landing-empty>
            {shownMode === 'custom'
              ? 'Nothing published matches those words yet. Try a broader phrase, or reset to the front page.'
              : 'No stories yet.'}
          </p>
        {:else}
          <div class="pl-grid" class:pl-dim={askState === 'loading'} data-landing-grid>
            {#if layout.lead}
              <div class="pl-cell pl-cell-lead" data-landing-lead use:rothkoField={storyField(layout.lead)} use:rothkoField={figureField(layout.lead)}>
                <AutopaperStory story={layout.lead} tier="lead" rank={0} />
              </div>
            {/if}
            {#each layout.top as story, i (story.publication_id)}
              <div class="pl-cell pl-cell-top" use:rothkoField={storyField(story)} use:rothkoField={figureField(story)}>
                <AutopaperStory {story} tier="top" rank={i + 1} />
              </div>
            {/each}
            {#if layout.briefs.length}
              <section class="pl-cell pl-cell-briefs" aria-label="In brief" use:rothkoField={fk('briefs', layout.briefs.map((b) => b.publication_id).join(','), layout.briefs.map((b) => b.latest_revision).join(','))}>
                <p class="pl-label" aria-hidden="true">In brief</p>
                <ul class="pl-list">
                  {#each layout.briefs as story, i (story.publication_id)}
                    <li><AutopaperStory {story} tier="brief" rank={1 + layout.top.length + i} /></li>
                  {/each}
                </ul>
              </section>
            {/if}
          </div>
          {#if layout.more.length}
            <section class="pl-more" aria-label="More stories" class:pl-dim={askState === 'loading'} use:rothkoField={fk('more', editionKey, layout.more.length)}>
              <p class="pl-label" aria-hidden="true">More stories</p>
              <ol class="pl-list pl-list-more">
                {#each layout.more as story, i (story.publication_id)}
                  <li><AutopaperStory {story} tier="more" rank={1 + layout.top.length + layout.briefs.length + i} /></li>
                {/each}
              </ol>
            </section>
          {/if}
        {/if}
      </main>

      <footer class="pl-footer" data-landing-footer>
        <p>
          <a href="/privacy">Privacy</a> · <a href="/terms">Terms</a>
        </p>
        <p class="pl-footer-note">Stories are written by Autopaper's agent desks from cited sources. Choosing an edition asks the published stories; it costs no model call.</p>
      </footer>
    </div>

    <section class="pl-desktop" bind:this={desktopSection} id="desktop" aria-label="The Choir desktop" data-landing-desktop>
      <div class="pl-sheet pl-desktop-head">
        <div>
          <p class="pl-label pl-label-flush">Explore the Choir Desktop</p>
          <p class="pl-desktop-note">The same desktop your computer opens to: Autopaper, Texture, Mail and the rest, live below. Sign in to keep your work.</p>
        </div>
        <p class="pl-desktop-actions">
          <button type="button" class="pl-button" data-landing-back use:rothkoField={fk('cta', 'back')} on:click={backToFront}>Back to front page ↑</button>
          <button type="button" class="pl-button pl-button-primary" data-landing-signin use:rothkoField={{ ...fk('cta', 'signin-desktop'), tone: 'accent' }} on:click={() => dispatch('signin')}>Sign in</button>
        </p>
      </div>
      <div class="pl-sheet">
        <div class="pl-mat" use:rothkoField={fk('frame', 'desktop')}>
        <div class="pl-frame" data-landing-frame>
          {#if desktopMounted}
            <slot name="desktop" />
          {:else}
            <p class="pl-frame-wait" role="status">Opening the desktop…</p>
          {/if}
        </div>
        </div>
      </div>
    </section>
  </div>
</div>

<style>
  /* The Color Field canvas and tonal fields are token-driven: Rothko Triad
     and Rothko Daylight carry their underpainting glazes, and every other
     theme gets a graceful accent-tinted fallback. The variables below are
     the ones AutopaperStory reads; the container name is the one its size
     queries ask for. */
  .pl {
    --ap-paper: var(--choir-panel);
    --ap-ink: var(--choir-fg);
    --ap-ink-soft: color-mix(in srgb, var(--ap-ink) 84%, var(--ap-paper));
    --ap-ink-muted: var(--choir-muted);
    --ap-rule: color-mix(in srgb, var(--ap-ink) 16%, transparent);
    --ap-serif: var(--choir-font-display, 'Iowan Old Style', Charter, Georgia, ui-serif, serif);
    --pl-sans: var(--choir-font-ui, -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, sans-serif);
    --pl-card-radius: 12px;
    --pl-control-radius: 8px;
    --pl-card-bg: var(--choir-panel-soft);
    --pl-card-border: var(--choir-border);
    width: 100%;
    height: 100%;
    overflow-x: hidden;
    overflow-y: auto;
    overscroll-behavior-y: auto;
    -webkit-overflow-scrolling: touch;
    background:
      radial-gradient(ellipse 88% 52% at 50% -12%, color-mix(in srgb, var(--choir-accent-2) 12%, transparent), transparent 70%),
      var(--choir-bg);
    color: var(--choir-fg);
    font-family: var(--pl-sans);
  }

  /* Rothko Triad and Rothko Daylight are square: no rounded corner on any
     card, control or frame of the public page. The field's own contour, not
     a radius, is the card's outline (docs/design/rothko-field-visual-
     surface-2026-12-21.md). */
  :global(:root[data-theme-id='rothko']) .pl,
  :global(:root[data-theme-id='rothko-daylight']) .pl {
    --pl-card-radius: 0px;
    --pl-control-radius: 0px;
  }

  /* A painted host hands its fill, outline and glass to its field plate. The
     plate sits under the content (z-index -1 in the host's own stacking
     context) and ignores the pointer. */
  /* [data-rothko-field] lifts this above the cards' own double-scoped rules. */
  .pl :global(.rf-host[data-rothko-field]) {
    position: relative;
    isolation: isolate;
    border-color: transparent;
    background: transparent;
    box-shadow: none;
    backdrop-filter: none;
  }

  /* Focus is in the caret and the accent rule under the words, never a box drawn round the field. */
  .pl :global(.rf-host[data-rothko-field].pl-form:focus-within) {
    box-shadow: none;
  }

  .pl :global(.rf-host.pl-form .pl-input:focus-visible) {
    text-decoration: none;
    box-shadow: inset 0 -2px 0 color-mix(in srgb, var(--choir-accent) 70%, transparent);
  }

  /* The accent field's body answers the pointer; nothing is lifted. */
  .pl :global(.rf-host.pl-button-primary:hover),
  .pl :global(.rf-host.pl-submit:hover:not(:disabled)) {
    --rf-accent: color-mix(in srgb, var(--choir-accent) 86%, var(--choir-fg));
  }

  /* Where the page carries fields it draws no lines, and the padding is the
     margin round the text: the field's body covers the whole box, so the text
     stands this far inside it. The gaps let two projections meet without the
     bodies touching. */
  :global(:root[data-theme-id='rothko']) .pl,
  :global(:root[data-theme-id='rothko-daylight']) .pl {
    --pl-line: transparent;
    --pl-field-pad: clamp(1.35rem, 5.6vw, 1.9rem);
    --pl-field-gap: 2.4rem;
    --pl-control-pad: 0.7rem 1.6rem;
    --pl-control-gap: 1.15rem;
  }

  :global(:root[data-theme-id='rothko']) .pl {
    background:
      radial-gradient(ellipse 78% 52% at 16% 6%, color-mix(in srgb, var(--choir-accent-2) 20%, transparent), transparent 64%),
      radial-gradient(ellipse 64% 44% at 86% 12%, color-mix(in srgb, var(--choir-accent-2) 13%, transparent), transparent 66%),
      radial-gradient(ellipse 82% 62% at 50% 102%, color-mix(in srgb, var(--choir-danger) 18%, transparent), transparent 72%),
      radial-gradient(ellipse 56% 38% at 78% 78%, color-mix(in srgb, var(--choir-accent) 10%, transparent), transparent 70%),
      var(--choir-bg);
  }

  :global(:root[data-theme-id='rothko-daylight']) .pl {
    background:
      radial-gradient(ellipse 76% 50% at 18% 4%, color-mix(in srgb, var(--choir-accent-2) 18%, transparent), transparent 64%),
      radial-gradient(ellipse 68% 46% at 86% 18%, color-mix(in srgb, var(--choir-danger) 12%, transparent), transparent 68%),
      radial-gradient(ellipse 80% 56% at 50% 104%, color-mix(in srgb, var(--choir-accent-2) 14%, transparent), transparent 72%),
      linear-gradient(180deg, var(--choir-bg-2), var(--choir-bg) 62%);
  }

  .pl:focus {
    outline: none;
  }

  @media (prefers-reduced-motion: no-preference) {
    .pl {
      scroll-behavior: smooth;
    }
  }

  .pl-page {
    container: autopaper / inline-size;
    width: 100%;
  }

  .pl-sheet {
    --ap-gap-x: 1.9rem;
    --ap-gap-y: 1.75rem;
    width: 100%;
    max-width: 1240px;
    margin: 0 auto;
    padding: 0 clamp(1rem, 3.5vw, 2rem);
  }

  .pl-sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
    white-space: nowrap;
  }

  /* ---- top bar ---- */

  .pl-bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 1rem;
    padding: 1rem 0 0.45rem;
    border-bottom: 1px solid var(--pl-line, var(--choir-border));
  }

  .pl-brand {
    display: inline-flex;
    align-items: center;
    gap: 0.55rem;
    min-height: 2.5rem;
    color: var(--choir-fg);
    text-decoration: none;
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: 1.05rem;
    font-weight: 700;
    letter-spacing: 0.01em;
  }

  .pl-bar-links {
    display: flex;
    align-items: center;
    gap: 1.25rem;
  }

  .pl-link {
    min-height: 2.5rem;
    padding: 0;
    border: 0;
    background: transparent;
    color: var(--choir-muted);
    font: inherit;
    font-size: 0.78rem;
    font-weight: 600;
    letter-spacing: 0.06em;
    text-decoration: underline;
    text-decoration-color: var(--choir-border-strong);
    text-underline-offset: 0.25em;
    text-transform: uppercase;
    cursor: pointer;
  }

  a.pl-link {
    display: inline-flex;
    align-items: center;
  }

  .pl-link:hover {
    color: var(--choir-fg);
    text-decoration-color: currentColor;
  }

  .pl-link-strong {
    color: var(--choir-accent);
    font-weight: 700;
  }

  .pl-link:focus-visible,
  .pl-button:focus-visible,
  .pl-chip:focus-visible,
  .pl-submit:focus-visible,
  .pl-brand:focus-visible,
  .pl-footer a:focus-visible {
    outline: 2px solid var(--choir-accent);
    outline-offset: 3px;
  }

  /* ---- masthead ---- */

  .pl-masthead {
    padding: 1.2rem 0 0.45rem;
    text-align: center;
  }

  .pl-masthead-mark {
    display: flex;
    align-items: center;
    justify-content: center;
    margin: 0 auto 0.7rem;
  }

  .pl-nameplate {
    margin: 0;
    padding: 0 0 0.65rem;
    border-bottom: 1px solid var(--pl-line, var(--choir-border));
    color: var(--choir-fg);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: clamp(3rem, 15vw, 6.6rem);
    font-weight: 700;
    line-height: 1;
    letter-spacing: -0.02em;
    text-shadow: 0 2px 28px color-mix(in srgb, var(--choir-accent-2) 20%, transparent);
  }

  .pl-edition {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    align-items: baseline;
    gap: 0.15rem 1rem;
    margin: 0;
    padding: 0.55rem 0;
    border-bottom: 1px solid var(--pl-line, var(--choir-border));
    color: var(--choir-muted);
    font-size: 0.74rem;
    letter-spacing: 0.04em;
    line-height: 1.4;
  }

  .pl-edition-date {
    color: var(--choir-fg);
    font-weight: 600;
  }

  .pl-tagline {
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: 0.9rem;
    font-style: italic;
    letter-spacing: 0;
  }

  /* ---- hero ---- */

  .pl-hero {
    padding: 1.9rem 0 1.7rem;
    border-bottom: 1px solid var(--pl-line, var(--choir-border));
  }

  .pl-lede {
    max-width: 38em;
    margin: 0 auto 1.5rem;
    color: var(--choir-fg);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: clamp(1.25rem, 4.6vw, 1.9rem);
    line-height: 1.32;
    text-align: center;
    text-wrap: balance;
  }

  .pl-departments {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    gap: var(--pl-field-gap, 1rem) var(--ap-gap-x);
    margin: 0 0 1.6rem;
    padding: 0;
    list-style: none;
  }

  .pl-departments li {
    min-width: 0;
    padding: var(--pl-field-pad, 1rem 1.15rem 1.15rem);
    border: 1px solid var(--pl-card-border);
    border-radius: var(--pl-card-radius);
    background: var(--pl-card-bg);
    box-shadow: var(--choir-shadow-soft);
    backdrop-filter: blur(var(--choir-blur, 12px));
  }

  .pl-dept-name {
    margin: 0 0 0.4rem;
    color: var(--choir-accent);
    font-size: 0.7rem;
    font-weight: 700;
    letter-spacing: 0.16em;
    text-transform: uppercase;
  }

  .pl-dept-body {
    margin: 0;
    color: var(--choir-muted);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: 1rem;
    line-height: 1.5;
  }

  .pl-actions,
  .pl-desktop-actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: var(--pl-control-gap, 0.65rem);
    margin: 0;
  }

  .pl-button {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-height: 2.75rem;
    padding: var(--pl-control-pad, 0.55rem 1.25rem);
    border: 1px solid var(--choir-border-strong);
    border-radius: var(--pl-control-radius);
    background: color-mix(in srgb, var(--choir-panel) 72%, transparent);
    color: var(--choir-fg);
    box-shadow: var(--choir-shadow-soft);
    font: inherit;
    font-size: 0.78rem;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-decoration: none;
    text-transform: uppercase;
    cursor: pointer;
    transition: background 120ms ease, color 120ms ease, box-shadow 120ms ease;
  }

  .pl-button:hover {
    background: var(--choir-panel-strong);
    color: var(--choir-fg);
    box-shadow: var(--choir-shadow-floating);
  }

  .pl-button-primary {
    border-color: color-mix(in srgb, var(--choir-accent) 70%, transparent);
    background: var(--choir-accent);
    color: var(--choir-on-accent);
    box-shadow: 0 12px 28px color-mix(in srgb, var(--choir-accent) 26%, transparent);
  }

  .pl-button-primary:hover {
    background: color-mix(in srgb, var(--choir-accent) 86%, var(--choir-fg));
    color: var(--choir-on-accent);
  }

  /* ---- the prompt bar ---- */

  .pl-ask {
    padding: 1.7rem 0 1.1rem;
  }

  .pl-label {
    margin: 0 0 0.65rem;
    padding: 0;
    color: var(--choir-muted);
    font-size: 0.72rem;
    font-weight: 700;
    letter-spacing: 0.16em;
    text-transform: uppercase;
  }

  .pl-label-flush {
    margin-bottom: 0.35rem;
  }

  .pl-form {
    display: flex;
    gap: 0.35rem;
    padding: 0.5rem;
    border: 1px solid var(--choir-border-strong);
    border-radius: var(--pl-card-radius);
    background: var(--pl-card-bg);
    box-shadow: var(--choir-shadow-soft);
    backdrop-filter: blur(var(--choir-blur, 12px));
  }

  .pl-form:focus-within {
    outline: none;
    box-shadow:
      var(--choir-shadow-soft),
      0 0 0 2px color-mix(in srgb, var(--choir-accent) 55%, transparent);
  }

  .pl-input {
    flex: 1;
    min-width: 0;
    min-height: 3rem;
    padding: 0.55rem 1.1rem;
    border: 0;
    border-radius: var(--pl-control-radius);
    background: transparent;
    color: var(--choir-fg);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: max(16px, 1.05rem);
    outline: none;
    text-overflow: ellipsis;
  }

  .pl-input::placeholder {
    color: var(--choir-subtle);
  }

  .pl-submit {
    flex: none;
    min-width: 6.5rem;
    padding: 0 1.25rem;
    border: 0;
    border-radius: var(--pl-control-radius);
    background: var(--choir-accent);
    color: var(--choir-on-accent);
    box-shadow: 0 10px 24px color-mix(in srgb, var(--choir-accent) 26%, transparent);
    font: inherit;
    font-size: 0.78rem;
    font-weight: 700;
    letter-spacing: 0.08em;
    text-transform: uppercase;
    cursor: pointer;
  }

  .pl-submit:hover:not(:disabled) {
    background: color-mix(in srgb, var(--choir-accent) 86%, var(--choir-fg));
  }

  .pl-submit:disabled {
    cursor: progress;
    opacity: 0.75;
  }

  .pl-chips {
    display: flex;
    flex-wrap: wrap;
    gap: var(--pl-control-gap, 0.5rem);
    margin: var(--pl-control-gap, 0.85rem) 0 0;
    padding: 0;
    list-style: none;
  }

  .pl-chip {
    min-height: 2.25rem;
    padding: 0.4rem 1.25rem;
    border: 1px solid var(--choir-border);
    border-radius: var(--pl-control-radius);
    background: color-mix(in srgb, var(--choir-panel) 55%, transparent);
    color: var(--choir-muted);
    font: inherit;
    font-size: 0.8rem;
    cursor: pointer;
  }

  .pl-chip:hover {
    border-color: var(--choir-border-strong);
    background: var(--pl-card-bg);
    color: var(--choir-fg);
  }

  .pl-chip.current {
    border-color: var(--choir-accent);
    background: var(--choir-accent);
    color: var(--choir-on-accent);
    box-shadow: 0 6px 16px color-mix(in srgb, var(--choir-accent) 24%, transparent);
  }

  .pl-status {
    display: flex;
    flex-wrap: wrap;
    align-items: baseline;
    gap: 0 1.1rem;
    min-height: 2.5rem;
    margin-top: 0.45rem;
    padding: 0.25rem 0;
    border-bottom: 1px solid var(--pl-line, var(--choir-border));
    font-size: 0.8rem;
    line-height: 2.4;
  }

  .pl-status-text {
    color: var(--choir-muted);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-style: italic;
    font-size: 0.92rem;
    overflow-wrap: anywhere;
  }

  .pl-status-error {
    color: var(--choir-status-danger, var(--choir-danger));
  }

  /* ---- the edition ---- */

  .pl-edition-body {
    padding: 1.5rem 0 1.2rem;
  }

  .pl-empty {
    margin: 0;
    padding: 2.5rem 0;
    color: var(--choir-muted);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: 1.1rem;
    font-style: italic;
    text-align: center;
  }

  .pl-empty-error {
    color: var(--choir-status-danger, var(--choir-danger));
  }

  .pl-dim {
    opacity: 0.5;
    transition: opacity 120ms ease;
  }

  .pl-grid {
    display: grid;
    grid-template-columns: minmax(0, 1fr);
    grid-auto-flow: row dense;
    gap: var(--pl-field-gap, var(--ap-gap-y)) var(--ap-gap-x);
    margin: 0;
    padding: 0;
  }

  .pl-cell {
    position: relative;
    min-width: 0;
    padding: var(--pl-field-pad, 1.15rem 1.25rem 1.25rem);
    border: 1px solid var(--pl-card-border);
    border-radius: var(--pl-card-radius);
    background: var(--pl-card-bg);
    box-shadow: var(--choir-shadow-soft);
    backdrop-filter: blur(var(--choir-blur, 12px));
  }

  .pl-list {
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .pl-list li {
    break-inside: avoid;
    padding: 0.65rem 0;
    border-bottom: 1px solid var(--pl-line, var(--choir-border));
  }

  .pl-list li:first-child {
    padding-top: 0.1rem;
  }

  .pl-list li:last-child {
    border-bottom: 0;
  }

  .pl-more {
    margin-top: var(--pl-field-gap, 1.75rem);
    padding: var(--pl-field-pad, 1rem 1.25rem 1.1rem);
    border: 1px solid var(--pl-card-border);
    border-radius: var(--pl-card-radius);
    background: var(--pl-card-bg);
    box-shadow: var(--choir-shadow-soft);
    backdrop-filter: blur(var(--choir-blur, 12px));
  }

  .pl-list-more {
    column-gap: var(--ap-gap-x);
    column-rule: 1px solid var(--pl-line, var(--choir-border));
  }

  /* ---- footer ---- */

  .pl-footer {
    padding: 1.4rem 0 2.5rem;
    border-top: 1px solid var(--pl-line, var(--choir-border));
    color: var(--choir-muted);
    font-size: 0.78rem;
    text-align: center;
  }

  .pl-footer p {
    margin: 0;
  }

  .pl-footer a {
    min-height: 2.5rem;
    padding: 0.4rem 0.25rem;
    color: var(--choir-accent);
    text-decoration-color: var(--choir-border-strong);
    text-underline-offset: 0.2em;
  }

  .pl-footer-note {
    margin-top: 0.35rem !important;
    font-family: var(--choir-font-display, var(--ap-serif));
    font-style: italic;
  }

  /* ---- the desktop below ---- */

  .pl-desktop {
    padding: 2.2rem 0 3.2rem;
    border-top: 1px solid var(--pl-line, var(--choir-border));
    background: color-mix(in srgb, var(--choir-bg) 78%, var(--choir-panel));
    /* Reaching the desktop by link or button puts its heading at the top. */
    scroll-margin-top: 0;
  }

  .pl-desktop-head {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    justify-content: space-between;
    gap: 0.8rem 1.5rem;
    padding-bottom: 1.2rem;
  }

  .pl-desktop-note {
    max-width: 38em;
    margin: 0;
    color: var(--choir-muted);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-size: 1rem;
    line-height: 1.4;
  }

  .pl-desktop-actions {
    justify-content: flex-start;
  }

  /* The frame is the desktop's viewport. A transform makes it the containing
     block of the desktop's fixed layers (prompt bar, menus, windows), so they
     stay inside it, and the desktop's own full-viewport height is replaced by
     the frame's. The wheel and the touch fall through to the page. */
  /* The mat is the Rothko field's frame around the desktop viewport. Off the
     Rothko themes it is plain padding-free chrome and the frame carries the
     border and radius itself. */
  .pl-mat {
    position: relative;
    isolation: isolate;
  }

  :global(:root[data-theme-id='rothko']) .pl-mat,
  :global(:root[data-theme-id='rothko-daylight']) .pl-mat {
    padding: clamp(0.6rem, 1.6vw, 1.1rem);
  }

  .pl-frame {
    position: relative;
    height: 82vh;
    height: 82dvh;
    min-height: 34rem;
    overflow: hidden;
    border: 1px solid var(--choir-border);
    border-radius: var(--pl-card-radius);
    background: var(--choir-bg);
    box-shadow: var(--choir-shadow-floating);
    transform: translateZ(0);
    contain: layout paint;
  }

  .pl-frame :global(.desktop) {
    height: 100%;
    min-height: 0;
  }

  .pl-frame :global(.desktop-area) {
    height: auto;
    min-height: 0;
  }

  .pl-frame-wait {
    display: grid;
    place-items: center;
    height: 100%;
    margin: 0;
    color: var(--choir-muted);
    font-family: var(--choir-font-display, var(--ap-serif));
    font-style: italic;
  }

  /* ---- tablet and wide: the same breakpoints as the Autopaper app ---- */

  @container autopaper (min-width: 641px) {
    .pl-sheet {
      padding-inline: clamp(1.5rem, 4cqi, 2.5rem);
    }

    .pl-edition {
      justify-content: space-between;
    }

    .pl-departments {
      grid-template-columns: repeat(3, minmax(0, 1fr));
    }

    .pl-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }

    .pl-cell-lead,
    .pl-cell-briefs {
      grid-column: span 2;
    }

    .pl-cell-briefs .pl-list {
      columns: 2;
      column-gap: var(--ap-gap-x);
      column-rule: 1px solid var(--pl-line, var(--choir-border));
    }

    .pl-list-more {
      columns: 2;
    }
  }

  @container autopaper (min-width: 1100px) {
    .pl-sheet {
      --ap-gap-x: 2rem;
    }

    .pl-grid {
      grid-template-columns: repeat(4, minmax(0, 1fr));
    }

    .pl-list-more {
      columns: 3;
    }
  }

  @media (max-width: 520px) {
    .pl-bar-links .pl-link:first-child {
      display: none;
    }

    .pl-button {
      flex: 1 1 100%;
    }

    .pl-submit {
      min-width: 5.5rem;
      padding: 0 0.9rem;
    }

    .pl-frame {
      min-height: 30rem;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .pl-button,
    .pl-dim {
      transition: none;
    }
  }
</style>
