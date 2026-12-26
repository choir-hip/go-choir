<!--
  Desktop — the window host (slices H1 to H4): floating windows, their
  z-order, restore and persistence, and the slots the shell surfaces draw in.
  The launcher, desktop icons, overview, prompt bar, notifications and the
  context-menu renderer are packages (lib/shell-slots.ts, lib/menu-host.ts);
  for a slot with no healthy package the host shows its last-resort surface
  (LastResort.svelte), and Mod+Alt+R opens the recovery surface; a page
  loaded with ?recovery=core loads no surface package and opens it (L4). The prompt
  bar's door is lib/prompt-submit.ts.

  Layout:
    - The desktop-icons surface on the desktop surface
    - Floating windows draggable/resizable on top of icons
    - The prompt surface fixed at the viewport bottom (or top)

  Responsive layout across three breakpoints:
    - Desktop (>1024px): full floating icons with labels, floating draggable windows
    - Tablet (768-1024px): floating icons, windows with max-width constraint
    - Mobile (<768px): same floating desktop/window model with tighter geometry

  Data attributes for test targeting:
    data-desktop             — root desktop container
    data-desktop-windows     — window container area
    data-desktop-surface     — desktop surface with floating icons
    data-shell               — authenticated shell anchor for product-path tests
-->
<script>
  import { createEventDispatcher } from 'svelte';
  import { createCrashGuard, createProofClock, readLiveTabs, startPresence, withTimeout, LIVENESS_TIMEOUT_MS, HOLD_CLOSE_FIRST_AFTER, QUIET_MS } from './crash-guard.js';
  import { scopedKey } from './user-scope.js';
  import { setWindowStepSink } from './window-step';
  import { crashHeldMap, crashReopened, crashHoldFor, currentCrashHold, markCrashReopened, forgetCrashReopened } from './stores/crash-hold.js';
  import { links } from './services/links';
  import { onMount } from 'svelte';
  import { onDestroy } from 'svelte';
  import { tick } from 'svelte';
  import { fetchWithRenewal, AuthRequiredError, renewSession } from './auth.js';
  import { handoffToComputerSurfaceIfStale } from './computer-surface-handoff.js';
  import { createPromptSubmitter } from './prompt-submit';
  import { adoptDesktopState, desktopStateSnapshot, fetchDesktopState, forgetDesktopState, saveDesktopState } from './desktop.js';
  import { fromServerState, mergedWindowsToUi } from './desktop-merge.js';
  import {
    acceptedSaveAdoption,
    canApplyCleanLiveRemote,
    canAutoSave,
    canSendKeepalive,
    canSendOutgoingDriverSave,
    classifySaveError,
    createLayoutSaveSlot,
    createTrailingSingleFlight,
    decideSwitchCancelReconcile,
    remoteOwnerMatches,
    retryBootAction,
    samePairedBase,
    shouldApplyLiveRemoteBase,
    shouldClearDirtyAfterAck,
    shouldIgnoreBootLayoutSave,
    shouldMarkCapturedOutgoingFailure,
    shouldMarkKeepaliveUnconfirmed,
    shouldWarnBeforeUnload,
    shouldWarnOnDeliberateExit,
    validRevisionToken,
    waitAndDecideDeliberateExit,
    waitForLayoutSaveToSettle,
  } from './desktop-layout-sync.js';
  import { withDesktopSelector } from './desktop-selector.js';
  import {
    currentSessionId,
    dispatchLiveEvent,
    isDrivingSession,
    isOwnLiveEvent,
    liveEventKind,
    liveEventPayload,
    observeRemoteDriverSession,
    renewDriverLease,
  } from './live-events.js';
  import ChoirField from './ChoirField.svelte';
  import UpdateChip from './UpdateChip.svelte';
  import FloatingWindow from './FloatingWindow.svelte';
  import AppHost from './AppHost.svelte';
  import ShellSlot from './ShellSlot.svelte';
  import LastResort from './LastResort.svelte';
  import { activeSurfaces, describeRecovery, launcherState, recoveryBoot, restoreSurfacePackage, setLauncherOpen, toggleLauncher } from './shell-slots';
  import { promptTargetFor } from './prompt-focus';
  import { dismissNotification, notifications, postNotification } from './services/notifications';
  import { startChangelogWatch } from './changelog-watch';
  import './menu-host';
  import { contextMenu } from './context-menu';
  import ModalHost from './ModalHost.svelte';
  import LayoutExitChoice from './LayoutExitChoice.svelte';
  import { closeModalFor, openModal } from './modal';
  import './installed-surfaces';
  import './services/windows';
  import { installContextCoverage } from './context-coverage';
  import { bindShellHost, copyText as shellCopyText, openFile as shellOpenFile } from './shell-services';
  import { setTheme as setShellTheme } from './services/theme';
  import { getSetting, onSetting, settingSections } from './services/settings';
  import { BACKGROUND_FIT_KEY, BACKGROUND_KEY, BACKGROUND_SETTING_PKG, backgroundLayerStyle } from './desktop-background';
  import { bindCommandActions, commands, installKeyCapture } from './services/commands';
  import fileRoutes from './file-routes.json';
  import {
    windows,
    activeWindowId,
    liveStatus,
    iconPositions,
    showDesktopMode,
    selectedIconId,
    moveIcon,
    openWindows as openWindowList,
    LAUNCHER_APPS,
    DESKTOP_ICON_APPS,
    registryRevision,
    toggleShowDesktop,
    openApp,
    closeWindow,
    focusWindow,
    minimizeWindow,
    maximizeWindow,
    restoreWindow,
    moveWindow,
    resizeWindow,
    clearWindowRestoreSuspension,
    setWindowCrashAutoKey,
    suspendWindowBody,
    suspendBackgroundHeavyWindows,
    updateWindowAppContext,
    setWindows,
    setIconPositions,
    getDefaultIconPositions,
    getAppDefinition,
    getAppIcon,
    getViewportMetrics,
    isHeavyAppId,
    normalizeAppId,
  } from './stores/desktop.js';
  import { PACKAGE_MEDIA_ROUTES } from './apps/registry';
  import { fitRectInside, measureDesktopBox, publicWindowGeometry } from './window-area.js';
  import { clearInstalledPackages, refreshInstalledPackages } from './apps/packages';
  import { clearProviderSelections, loadProviderSelections } from './services/provider-selection';
  import { canOpenWith, TEXT_OPENER_APP_ID } from './open-with';
  import {
    createOverviewPreviewDecisions,
    getOverviewPreviewDecision,
  } from './desktop-overview-preview.js';

  export let currentUser = null;
  export let authenticated = false;
  export let promptReplay = null;
  export let appReplay = null;
  export let publicRoutePath = '';
  export let theme = null;

  const dispatch = createEventDispatcher();

  // ---- Bootstrap data (preserved for session renewal, not displayed) ----
  let bootstrapData = null;
  let bootstrapError = '';
  let bootstrapStable = false;
  let desktopReady = false;
  let promptPlaceholder = '';
  let promptStatus = '';
  // True from prompt submit until the conductor's decision arrives; the
  // prompt surface sweeps an accent across that gap (about 0.6 s).
  let promptRouting = false;
  // The recovery surface (H4): every shell slot, who draws it, and "use default".
  let recoveryOpen = false;
  let recoveryRows = [];
  // Where the last text went (slice H3): { state: 'routing' | 'routed', label }.
  let promptRoute = null;
  let mounted = false;
  let authenticatedStartupRunning = false;
  let stopChangelogWatch = () => {};
  let lastAuthenticated = null;
  let lastPromptReplayId = null;
  let lastAppReplayId = null;
  let lastOpenedPublicRoutePath = '';

  // ---- WebSocket state ----
  let ws = null;
  let wsClosedByLogout = false;
  let wsReconnectAttempt = 0;
  let wsReconnecting = false;
  let lastLiveStreamSeq = 0;
  const MAX_WS_RECONNECT_ATTEMPTS = 5;
  const WS_RECONNECT_BASE_DELAY = 1000;

  // ---- Desktop state persistence ----
  let stateLoaded = false;
  let applyingPersistedDesktopState = false;
  let saveTimer = null;
  const SAVE_DEBOUNCE_MS = 500;
  const BOOTSTRAP_STABILITY_DEADLINE_MS = 300_000;
  const BOOTSTRAP_STABILITY_DELAY_MS = 1_000;
  const BOOTSTRAP_PROBE_TIMEOUT_MS = 15_000;
  // After this many failed probes the boot console says the computer is not
  // answering. The browser never restarts it: vmctl restarts a guest that
  // stays unreachable by itself (docs/vmctl-360-review-2026-10-10.md Phase 0
  // step 2; owner ruling in
  // docs/archive/problems/owner-computer-stranded-after-vmctl-restart-2026-10-10.md).
  const BOOTSTRAP_NOT_ANSWERING_AFTER_ATTEMPT = 3;
  const MAX_BOOT_LINES = 9;
  let bootPromptPlaceholder = 'Booting user computer...';
  let bootLines = [];
  let bootLineCounter = 0;
  let bootStartedAt = 0;
  let bootstrapNotAnsweringNoted = false;
  let restoreRecovery = null;
  let restoreRecoveryWindows = [];
  let restoreRecoveryActiveId = '';
  let restoreRecoverySaving = false;
  let restoreRecoveryStatus = '';
  let desktopOverviewOpen = false;
  let overviewViewportWidth = 1280;
  let overviewViewportHeight = 800;
  let overviewPromptSurfaceSize = 64;
  // The desktop's own box (.desktop-area): on the public landing it is the
  // framed block, not the viewport. Windows are measured against it.
  let desktopAreaEl = null;
  let desktopAreaObserver = null;
  let seededPublicGeometry = null;

  const RESTORE_RECOVERY_COMPACT_BREAKPOINT = 768;
  const RESTORE_RECOVERY_WINDOW_LIMIT = 12;
  const RESTORE_RECOVERY_HEAVY_WINDOW_LIMIT = 8;
  const OVERVIEW_STAGE_TOP_MOBILE = 76;
  const OVERVIEW_STAGE_TOP_DESKTOP = 96;
  const OVERVIEW_STAGE_BOTTOM_RAIL_MOBILE = 190;
  const OVERVIEW_STAGE_BOTTOM_RAIL_DESKTOP = 196;
  $: desktopReady = bootstrapStable && stateLoaded;
  $: promptPlaceholder = desktopReady ? '' : bootPromptPlaceholder;
  $: promptSurfacePlacement = theme?.layout?.promptSurfacePlacement === 'top' ? 'top' : 'bottom';
  $: if (mounted && authenticated !== lastAuthenticated) {
    const wasAuthenticated = lastAuthenticated === true;
    lastAuthenticated = authenticated;
    if (authenticated) {
      startAuthenticatedDesktop();
      void refreshInstalledPackages();
      void loadProviderSelections();
    } else {
      if (wasAuthenticated) {
        // Capture outgoing local state+base synchronously BEFORE the preview
        // windows replace them, send captured state directly, then clear the
        // outgoing owner's paired base.
        flushOutgoingDesktopForSignOut();
      }
      enterPublicDesktop();
    }
  }
  $: if (
    mounted &&
    authenticated &&
    desktopReady &&
    promptReplay?.id &&
    promptReplay.id !== lastPromptReplayId
  ) {
    lastPromptReplayId = promptReplay.id;
    promptSubmitter.send(promptReplay.text, {
      focus: promptReplay.focus || null,
      windowId: promptReplay.windowId || '',
      aim: promptReplay.aim || null,
    });
  }
  $: if (mounted && desktopReady && publicRoutePath && publicRoutePath !== lastOpenedPublicRoutePath) {
    lastOpenedPublicRoutePath = publicRoutePath;
    const routed = links.resolveRoute(publicRoutePath);
    if (routed) openAutomatically(routed.appId, routed.appContext, () => openRoutedApp(routed.appId, routed.appContext));
  }
  $: if (
    mounted &&
    authenticated &&
    desktopReady &&
    appReplay?.id &&
    appReplay.id !== lastAppReplayId
  ) {
    lastAppReplayId = appReplay.id;
    openAutomatically(appReplay.appId, appReplay.appContext || {}, () => openApp(appReplay.appId, appReplay.appName, appReplay.icon, appReplay.appContext || {}));
  }
  $: overviewPreviewDecisions = desktopOverviewOpen
    ? createOverviewPreviewDecisions($windows.map((w) => ({ ...w, crashHeld: crashHoldFor(w, $crashHeldMap, $crashReopened) })), $activeWindowId, {
        viewportWidth: overviewViewportWidth,
      })
    : {};

  // ---- Desktop state persistence ----

  function closeLiveChannel() {
    wsClosedByLogout = true;
    if (ws) {
      ws.close();
      ws = null;
    }
    wsReconnectAttempt = 0;
    wsReconnecting = false;
    liveStatus.set('disconnected');
  }

  function clearBoundPendingAndPairedState() {
    // Option 1: no durable pending records; only the paired base/owner and
    // in-memory layout flags reset on account change/sign-out.
    forgetDesktopState();
    boundOwnerId = '';
    desktopLocalDirty = false;
    bootRestoreCompleted = false;
    bootRestoreInFlight = false;
    bootRestoreRunId += 1;
    layoutSaveEpoch += 1;
    layoutConflict = false;
    layoutUnavailable = false;
    layoutUnconfirmed = false;
    layoutBootFailed = false;
    layoutDiscardConfirm = false;
    layoutNoticeKind = '';
    layoutNoticeMessage = '';
    allowUnload = false;
    bootLoadReady = false;
    bootFailureBaselineState = null;
    closeLayoutExitChoice();
    layoutSessionEpoch += 1;
    layoutSwitchPreparing = false;
    layoutSwitchPrepareId += 1;
    layoutSwitchActivePrepareId = 0;
    remoteLayoutEventDuringSave = false;
    remoteLayoutEventDuringFence = false;
    logoutRunPromise = null;
    layoutSaveSlot.clear();
  }

  function enterPublicDesktop() {
    // Every signed-out entry drops the previous owner's installed apps: the
    // sign-out transition, and a signed-out mount after a sign-out that
    // happened while Desktop was unmounted (S12 review round 2).
    clearBoundPendingAndPairedState();
    clearInstalledPackages();
    void clearProviderSelections();
    closeLiveChannel();
    // Signed out: nothing is mounting any more, so the markers are settled and the guard starts over at the next sign-in.
    resetCrashGuardState({ settle: true });
    bootstrapData = null;
    bootstrapError = '';
    bootstrapStable = true;
    stateLoaded = true;
    desktopReady = true;
    bootLines = [];
    bootPromptPlaceholder = 'Booting user computer...';
    promptPlaceholder = '';
    promptStatus = '';
    authenticatedStartupRunning = false;
    restoreRecovery = null;
    restoreRecoveryWindows = [];
    restoreRecoveryActiveId = '';
    restoreRecoveryStatus = '';
    if (saveTimer) {
      clearTimeout(saveTimer);
      saveTimer = null;
    }
    if (publicRoutePath) {
      setWindows([], '');
    } else {
      seedPublicPreviewWindows();
    }
    setIconPositions(getDefaultIconPositions());
  }

  function readDesktopBox() {
    return measureDesktopBox(desktopAreaEl, {
      width: typeof window !== 'undefined' ? window.innerWidth : 1280,
      height: typeof window !== 'undefined' ? window.innerHeight : 800,
    });
  }

  // The seeded public window: sized to the desktop's own measured box, real
  // prompt dock rect (including bottom gap / safe-area inset) and safe-area
  // insets, never wider or taller than the free area it lives in.
  function largePublicWindowGeometry() {
    const metrics = getViewportMetrics();
    const { viewportWidth, viewportHeight, promptSurfaceOffsets, freeArea } = metrics;
    const insets = {
      top: Math.max(0, freeArea.y - (promptSurfaceOffsets.top || 0)),
      left: Math.max(0, freeArea.x),
      right: Math.max(0, viewportWidth - freeArea.x - freeArea.width),
    };
    return publicWindowGeometry({
      width: viewportWidth,
      height: viewportHeight,
      promptTop: promptSurfaceOffsets.top,
      promptBottom: promptSurfaceOffsets.bottom,
      insets,
    });
  }

  // The container may mount, resize or gain its prompt dock after the seed
  // (the landing frame, a rotated phone). An untouched public window is refit
  // to the new seeded geometry; a manually moved/resized window keeps its
  // user position unless it overlaps the prompt dock, exceeds the free area,
  // or loses its reachable titlebar, in which case it is clamped inside the
  // free area without discarding the user's placement.
  function refitPublicPreviewWindow() {
    if (authenticated || !mounted) return;
    const win = $windows.find((w) => w.windowId.startsWith('public-preview-') && w.mode === 'normal');
    if (!win) return;
    const prev = seededPublicGeometry;
    const untouched =
      prev && win.x === prev.x && win.y === prev.y && win.width === prev.width && win.height === prev.height;
    if (untouched) {
      const next = largePublicWindowGeometry();
      seededPublicGeometry = next;
      if (win.x === next.x && win.y === next.y && win.width === next.width && win.height === next.height) return;
      resizeWindow(win.windowId, next.x, next.y, next.width, next.height);
      return;
    }
    const { freeArea } = getViewportMetrics();
    const titleReachable = 40;
    const overlapsDock = win.y + win.height > freeArea.y + freeArea.height || win.y < freeArea.y;
    const tooLarge = win.width > freeArea.width || win.height > freeArea.height;
    const unreachable =
      win.x + titleReachable > freeArea.x + freeArea.width ||
      win.x + win.width < freeArea.x + titleReachable;
    if (!overlapsDock && !tooLarge && !unreachable) return;
    const clamped = fitRectInside(win, freeArea);
    if (win.x === clamped.x && win.y === clamped.y && win.width === clamped.width && win.height === clamped.height) return;
    resizeWindow(win.windowId, clamped.x, clamped.y, clamped.width, clamped.height);
  }

  // The logged-out home opens Autopaper: the front list of living stories.
  // A story opens from it as a read-only published Texture window.
  function seedPublicPreviewWindows() {
    // The home window is a data rule (services/links.ts: a link launch with
    // home: true), not a name in this file.
    const home = links.homeIntent();
    if (!home) return;
    const geometry = largePublicWindowGeometry();
    seededPublicGeometry = geometry;
    const windowId = `public-preview-${home.appId}`;
    setWindows(
      [
        {
          windowId,
          appId: home.appId,
          title: home.appName,
          icon: getAppIcon(home.appId),
          x: geometry.x,
          y: geometry.y,
          width: geometry.width,
          height: geometry.height,
          mode: 'normal',
          zIndex: 1,
          restoredGeometry: null,
          appContext: home.appContext,
        },
      ],
      windowId,
    );
  }

  async function startAuthenticatedDesktop() {
    if (authenticatedStartupRunning) return;
    authenticatedStartupRunning = true;
    bootstrapStable = false;
    stateLoaded = false;
    desktopReady = false;
    bootRestoreCompleted = false;
    bootRestoreInFlight = false;
    bootRestoreRunId += 1;
    bootLoadReady = false;
    bootFailureBaselineState = null;
    layoutSaveEpoch += 1;
    layoutSaveSlot.clear();
    layoutConflict = false;
    layoutUnavailable = false;
    layoutUnconfirmed = false;
    layoutBootFailed = false;
    layoutDiscardConfirm = false;
    layoutNoticeKind = '';
    layoutNoticeMessage = '';
    allowUnload = false;
    closeLayoutExitChoice();
    layoutSessionEpoch += 1;
    layoutSwitchPreparing = false;
    layoutSwitchPrepareId += 1;
    layoutSwitchActivePrepareId = 0;
    remoteLayoutEventDuringSave = false;
    remoteLayoutEventDuringFence = false;
    logoutRunPromise = null;
    bootLines = [];
    bootStartedAt = Date.now();
    bootPromptPlaceholder = 'Booting user computer...';
    bootstrapError = '';
    promptStatus = '';
    wsClosedByLogout = false;
    restoreRecovery = null;
    restoreRecoveryWindows = [];
    restoreRecoveryActiveId = '';
    restoreRecoveryStatus = '';
    liveStatus.set('connecting');
    appendBootLine('Powering user computer');

    try {
      const stable = await stabilizeBootstrap();
      if (!authenticated) return;
      if (!stable) {
        appendBootLine('Desktop route did not become ready in time', 'error');
        liveStatus.set('error');
        return;
      }
      if (await handoffToComputerSurfaceIfStale()) return;
      bootLoadReady = true;
      appendBootLine('Opening live channel');
      connectLiveChannel();
      appendBootLine('Restoring desktop state');
      await loadDesktopState();
      desktopReady = bootstrapStable && stateLoaded;
      if (desktopReady) {
        promptStatus = '';
      }
    } catch (err) {
      if (err instanceof AuthRequiredError) {
        dispatch('authexpired');
        return;
      }
      bootstrapError = 'Bootstrap request failed';
      appendBootLine('Bootstrap request failed', 'error');
      liveStatus.set('error');
    } finally {
      authenticatedStartupRunning = false;
    }
  }

  let boundOwnerId = '';
  let desktopLocalDirty = false;
  let bootRestoreCompleted = false;
  let bootRestoreInFlight = false;
  let bootRestoreRunId = 0;
  let layoutNoticeKind = '';
  let layoutNoticeMessage = '';
  let layoutConflict = false;
  let layoutUnavailable = false;
  let layoutUnconfirmed = false;
  let layoutBootFailed = false;
  let layoutDiscardConfirm = false;
  let allowUnload = false;
  let layoutSaveEpoch = 0;
  const layoutSaveSlot = createLayoutSaveSlot();
  let layoutSessionEpoch = 0;
  let layoutSwitchPreparing = false;
  let layoutSwitchPrepareId = 0;
  let layoutSwitchActivePrepareId = 0;
  let remoteLayoutEventDuringSave = false;
  let remoteLayoutEventDuringFence = false;
  let logoutRunPromise = null;
  let bootLoadReady = false;
  let bootFailureBaselineState = null;
  function currentUserIdValue() {
    return typeof currentUser?.id === 'string' ? currentUser.id : '';
  }
  function currentUserMatchesBound() {
    return boundOwnerId !== '' && currentUserIdValue() === boundOwnerId;
  }
  function fetchedRemoteOwnerMatches(remoteState) {
    return remoteOwnerMatches({
      remoteOwnerId: typeof remoteState?.owner_id === 'string' ? remoteState.owner_id : '',
      boundOwnerId,
      currentUserId: currentUserIdValue(),
    });
  }

  function applyPersistedDesktopState(fn) {
    applyingPersistedDesktopState = true;
    try {
      fn();
    } finally {
      applyingPersistedDesktopState = false;
    }
  }

  function desktopLiveEventAffectsSharedState(message) {
    const kind = liveEventKind(message);
    return kind === 'desktop.app_instances.updated' ||
      kind === 'desktop.window_placement.updated' ||
      kind === 'desktop.driver_lease.updated';
  }

  function desktopLiveEventAffectsLayout(message) {
    const kind = liveEventKind(message);
    return kind === 'desktop.app_instances.updated' ||
      kind === 'desktop.window_placement.updated';
  }

  function currentActiveWindowIdSnapshot() {
    let current = '';
    activeWindowId.subscribe((id) => { current = id || ''; })();
    return current;
  }

  function hasValidPairedBase() {
    const base = desktopStateSnapshot();
    return !!base && validRevisionToken(base.revision) !== '';
  }

  function layoutWritesEnabled() {
    return hasValidPairedBase() && !layoutUnavailable;
  }

  function setLayoutNotice(kind, message) {
    layoutNoticeKind = kind;
    layoutNoticeMessage = message;
  }

  function clearLayoutNotice() {
    layoutNoticeKind = '';
    layoutNoticeMessage = '';
    layoutDiscardConfirm = false;
    // Deliberately never touches the exit choice state.
  }

  function layoutFenceBlocked() {
    return layoutSwitchPreparing;
  }

  function openLayoutExitChoice(kind, message) {
    const label = kind === 'account-switch-confirm'
      ? 'Switch account with unsaved desktop layout changes'
      : 'Sign out with unsaved desktop layout changes';
    return openModal(LayoutExitChoice, { kind, message }, { label })
      .then((result) => result === 'discard');
  }

  function closeLayoutExitChoice() {
    closeModalFor(LayoutExitChoice, undefined);
  }

  function applyRemoteLayoutDirect(remoteState) {
    const ui = mergedWindowsToUi(fromServerState(remoteState), windowsSnapshot(), getAppIcon);
    applyPersistedDesktopState(() => {
      setWindows(ui.windows, ui.activeWindowId);
      adoptDesktopState(remoteState, remoteState.revision);
    });
  }

  function remoteLiveGuard() {
    return !layoutFenceBlocked() && canApplyCleanLiveRemote({
      bootRestoreCompleted,
      dirty: desktopLocalDirty,
      inFlight: layoutSaveSlot.inFlight(),
      conflict: layoutConflict,
      restoreRecovery,
      restoreRecoverySaving,
      ownerMatches: true,
    });
  }

  const remoteLayoutRefresh = createTrailingSingleFlight({
    run: async () => {
      if (!remoteLiveGuard()) return null;
      const startedRevision = validRevisionToken(desktopStateSnapshot()?.revision);
      try {
        const state = await fetchDesktopState();
        return { state, startedRevision };
      } catch (err) {
        return { __liveError: err, startedRevision };
      }
    },
    apply: (result) => {
      if (!result) return;
      if (result.__liveError) {
        if (result.__liveError instanceof AuthRequiredError) dispatch('authexpired');
        return;
      }
      const state = result.state;
      if (!remoteLiveGuard()) return;
      if (!state?.windows || !fetchedRemoteOwnerMatches(state)) return;
      const currentRevision = validRevisionToken(desktopStateSnapshot()?.revision);
      if (!shouldApplyLiveRemoteBase({ startedRevision: result.startedRevision, currentRevision })) {
        // Base changed while GET was in flight (e.g. accepted PUT): never apply stale state;
        // request one trailing refetch against the current base.
        if (validRevisionToken(result.startedRevision) !== '' && currentRevision !== '') {
          void remoteLayoutRefresh.trigger();
        }
        return;
      }
      const revision = validRevisionToken(state.revision);
      if (revision === '') {
        applyRemoteLayoutDirect(state);
        layoutUnavailable = true;
        setLayoutNotice('unavailable', 'Desktop saving is unavailable because the server did not return a revision. Reload or update required.');
        return;
      }
      applyRemoteLayoutDirect(state);
    },
  });

  function mergeRemoteDesktopSharedState() {
    return remoteLayoutRefresh.trigger();
  }

  function windowUiFromServer(raw) {
    return {
      windowId: raw.window_id,
      appId: raw.app_id,
      title: raw.title,
      icon: getAppIcon(raw.app_id),
      x: raw.geometry?.x ?? 100,
      y: raw.geometry?.y ?? 100,
      width: raw.geometry?.width ?? 600,
      height: raw.geometry?.height ?? 400,
      mode: raw.mode ?? 'normal',
      zIndex: raw.z_index ?? 1,
      restoredGeometry: raw.restored_geometry
        ? { x: raw.restored_geometry.x, y: raw.restored_geometry.y, width: raw.restored_geometry.width, height: raw.restored_geometry.height }
        : null,
      appContext: raw.app_context ?? {},
    };
  }

  // Boot-restore-only window application: honours crash report/holds, lazy
  // hydration, suspend, and restore recovery. No pending merge engine.
  function applyDesktopServerState(state) {
    const rawWindows = Array.isArray(state.windows) ? state.windows : [];
    const rawActive = typeof state.active_window_id === 'string' ? state.active_window_id : '';
    let recoveryTriggered = false;
    applyPersistedDesktopState(() => {
      if (state.icon_positions && Object.keys(state.icon_positions).length > 0) {
        setIconPositions(state.icon_positions);
      }
      if (rawWindows.length > 0) {
        const restoredWindowsRaw = rawWindows.map(windowUiFromServer);
        const crashReport = takeCrashReport(restoredWindowsRaw);
        const hydrationActiveId = rawActive || pickTopRestoredWindow(restoredWindowsRaw, '')?.windowId || '';
        const lazyHydration = shouldLazyHydrateRestoredWindows(restoredWindowsRaw);
        const restoredWindows = restoredWindowsRaw.map((win) => ({
          ...win,
          restoreSuspended: shouldSuspendRestoredWindow(win, hydrationActiveId, lazyHydration),
        }));
        const recovery = shouldEnterRestoreRecovery(restoredWindows, rawActive, crashReport.suspected);
        if (recovery) {
          recoveryTriggered = true;
          restoreRecovery = recovery;
          restoreRecoveryWindows = restoredWindows;
          restoreRecoveryActiveId = rawActive;
          restoreRecoveryStatus = '';
          setWindows([], '');
        } else {
          restoreRecovery = null;
          restoreRecoveryWindows = [];
          restoreRecoveryActiveId = '';
          restoreRecoveryStatus = '';
          setWindows(restoredWindows, rawActive);
        }
      } else {
        takeCrashReport([]);
        restoreRecovery = null;
        restoreRecoveryWindows = [];
        restoreRecoveryActiveId = '';
        restoreRecoveryStatus = '';
        setWindows([], '');
      }
      adoptDesktopState(state, state.revision);
    });
    return { recoveryTriggered };
  }

  function flushOutgoingDesktopForSignOut() {
    const owner = boundOwnerId;
    const base = desktopStateSnapshot();
    const local = readDesktopStateForSave();
    // App clears currentUser before Desktop sees authenticated=false; the bound
    // owner was verified when the paired base was adopted and remote owner was
    // checked on load/apply, so sign-out relies on boundOwnerId !== ''.
    const canSend = owner !== '' && !layoutSaveSlot.inFlight() && canSendOutgoingDriverSave({
      stateLoaded,
      restoreRecovery,
      restoreRecoverySaving,
      driving: isDrivingSession(),
      dirty: desktopLocalDirty,
      base,
      local,
      conflict: layoutConflict,
      unavailable: layoutUnavailable,
      allowUnload,
    });
    layoutSaveEpoch += 1;
    forgetDesktopState();
    boundOwnerId = '';
    desktopLocalDirty = false;
    layoutConflict = false;
    layoutUnavailable = false;
    layoutUnconfirmed = false;
    layoutBootFailed = false;
    layoutDiscardConfirm = false;
    clearLayoutNotice();
    if (!canSend) return Promise.resolve();
    // Captured outgoing state is sent directly (not read from preview windows later).
    return saveDesktopState(local, { keepalive: true, driver: true, expectedRevision: base.revision })
      .catch(() => undefined);
  }

  function beginLayoutSwitchPrepare() {
    layoutSwitchPrepareId += 1;
    layoutSwitchActivePrepareId = layoutSwitchPrepareId;
    layoutSwitchPreparing = true;
    allowUnload = true;
    remoteLayoutEventDuringFence = false;
    return layoutSwitchPrepareId;
  }

  function cancelLayoutSwitchPrepare(id, { discardRequested = false } = {}) {
    if (id === 0 || layoutSwitchActivePrepareId !== id) return;
    layoutSwitchActivePrepareId = 0;
    layoutSwitchPreparing = false;
    allowUnload = false;
    const hadRemoteEvent = remoteLayoutEventDuringFence;
    remoteLayoutEventDuringFence = false;
    if (discardRequested && desktopLocalDirty) {
      // Confirmed discard happens only on successful exit; a failed switch keeps
      // the dirty layout visibly unsaved with no automatic PUT. Keep an existing
      // conflict/unavailable notice rather than overwriting the real block.
      if (layoutConflict || layoutUnavailable) return;
      layoutUnconfirmed = true;
      setLayoutNotice('unconfirmed', 'Account switch failed after discard. Unsaved desktop layout changes remain in this tab; retry or reload saved layout.');
      return;
    }
    const action = decideSwitchCancelReconcile({
      dirty: desktopLocalDirty,
      conflict: layoutConflict,
      unavailable: layoutUnavailable,
      unconfirmed: layoutUnconfirmed,
      inFlight: layoutSaveSlot.inFlight(),
      remoteEvent: hadRemoteEvent,
    });
    if (action === 'conflict') {
      layoutConflict = true;
      setLayoutNotice('conflict', 'Newer desktop changes arrived while this tab had unsaved layout changes. Reload saved layout to discard local changes.');
    } else if (action === 'refetch') {
      void mergeRemoteDesktopSharedState();
    } else if (action === 'schedule') {
      scheduleSave();
    }
  }

  function markCapturedOutgoingFailure(epoch, base) {
    if (!shouldMarkCapturedOutgoingFailure({
      epochMatches: epoch === layoutSaveEpoch,
      authenticated,
      boundOwnerId,
      currentUserId: currentUserIdValue(),
      dirty: desktopLocalDirty,
      baseUnchanged: samePairedBase(base, desktopStateSnapshot()),
    })) return;
    layoutUnconfirmed = true;
    setLayoutNotice('unconfirmed', 'Could not confirm whether the saved desktop layout was updated. Your layout stays in this tab; retry or reload saved layout.');
    if (!layoutSwitchPreparing && !layoutConflict && !layoutUnavailable) scheduleSave();
  }

  function handleCapturedOutgoingError(epoch, base, err) {
    if (epoch !== layoutSaveEpoch) return;
    if (!samePairedBase(base, desktopStateSnapshot())) return;
    if (err instanceof AuthRequiredError) {
      dispatch('authexpired');
      return;
    }
    const kindErr = classifySaveError(err);
    if (kindErr === 'auth') {
      dispatch('authexpired');
      return;
    }
    if (kindErr === 'conflict') {
      layoutConflict = true;
      layoutUnconfirmed = false;
      setLayoutNotice('conflict', 'Saved desktop layout changed on another device. Your layout stays in this tab; reload saved layout to discard local changes.');
      return;
    }
    if (kindErr === 'refused') {
      layoutUnavailable = true;
      setLayoutNotice('unavailable', 'Desktop saving is unavailable. Update or reload required.');
      return;
    }
    markCapturedOutgoingFailure(epoch, base);
  }

  function sendCapturedOutgoingLayoutBestEffort() {
    const base = desktopStateSnapshot();
    const revision = validRevisionToken(base?.revision);
    const local = readDesktopStateForSave();
    if (!base || revision === '' || layoutSaveSlot.inFlight()) return Promise.resolve(false);
    if (!canSendOutgoingDriverSave({
      stateLoaded,
      restoreRecovery,
      restoreRecoverySaving,
      driving: isDrivingSession(),
      dirty: desktopLocalDirty,
      base,
      local,
      conflict: layoutConflict,
      unavailable: layoutUnavailable,
      allowUnload: false,
    })) return Promise.resolve(false);
    const epoch = layoutSaveEpoch;
    const requestPromise = saveDesktopState(local, { keepalive: true, driver: true, expectedRevision: revision });
    const entry = layoutSaveSlot.begin({ kind: 'outgoing', base, state: local, promise: requestPromise });
    if (!entry) return Promise.resolve(false);
    return requestPromise.then((reply) => {
      if (epoch !== layoutSaveEpoch) return false;
      const accepted = acceptedSaveAdoption({
        capturedBase: base,
        currentBase: desktopStateSnapshot(),
        driver: true,
        expectedRevision: revision,
        reply,
      });
      if (!accepted) {
        markCapturedOutgoingFailure(epoch, base);
        return false;
      }
      applyPersistedDesktopState(() => { adoptDesktopState(local, accepted); });
      layoutUnconfirmed = false;
      if (shouldClearDirtyAfterAck({ sentState: local, currentState: readDesktopStateForSave() })) {
        desktopLocalDirty = false;
        if (!layoutConflict && !layoutUnavailable) clearLayoutNotice();
      } else if (!layoutSwitchPreparing && !layoutConflict && !layoutUnavailable) {
        scheduleSave();
      }
      return true;
    }).catch((err) => {
      handleCapturedOutgoingError(epoch, base, err);
      return false;
    });
  }

  function handleRemoteDesktopStateUpdate(message = {}) {
    const payload = liveEventPayload(message);
    observeRemoteDriverSession(payload.source_session_id || '');
    // Account-switch preparation fence: observe only, never apply/replace/conflict.
    if (layoutFenceBlocked()) {
      if (desktopLiveEventAffectsLayout(message)) remoteLayoutEventDuringFence = true;
      return;
    }
    // Driver-lease events only observe the remote driver session; they are not
    // layout changes and must not mark a dirty tab as conflicted or fetch.
    if (!desktopLiveEventAffectsLayout(message)) return;
    if (restoreRecovery || restoreRecoverySaving) return;
    if (!bootRestoreCompleted) {
      // Failed/owner-mismatched boot: retry the boot restore path (crash guard
      // and restore recovery included) on the next live event.
      void retryBootRestore();
      return;
    }
    if (layoutSaveSlot.inFlight()) {
      // Remember a remote layout event during our own save; accepted reply
      // reconciles with a clean refetch or honest conflict if S2 is dirty.
      remoteLayoutEventDuringSave = true;
      return;
    }
    if (desktopLocalDirty || layoutConflict) {
      // Dirty/conflict: never overwrite or merge; surface the conflict notice.
      layoutConflict = true;
      setLayoutNotice('conflict', 'Newer desktop changes arrived while this tab has unsaved layout changes. Reload saved layout to discard local changes.');
      return;
    }
    // Clean + boot complete: fetch and apply remote directly in place.
    void mergeRemoteDesktopSharedState();
  }

  function retryBootRestore() {
    if (layoutFenceBlocked()) return Promise.resolve(false);
    const action = retryBootAction({
      authenticated,
      authenticatedStartupRunning,
      bootRestoreInFlight,
      bootRestoreCompleted,
      bootLoadReady,
      restoreRecovery,
      restoreRecoverySaving,
    });
    if (action === 'ignore') return Promise.resolve(false);
    if (action === 'start') {
      void startAuthenticatedDesktop();
      return Promise.resolve(false);
    }
    const run = loadDesktopState().catch(() => false);
    return run;
  }

  async function loadDesktopState() {
    if (!authenticated) {
      stateLoaded = true;
      desktopReady = bootstrapStable && stateLoaded;
      allowUnload = false;
      return false;
    }
    if (bootRestoreInFlight) return false;
    const runId = ++bootRestoreRunId;
    bootRestoreInFlight = true;
    boundOwnerId = currentUserIdValue();
    bootRestoreCompleted = false;
    let appliedRemote = false;
    try {
      // Armed before anything is fetched or mounted, and independent of the fetch.
      await armCrashGuard();
      if (bootRestoreRunId !== runId) return false;
      let state = null;
      try {
        state = await fetchDesktopState();
      } catch (err) {
        if (bootRestoreRunId !== runId) return false;
        if (err instanceof AuthRequiredError) {
          dispatch('authexpired');
          return false;
        }
      }
      if (bootRestoreRunId !== runId) return false;
      const ownerMatches = !!state && fetchedRemoteOwnerMatches(state);
      if (state && ownerMatches) {
        const revision = validRevisionToken(state.revision);
        const localDirty = desktopLocalDirty;
        if (revision === '') {
          // Missing revision: read-only if clean; local dirty stays visible; writes disabled.
          layoutUnavailable = true;
          layoutConflict = false;
          layoutUnconfirmed = false;
          layoutBootFailed = false;
          setLayoutNotice('unavailable', 'Desktop saving is unavailable because the server did not return a revision. Reload or update required.');
          if (!localDirty) {
            applyDesktopServerState(state);
            desktopLocalDirty = false;
          } else {
            applyPersistedDesktopState(() => { adoptDesktopState(state, ''); });
          }
          bootRestoreCompleted = true;
          appliedRemote = true;
          bootFailureBaselineState = null;
        } else if (localDirty) {
          // Local layout edits made while boot was unverified: keep local UI visible,
          // adopt remote base/revision for server authority, block writes, explicit discard/reload.
          applyPersistedDesktopState(() => { adoptDesktopState(state, revision); });
          layoutConflict = true;
          layoutUnavailable = false;
          layoutUnconfirmed = false;
          layoutBootFailed = false;
          setLayoutNotice('conflict', 'Saved desktop layout was loaded, but this tab has unsaved layout changes. Reload saved layout to discard them.');
          bootRestoreCompleted = true;
          appliedRemote = true;
          bootFailureBaselineState = null;
        } else {
          applyDesktopServerState(state);
          desktopLocalDirty = false;
          layoutConflict = false;
          layoutUnavailable = false;
          layoutUnconfirmed = false;
          layoutBootFailed = false;
          clearLayoutNotice();
          bootRestoreCompleted = true;
          appliedRemote = true;
          bootFailureBaselineState = null;
        }
      } else {
        forgetDesktopState();
        layoutBootFailed = true;
        layoutConflict = false;
        layoutUnconfirmed = false;
        setLayoutNotice('boot-failed', desktopLocalDirty
          ? 'Could not load saved desktop layout. Unsaved layout changes stay in this tab only; retry or reload saved layout.'
          : 'Could not load saved desktop layout. Retry.');
        bootFailureBaselineState = readDesktopStateForSave();
      }
      // A fetch that failed (or gave nothing) leaves the server's list unknown:
      // every dead marker still becomes a hold, by window id, and nothing is pruned.
      if (crashGuard && !crashRestoreTaken) {
        crashGuard.takeDeaths(null, crashLiveTabs);
        refreshCrashHeld();
      }
      // Whatever the fetch did, the markers have been judged: app bodies may mount.
      crashGateOpen = true;
      stateLoaded = true;
      desktopReady = bootstrapStable && stateLoaded;
      return appliedRemote;
    } finally {
      if (bootRestoreRunId === runId) {
        bootRestoreInFlight = false;
        if (!layoutFenceBlocked()) allowUnload = false;
      }
    }
  }

  function visibleRestoredWindows(restoredWindows) {
    return (restoredWindows || []).filter((win) =>
      win.mode !== 'closed' && win.mode !== 'hidden' && win.mode !== 'minimized'
    );
  }

  function shouldLazyHydrateRestoredWindows(restoredWindows) {
    const visibleWindows = visibleRestoredWindows(restoredWindows);
    const heavyWindows = visibleWindows.filter((win) => isHeavyAppId(win.appId));
    return visibleWindows.length > RESTORE_RECOVERY_WINDOW_LIMIT ||
      heavyWindows.length >= RESTORE_RECOVERY_HEAVY_WINDOW_LIMIT;
  }

  function shouldSuspendRestoredWindow(win, activeId, lazyHydration) {
    if (!lazyHydration || !win || !isHeavyAppId(win.appId)) return false;
    if (win.windowId === activeId) return false;
    return win.mode !== 'closed' && win.mode !== 'hidden' && win.mode !== 'minimized';
  }

  function isWindowAppBodySuspended(win) {
    return Boolean(currentCrashHold(win)) || Boolean(win?.restoreSuspended && isHeavyAppId(win.appId));
  }

  // ---- Crash guard (lib/crash-guard.js; docs/problems/desktop-restore-reopens-
  // the-window-that-crashed-the-page-crash-loop-2026-11-16.md). The page cannot
  // see its own death, so a window is written pending before its body mounts
  // and proven after a quiet period; a window still pending at the next load
  // comes back held. Per device, per page nonce, per user; inert without
  // storage. No app body mounts (restore, route, replay, remote merge, launch)
  // until the guard is armed and the first restore has judged the markers
  // (crashGateOpen), even when the state fetch fails. ----
  const crashPageId = (() => {
    try {
      if (typeof crypto !== 'undefined' && crypto.randomUUID) return crypto.randomUUID();
    } catch (_err) { /* fall through */ }
    return Math.random().toString(36).slice(2) + Date.now().toString(36);
  })();
  let crashGuard = null;
  let crashGuardKey = '';
  let crashBoot = null;
  let crashArming = null;
  let crashGateOpen = false;
  let crashRestoreTaken = false;
  let crashMarked = new Set();
  const crashClock = { current: null };
  let crashTickAt = 0;
  let crashVisibleMs = 0;
  let crashBootStable = false;
  let crashTicker = null;
  let removeStepSink = null;
  let crashAutoHold = false;
  const crashAutoKeyById = new Map();
  let crashSteps = {};
  let crashLiveTabs = new Set();

  function resetCrashGuardState({ settle = false } = {}) {
    if (settle && crashGuard) {
      for (const id of crashMarked) crashGuard.settle(id, { autoKey: crashAutoKeyById.get(id) || '' });
      crashGuard.leave();
    }
    crashAutoKeyById.clear();
    removeStepSink?.();
    removeStepSink = null;
    crashGuard = null;
    crashGuardKey = '';
    crashBoot = null;
    crashArming = null;
    crashGateOpen = false;
    crashRestoreTaken = false;
    crashMarked = new Set();
    crashHeldMap.set({});
    crashReopened.set(new Set());
    crashClock.current = null;
    crashTickAt = 0;
    crashVisibleMs = 0;
    crashBootStable = false;
    crashSteps = {};
    crashAutoHold = false;
    crashLiveTabs = new Set();
  }

  function ensureCrashGuard() {
    if (typeof window === 'undefined') return null;
    const key = scopedKey('choir.crashGuard.v1');
    if (crashGuard && crashGuardKey === key) return crashGuard;
    if (crashGuard) resetCrashGuardState();
    let storage = null;
    try { storage = window.localStorage; } catch (_err) { storage = null; }
    crashGuardKey = key;
    crashGuard = createCrashGuard({ storage, key, pageId: crashPageId, userAgent: (typeof navigator !== 'undefined' && navigator.userAgent) || '' });
    crashClock.current = createProofClock({ guard: crashGuard });
    return crashGuard;
  }

  // Arm: judge which other pages are alive (Web Locks), then
  // announce this one and begin its boot. Async and idempotent; nothing mounts
  // before loadDesktopState has awaited it. This page's own markers are never
  // dead to itself (nonce), so arming early cannot make it hold its own windows.
  function armCrashGuard() {
    if (crashArming) return crashArming;
    crashArming = (async () => {
      const guard = ensureCrashGuard();
      if (!guard) return;
      const locks = typeof navigator !== 'undefined' ? navigator.locks : null;
      try {
        crashLiveTabs = await withTimeout(readLiveTabs({ locks }), LIVENESS_TIMEOUT_MS, new Set());
      } catch (_err) {
        crashLiveTabs = new Set();
      }
      startPresence({ locks, pageId: crashPageId });
      removeStepSink = setWindowStepSink((windowId, text, opts = {}) => {
        if (!crashGuard || !crashGateOpen) return;
        const win = windowsSnapshot().find((w) => w.windowId === windowId);
        if (!win || currentCrashHold(win)) return;
        crashGuard.step(windowId, text, { background: Boolean(opts.background), done: Boolean(opts.done), win, autoKey: win.crashAutoKey || '' });
        if (!opts.background) crashMarked.add(windowId);
        crashClock.current?.noteStep(windowId, opts);
      });
      crashBoot = guard.beginBoot(crashLiveTabs);
      refreshCrashHeld();
      // The last boot of this device died: what this load opens by itself is resumed work.
      crashAutoHold = Boolean(crashBoot.previousDead);
    })();
    return crashArming;
  }

  // At the page's first restore: which restored windows were opening when a
  // page last died, and did the last load die before anything was identified.
  function takeCrashReport(restoredRaw) {
    const guard = crashGuard;
    if (!guard || !crashBoot) return { held: {}, suspected: false };
    if (crashRestoreTaken) {
      // Not the first restore of this page: the holds are derived, nothing to carry.
      return { held: {}, suspected: false };
    }
    crashRestoreTaken = true;
    const ids = restoredRaw.map((win) => win.windowId);
    const fresh = guard.takeDeaths(ids, crashLiveTabs);
    // Holds are durable: every restored window in the device's held map is held, whatever the markers say.
    const held = guard.holds(ids); // prunes against this successfully fetched list only
    refreshCrashHeld();
    for (const id of Object.keys(held)) crashSteps[id] = guard.lastStep(id);
    for (const entry of guard.history().filter((h) => fresh[h.windowId] && h.at >= crashPageStartedAt)) {
      console.warn('[choir] the page stopped while a window was opening', entry);
    }
    const suspected = crashBoot.interrupted && Object.keys(held).length === 0;
    return { held, suspected };
  }
  const crashPageStartedAt = Date.now();

  // The guard's durable holds, mirrored for the reactive derivation of every
  // body mount (stores/crash-hold.js). Called wherever the guard's holds change.
  function refreshCrashHeld() {
    crashHeldMap.set(crashGuard ? crashGuard.readHeld() : {});
  }

  function syncCrashGuard(list, isAuthenticated, gateOpen, _held, _reopened) {
    if (!isAuthenticated || !gateOpen || !crashGuard) return;
    const mountedNow = new Set();
    for (const win of list || []) {
      if (win.mode === 'closed' || win.mode === 'hidden') continue;
      if (isWindowAppBodySuspended(win)) continue;
      mountedNow.add(win.windowId);
      if (!crashMarked.has(win.windowId)) {
        crashGuard.markPending(win, { autoKey: win.crashAutoKey || '' });
        crashMarked.add(win.windowId);
      }
    }
    const present = new Map((list || []).filter((win) => win.mode !== 'closed' && win.mode !== 'hidden').map((win) => [win.windowId, win]));
    for (const id of [...crashMarked]) {
      if (mountedNow.has(id)) continue;
      crashMarked.delete(id);
      // Present but not mounted (suspended, held): only the marker goes, never a hold.
      // Gone: closed, so the hold ends too.
      if (present.has(id)) crashGuard.unmark(id);
      else { crashGuard.settle(id, { autoKey: crashAutoKeyById.get(id) || '' }); crashAutoKeyById.delete(id); forgetCrashReopened(id); }
    }
    refreshCrashHeld();
  }
  $: syncCrashGuard($windows, authenticated, crashGateOpen, $crashHeldMap, $crashReopened);

  // An automatic open at load (a public route, an app replay) is resumed work
  // like a restore, but its window id is fresh each time, so a death cannot be
  // matched by id. When the previous boot of this device died, every automatic
  // open is opened held, until the user acts in this page.
  // The hold is durable and keyed by app and route/context (not window id): it
  // stays until the user Reopens and it proves, or Closes. A new automatic open
  // is held when its key is held, or while the page is still booting and the
  // previous boot died (and is then recorded in the held map).
  function autoOpenKey(appId, context) {
    const entries = Object.entries(context || {}).sort(([a], [b]) => (a < b ? -1 : 1));
    return `${normalizeAppId(appId)}|${JSON.stringify(entries).slice(0, 300)}`;
  }

  function openAutomatically(appId, context, open) {
    const before = new Set(windowsSnapshot().map((w) => w.windowId));
    open();
    if (!crashGuard) return;
    const key = autoOpenKey(appId, context);
    // What this open produced or brought forward: its new windows, and the
    // window it focused (a restored or merged window that matches: a route
    // already open, a singleton).
    const activeId = currentActiveWindowIdSnapshot();
    const wantedApp = normalizeAppId(appId);
    for (const win of windowsSnapshot()) {
      if (win.mode === 'closed' || win.mode === 'hidden') continue;
      const isNew = !before.has(win.windowId);
      if (!isNew && !(win.windowId === activeId && normalizeAppId(win.appId) === wantedApp)) continue;
      let count = crashGuard.autoHeld(key);
      if (!count && crashAutoHold && !crashBootStable) count = 1;
      if (count) crashGuard.holdAuto(key, { appId: win.appId, title: win.title, windowId: win.windowId });
      crashAutoKeyById.set(win.windowId, key);
      if (count) crashSteps[win.windowId] = crashGuard.lastStep('', key);
      setWindowCrashAutoKey(win.windowId, key);
    }
    refreshCrashHeld();
  }

  function settleCrashWindows(ids) {
    for (const id of ids) {
      crashMarked.delete(id);
      crashGuard?.settle(id, { autoKey: crashAutoKeyById.get(id) || '' });
      crashAutoKeyById.delete(id);
      forgetCrashReopened(id);
    }
    refreshCrashHeld();
  }

  function crashTick() {
    if (!crashGuard || !crashBoot || !crashGateOpen) return;
    const nowMs = Date.now();
    const dt = crashTickAt ? Math.min(nowMs - crashTickAt, 2000) : 0;
    crashTickAt = nowMs;
    const visible = typeof document === 'undefined' || document.visibilityState === 'visible';
    crashClock.current.advance([...crashMarked], dt, visible);
    if (visible && !crashBootStable) {
      crashVisibleMs += dt;
      if (crashVisibleMs >= QUIET_MS) {
        crashBootStable = true;
        crashGuard.bootStable();
      }
    }
  }

  function handleReopenCrashHeld(windowId) {
    // Same pending marker as any mount (syncCrashGuard): a second death holds it again.
    // Reopen lets this page mount it; the hold stays on disk until it proves.
    markCrashReopened(windowId);
    clearWindowRestoreSuspension(windowId);
    focusWindow(windowId);
    scheduleSave();
  }

  function handleCloseCrashHeld(windowId) {
    closeWindow(windowId);
    settleCrashWindows([windowId]);
    scheduleSave();
  }

  function readOverviewPromptSurfaceSize() {
    if (typeof document === 'undefined') return 64;
    const promptSurface = document.querySelector('[data-prompt-surface]');
    if (promptSurface?.offsetHeight) return promptSurface.offsetHeight;
    const fromTheme = window
      .getComputedStyle(document.documentElement)
      .getPropertyValue('--choir-prompt-surface-size');
    const parsed = Number.parseFloat(fromTheme);
    return Number.isFinite(parsed) ? parsed : 64;
  }

  function refreshOverviewViewport() {
    if (typeof window === 'undefined') return;
    const box = readDesktopBox();
    overviewViewportWidth = box.width;
    overviewViewportHeight = box.height;
    overviewPromptSurfaceSize = readOverviewPromptSurfaceSize();
  }

  function clampOverviewValue(value, min, max) {
    return Math.min(Math.max(value, min), Math.max(min, max));
  }

  function renderedWindowGeometryForOverview(win) {
    const mobile = overviewViewportWidth <= RESTORE_RECOVERY_COMPACT_BREAKPOINT;
    const tablet = overviewViewportWidth <= 1024;
    const margin = mobile ? 8 : tablet ? 16 : 12;
    const minWidth = 200;
    const minHeight = 120;
    const maxWidth = Math.max(minWidth, overviewViewportWidth - margin * 2);
    const maxHeight = Math.max(
      minHeight,
      overviewViewportHeight - overviewPromptSurfaceSize - margin * 2
    );
    const width = Math.min(Math.max(win.width || 600, minWidth), maxWidth);
    const height = Math.min(Math.max(win.height || 400, minHeight), maxHeight);
    const maxX = Math.max(margin, overviewViewportWidth - width - margin);
    const maxY = Math.max(
      margin,
      overviewViewportHeight - overviewPromptSurfaceSize - height - margin
    );

    if (win.mode === 'maximized') {
      return {
        x: 0,
        y: 0,
        width: overviewViewportWidth,
        height: Math.max(minHeight, overviewViewportHeight - overviewPromptSurfaceSize),
      };
    }

    return {
      x: clampOverviewValue(win.x || margin, margin, maxX),
      y: clampOverviewValue(win.y || margin, margin, maxY),
      width,
      height,
    };
  }

  function getOverviewPreviewState(win, decision = null) {
    return (decision || getOverviewPreviewDecision(overviewPreviewDecisions, win.windowId)).state;
  }

  function getOverviewPreviewStyle(win, decision = null) {
    if (!desktopOverviewOpen) return '';
    const previewDecision = decision || getOverviewPreviewDecision(overviewPreviewDecisions, win.windowId);
    if (previewDecision.state !== 'live') return '';

    const mobile = overviewViewportWidth < RESTORE_RECOVERY_COMPACT_BREAKPOINT;
    const stageX = mobile ? 20 : 56;
    const stageTop = mobile ? OVERVIEW_STAGE_TOP_MOBILE : OVERVIEW_STAGE_TOP_DESKTOP;
    const bottomRail = mobile
      ? OVERVIEW_STAGE_BOTTOM_RAIL_MOBILE
      : OVERVIEW_STAGE_BOTTOM_RAIL_DESKTOP;
    const stageWidth = Math.max(260, overviewViewportWidth - stageX * 2);
    const stageHeight = Math.max(
      220,
      overviewViewportHeight - overviewPromptSurfaceSize - stageTop - bottomRail
    );
    const source = renderedWindowGeometryForOverview(win);
    const preferredScale = mobile
      ? previewDecision.liveCount <= 2 ? 0.58 : 0.48
      : previewDecision.liveCount <= 3 ? 0.48 : 0.38;
    const scale = clampOverviewValue(
      Math.min(
        preferredScale,
        (stageWidth * 0.72) / Math.max(source.width, 1),
        (stageHeight * 0.74) / Math.max(source.height, 1)
      ),
      mobile ? 0.32 : 0.24,
      mobile ? 0.62 : 0.54
    );
    const targetWidth = source.width * scale;
    const targetHeight = source.height * scale;
    const sourceMaxX = Math.max(1, overviewViewportWidth - source.width);
    const sourceMaxY = Math.max(1, overviewViewportHeight - overviewPromptSurfaceSize - source.height);
    const normalizedX = clampOverviewValue(source.x / sourceMaxX, 0, 1);
    const normalizedY = clampOverviewValue(source.y / sourceMaxY, 0, 1);
    const liveIndex = Math.max(0, previewDecision.liveIndex);
    const slotWidth = Math.max(0, stageWidth - targetWidth);
    const slotHeight = Math.max(0, stageHeight - targetHeight);
    const mobileSlots = [
      { x: 0.02, y: 0.02 },
      { x: 0.58, y: 0.2 },
      { x: 0.25, y: 0.47 },
    ];
    let slotX = normalizedX;
    let slotY = normalizedY;

    if (mobile && previewDecision.liveCount <= mobileSlots.length) {
      slotX = mobileSlots[liveIndex]?.x ?? normalizedX;
      slotY = mobileSlots[liveIndex]?.y ?? normalizedY;
    } else if (!mobile) {
      const columns = Math.min(3, Math.max(1, previewDecision.liveCount));
      const rows = Math.max(1, Math.ceil(previewDecision.liveCount / columns));
      const col = liveIndex % columns;
      const row = Math.floor(liveIndex / columns);
      slotX = columns === 1 ? 0.5 : col / (columns - 1);
      slotY = rows === 1 ? 0.12 : row / (rows - 1);
    }

    const nudgeX = (normalizedX - 0.5) * (mobile ? 18 : 28);
    const nudgeY = (normalizedY - 0.5) * (mobile ? 14 : 22);
    const targetX = clampOverviewValue(
      stageX + slotX * slotWidth + nudgeX,
      stageX,
      stageX + slotWidth
    );
    const targetY = clampOverviewValue(
      stageTop + slotY * slotHeight + nudgeY,
      stageTop,
      stageTop + slotHeight
    );
    const translateX = Math.round(targetX - source.x);
    const translateY = Math.round(targetY - source.y);

    return [
      `--overview-translate-x:${translateX}px;`,
      `--overview-translate-y:${translateY}px;`,
      `--overview-scale:${scale.toFixed(4)};`,
    ].join(' ');
  }

  function restoreRecoveryRequestedByURL() {
    if (typeof window === 'undefined') return false;
    const params = new URLSearchParams(window.location.search || '');
    const recoveryValue = String(params.get('desktop_recovery') || '').toLowerCase();
    const safeValue = String(params.get('desktop_safe') || params.get('safe') || '').toLowerCase();
    return ['1', 'true', 'yes', 'on'].includes(recoveryValue) || ['1', 'true', 'yes', 'on'].includes(safeValue);
  }

  function shouldEnterRestoreRecovery(restoredWindows, activeId = '', crashSuspected = false) {
    const visibleWindows = visibleRestoredWindows(restoredWindows);
    const heavyWindows = visibleWindows.filter((win) => isHeavyAppId(win.appId));
    const urlRequested = restoreRecoveryRequestedByURL();

    const crashBackstop = crashSuspected && visibleWindows.length > 0;

    if (!urlRequested && !crashBackstop && visibleWindows.length <= RESTORE_RECOVERY_WINDOW_LIMIT && heavyWindows.length < RESTORE_RECOVERY_HEAVY_WINDOW_LIMIT) {
      return null;
    }

    const topWindow = pickTopRestoredWindow(restoredWindows, activeId);
    return {
      reason: urlRequested ? 'url' : crashBackstop ? 'crash' : 'heavy-restore',
      totalCount: restoredWindows.length,
      visibleCount: visibleWindows.length,
      heavyCount: heavyWindows.length,
      topWindowTitle: topWindow?.title || '',
      topWindowAppId: topWindow?.appId || '',
    };
  }

  function pickTopRestoredWindow(restoredWindows, activeId = '') {
    const candidates = (restoredWindows || []).filter((win) => win.mode !== 'closed' && win.mode !== 'hidden');
    const activeWindow = candidates.find((win) => win.windowId === activeId);
    if (activeWindow) return activeWindow;
    if (candidates.length === 0) return null;
    return candidates.reduce((best, win) => ((win.zIndex || 0) > (best.zIndex || 0) ? win : best));
  }

  function serializeWindowGeometry(geometry = {}) {
    return {
      x: Math.round(Number(geometry.x) || 0),
      y: Math.round(Number(geometry.y) || 0),
      width: Math.max(1, Math.round(Number(geometry.width) || 0)),
      height: Math.max(1, Math.round(Number(geometry.height) || 0)),
    };
  }

  function serializeWindowsForSave(nextWindows) {
    return nextWindows.map((w) => ({
      window_id: w.windowId,
      app_id: w.appId,
      title: w.title,
      geometry: serializeWindowGeometry({ x: w.x, y: w.y, width: w.width, height: w.height }),
      restored_geometry: w.restoredGeometry ? serializeWindowGeometry(w.restoredGeometry) : null,
      mode: w.mode,
      z_index: w.zIndex,
      app_context: w.appContext,
    }));
  }

  function readDesktopStateForSave() {
    let currentWindows;
    let currentActiveId;
    let currentIconPositions;
    windows.subscribe((w) => { currentWindows = w; })();
    activeWindowId.subscribe((id) => { currentActiveId = id; })();
    iconPositions.subscribe((p) => { currentIconPositions = p; })();

    return {
      windows: serializeWindowsForSave((currentWindows || []).filter((w) => w.mode !== 'hidden')),
      active_window_id: currentActiveId || '',
      icon_positions: currentIconPositions,
    };
  }

  async function persistWindowSet(nextWindows, nextActiveId, saveOptions = {}) {
    if (layoutFenceBlocked()) throw new Error('desktop save blocked while preparing account switch');
    if (layoutSaveSlot.inFlight()) throw new Error('desktop layout save already in flight');
    const keptIds = new Set((nextWindows || []).map((w) => w.windowId));
    settleCrashWindows(windowsSnapshot().map((w) => w.windowId).filter((id) => !keptIds.has(id)));
    setWindows(nextWindows, nextActiveId || '');
    await tick();
    desktopLocalDirty = true;
    const saved = await saveDesktopStateOnce({
      kind: saveOptions.allowRecoverySaving === true ? 'recovery' : 'explicit',
      driver: true,
      allowRecoverySaving: saveOptions.allowRecoverySaving === true,
    });
    if (saved !== true) throw new Error('desktop layout save was not confirmed');
  }

  async function persistRecoveredWindows(nextWindows, nextActiveId) {
    restoreRecoverySaving = true;
    restoreRecoveryStatus = '';
    try {
      const keptIds = new Set((nextWindows || []).map((w) => w.windowId));
      settleCrashWindows((restoreRecoveryWindows || []).map((w) => w.windowId).filter((id) => !keptIds.has(id)));
      await persistWindowSet(nextWindows, nextActiveId || '', { allowRecoverySaving: true });
      restoreRecovery = null;
      restoreRecoveryWindows = [];
      restoreRecoveryActiveId = '';
      restoreRecoveryStatus = '';
      return true;
    } catch (err) {
      if (err instanceof AuthRequiredError) {
        dispatch('authexpired');
        return false;
      }
      restoreRecoveryStatus = err?.message || 'Could not update saved desktop state';
      return false;
    } finally {
      restoreRecoverySaving = false;
    }
  }

  async function handleClearRestoredWindows() {
    if (await persistRecoveredWindows([], '')) showToast('Saved desktop windows cleared');
  }

  async function handleKeepTopRestoredWindow() {
    const topWindow = pickTopRestoredWindow(restoreRecoveryWindows, restoreRecoveryActiveId);
    if (!topWindow) {
      await handleClearRestoredWindows();
      return;
    }
    if (await persistRecoveredWindows([{ ...topWindow, mode: topWindow.mode === 'minimized' ? 'normal' : topWindow.mode }], topWindow.windowId)) {
      showToast('Saved desktop reduced to one window');
    }
  }

  function handleRestoreAllWindows() {
    const restoredWindows = restoreRecoveryWindows;
    const activeId = restoreRecoveryActiveId;
    restoreRecovery = null;
    restoreRecoveryWindows = [];
    restoreRecoveryActiveId = '';
    restoreRecoveryStatus = '';
    setWindows(restoredWindows, activeId);
  }

  function delay(ms) {
    return new Promise((resolve) => setTimeout(resolve, ms));
  }

  function appendBootLine(message, kind = 'info') {
    const elapsedMs = bootStartedAt ? Date.now() - bootStartedAt : 0;
    const elapsed = `${Math.max(0, Math.floor(elapsedMs / 1000)).toString().padStart(2, '0')}s`;
    bootPromptPlaceholder = message;
    promptStatus = desktopReady ? '' : message;
    bootLines = [
      ...bootLines.slice(-(MAX_BOOT_LINES - 1)),
      { id: ++bootLineCounter, elapsed, message, kind },
    ];
  }

  function scheduleSave() {
    if (!authenticated || !stateLoaded) return;
    if (!isDrivingSession()) return;
    if (restoreRecovery || restoreRecoverySaving) {
      if (saveTimer) {
        clearTimeout(saveTimer);
        saveTimer = null;
      }
      return;
    }
    if (layoutBootFailed && !bootRestoreCompleted) {
      const current = readDesktopStateForSave();
      if (shouldIgnoreBootLayoutSave({
        layoutBootFailed,
        bootRestoreCompleted,
        baseline: bootFailureBaselineState,
        current,
      })) return;
    }
    // Mark dirty even while the switch fence blocks timer/PUT so edits made
    // during preparation are not silently lost on cancel.
    desktopLocalDirty = true;
    if (saveTimer) {
      clearTimeout(saveTimer);
      saveTimer = null;
    }
    if (layoutFenceBlocked()) return;
    if (layoutSaveSlot.inFlight()) return; // coalesce later edits; settle schedules one next save
    if (layoutBootFailed) {
      setLayoutNotice('boot-failed', 'Could not load saved desktop layout. Unsaved layout changes stay in this tab only; retry or reload saved layout.');
    }
    if (!canAutoSave({
      authenticated,
      stateLoaded,
      driving: isDrivingSession(),
      dirty: desktopLocalDirty,
      restoreRecovery,
      restoreRecoverySaving,
      pairedBase: desktopStateSnapshot(),
      writesEnabled: layoutWritesEnabled(),
      conflict: layoutConflict,
      unavailable: layoutUnavailable,
      unconfirmed: layoutUnconfirmed,
    })) return;
    saveTimer = setTimeout(persistDesktopState, SAVE_DEBOUNCE_MS);
  }

  let activeDesktopSaveAbort = null;

  function markLayoutUnconfirmed(epoch, base) {
    if (!shouldMarkKeepaliveUnconfirmed({
      epochMatches: epoch === layoutSaveEpoch,
      allowUnload,
      authenticated,
      boundOwnerId,
      currentUserId: currentUserIdValue(),
      dirty: desktopLocalDirty,
      baseUnchanged: samePairedBase(base, desktopStateSnapshot()),
    })) return;
    layoutUnconfirmed = true;
    setLayoutNotice('unconfirmed', 'Could not confirm whether the saved desktop layout was updated. Your layout stays in this tab; retry or reload saved layout.');
  }

  async function saveDesktopStateOnce(options = {}) {
    const kind = options.kind || 'normal';
    const driver = options.driver === true || (options.driver === undefined && isDrivingSession());
    const allowRecoverySaving = options.allowRecoverySaving === true;
    if (layoutFenceBlocked()) throw new Error('desktop save blocked while preparing account switch');
    if (layoutConflict || layoutUnavailable) {
      if (layoutConflict) {
        setLayoutNotice('conflict', 'Saved desktop layout changed on another device. Your layout stays in this tab; reload saved layout to discard local changes.');
        throw new Error('desktop saving is blocked by a layout conflict');
      }
      setLayoutNotice('unavailable', 'Desktop saving is unavailable. Update or reload required.');
      throw new Error('desktop saving is unavailable');
    }
    if ((restoreRecovery || restoreRecoverySaving) && !allowRecoverySaving) {
      throw new Error('desktop save refused during restore recovery');
    }
    if (boundOwnerId === '' || !currentUserMatchesBound()) {
      throw new Error('desktop save owner does not match the bound account');
    }
    const base = desktopStateSnapshot();
    const revision = validRevisionToken(base?.revision);
    if (!base || revision === '') {
      layoutUnavailable = true;
      setLayoutNotice('unavailable', 'Desktop saving is unavailable because there is no valid saved revision. Reload or update required.');
      throw new Error('desktop state base is not ready');
    }
    if (layoutSaveSlot.inFlight()) return false;
    remoteLayoutEventDuringSave = false;
    const localState = readDesktopStateForSave();
    const epoch = layoutSaveEpoch;
    const controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
    if (controller) activeDesktopSaveAbort = controller;
    // Every layout save is keepalive-capable; desktop.js applies fetch keepalive
    // only when the body stays under its 60_000-byte threshold.
    const requestPromise = saveDesktopState(localState, {
      keepalive: true,
      driver,
      expectedRevision: revision,
      ...(controller ? { signal: controller.signal } : {}),
    });
    const entry = layoutSaveSlot.begin({ kind, base, state: localState, promise: requestPromise });
    if (!entry) return false;
    let reply;
    try {
      reply = await requestPromise;
    } catch (err) {
      remoteLayoutEventDuringSave = false;
      if (epoch !== layoutSaveEpoch) throw err;
      if (!samePairedBase(base, desktopStateSnapshot())) throw err;
      if (err instanceof AuthRequiredError) {
        dispatch('authexpired');
        throw err;
      }
      const kindErr = classifySaveError(err);
      if (kindErr === 'auth') {
        dispatch('authexpired');
        throw err;
      }
      if (kindErr === 'conflict') {
        layoutConflict = true;
        layoutUnconfirmed = false;
        setLayoutNotice('conflict', 'Saved desktop layout changed on another device. Your layout stays in this tab; reload saved layout to discard local changes.');
      } else if (kindErr === 'refused') {
        layoutUnavailable = true;
        setLayoutNotice('unavailable', 'Desktop saving is unavailable. Update or reload required.');
      } else if (kindErr === 'unknown') {
        markLayoutUnconfirmed(epoch, base);
      }
      throw err;
    } finally {
      if (controller && activeDesktopSaveAbort === controller) activeDesktopSaveAbort = null;
    }
    if (epoch !== layoutSaveEpoch) { remoteLayoutEventDuringSave = false; return false; }
    const currentBase = desktopStateSnapshot();
    const acceptedRevision = acceptedSaveAdoption({
      capturedBase: base,
      currentBase,
      driver,
      expectedRevision: revision,
      reply,
    });
    if (!acceptedRevision) {
      // A late/overlapping reply or a reply without a new revision is not acceptance.
      remoteLayoutEventDuringSave = false;
      markLayoutUnconfirmed(epoch, base);
      return false;
    }
    const remoteEventDuringSave = remoteLayoutEventDuringSave;
    remoteLayoutEventDuringSave = false;
    applyPersistedDesktopState(() => { adoptDesktopState(localState, acceptedRevision); });
    layoutConflict = false;
    layoutUnconfirmed = false;
    if (!layoutUnavailable) clearLayoutNotice();
    if (shouldClearDirtyAfterAck({ sentState: localState, currentState: readDesktopStateForSave() })) {
      desktopLocalDirty = false;
      if (remoteEventDuringSave) {
        // Clean accepted save while another layout event arrived during it:
        // reconcile with a clean trailing refetch (never infer from token).
        void mergeRemoteDesktopSharedState();
      }
    } else {
      desktopLocalDirty = true;
      if (remoteEventDuringSave) {
        layoutConflict = true;
        setLayoutNotice('conflict', 'Newer desktop changes arrived while this tab had later layout edits. Reload saved layout to discard local changes.');
      } else {
        scheduleSave();
      }
    }
    return true;
  }

  async function persistDesktopState(options = {}) {
    if (layoutFenceBlocked()) return;
    if ((!authenticated && !options.allowSignedOutTransition) || !stateLoaded) return;
    if (restoreRecovery || restoreRecoverySaving) {
      if (saveTimer) {
        clearTimeout(saveTimer);
        saveTimer = null;
      }
      return;
    }
    if (!isDrivingSession() || !desktopLocalDirty) return;
    if (layoutSaveSlot.inFlight()) return;
    const explicit = options.explicit === true;
    const canSave = explicit
      ? (hasValidPairedBase() && layoutWritesEnabled() && !layoutConflict && !layoutUnavailable)
      : canAutoSave({
          authenticated,
          stateLoaded,
          driving: isDrivingSession(),
          dirty: desktopLocalDirty,
          restoreRecovery,
          restoreRecoverySaving,
          pairedBase: desktopStateSnapshot(),
          writesEnabled: layoutWritesEnabled(),
          conflict: layoutConflict,
          unavailable: layoutUnavailable,
          unconfirmed: layoutUnconfirmed,
        });
    if (!canSave) return;
    if (saveTimer) {
      clearTimeout(saveTimer);
      saveTimer = null;
    }
    try {
      await saveDesktopStateOnce({ kind: explicit ? 'explicit' : 'normal', driver: true });
    } catch (err) {
      if (err instanceof AuthRequiredError) {
        dispatch('authexpired');
      }
    }
  }

  // ---- Auto-save on store changes ----

  let unsubscribeWindows;
  let unsubscribeActive;
  let unsubscribeIconPositions;

  function flushPendingKeepaliveNow() {
    if (layoutFenceBlocked()) return;
    if (!canSendKeepalive({
      authenticated,
      stateLoaded,
      boundOwnerId,
      currentUserId: currentUserIdValue(),
      driving: isDrivingSession(),
      dirty: desktopLocalDirty,
      restoreRecovery,
      restoreRecoverySaving,
      pairedBase: desktopStateSnapshot(),
      writesEnabled: layoutWritesEnabled(),
      conflict: layoutConflict,
      unavailable: layoutUnavailable,
      unconfirmed: layoutUnconfirmed,
      allowUnload,
    })) return;
    // Single-flight: never start a second PUT and never abort an outstanding save
    // on hidden/pagehide. Later edits stay dirty in memory and coalesce.
    if (layoutSaveSlot.inFlight()) return;
    if (saveTimer !== null) {
      clearTimeout(saveTimer);
      saveTimer = null;
    }
    void saveDesktopStateOnce({ kind: 'keepalive', driver: true }).catch(() => undefined);
  }

  function handlePageHide() {
    // The handler ran, so this page was not hung: it takes its markers with it.
    crashGuard?.leave();
    flushPendingKeepaliveNow();
  }

  // Shown again after leaving (a backgrounded tab, the back-forward cache): the
  // windows still mounted and unproven are marked again and their quiet period
  // starts over.
  function rejoinCrashGuard() {
    if (!crashGuard || !crashGateOpen) return;
    crashGuard.rejoin(crashBootStable);
    for (const id of crashMarked) {
      if (crashClock.current?.isProven(id)) continue;
      const win = windowsSnapshot().find((w) => w.windowId === id);
      if (win) crashGuard.markPending(win, { autoKey: win.crashAutoKey || '' });
    }
    crashClock.current?.restart();
  }

  function handleVisibilityChange() {
    if (document.visibilityState === 'hidden') {
      crashGuard?.leave();
      flushPendingKeepaliveNow();
      return;
    }
    rejoinCrashGuard();
    if (!bootRestoreCompleted) {
      void retryBootRestore();
      return;
    }
  }

  function handlePageShow(event) {
    if (event?.persisted) rejoinCrashGuard();
  }

  function handleBeforeUnload(event) {
    if (!shouldWarnBeforeUnload({
      dirty: desktopLocalDirty,
      writesEnabled: layoutWritesEnabled(),
      hasValidPairedToken: hasValidPairedBase(),
      allowUnload,
    })) return;
    event.preventDefault();
    event.returnValue = '';
    return '';
  }

  function handleLayoutRetry() {
    if (!bootRestoreCompleted) {
      void retryBootRestore();
      return;
    }
    if (layoutUnconfirmed) {
      layoutUnconfirmed = false;
      void persistDesktopState({ explicit: true });
      return;
    }
    if (layoutConflict || layoutUnavailable) {
      handleLayoutReloadClick();
    }
  }

  function handleLayoutReloadClick() {
    if (desktopLocalDirty || layoutConflict || layoutUnconfirmed) {
      layoutDiscardConfirm = true;
      return;
    }
    handleLayoutConfirmDiscard();
  }

  function handleLayoutCancelDiscard() {
    layoutDiscardConfirm = false;
  }

  function handleLayoutConfirmDiscard() {
    allowUnload = true;
    layoutSaveEpoch += 1;
    bootRestoreRunId += 1;
    bootRestoreInFlight = false;
    closeLayoutExitChoice();
    layoutSessionEpoch += 1;
    try { activeDesktopSaveAbort?.abort(); } catch (_err) { /* ignore */ }
    layoutSaveSlot.clear();
    desktopLocalDirty = false;
    layoutConflict = false;
    layoutUnavailable = false;
    layoutUnconfirmed = false;
    layoutBootFailed = false;
    layoutDiscardConfirm = false;
    clearLayoutNotice();
    forgetDesktopState();
    void loadDesktopState();
  }

  function hasBlockedDirtyLayout() {
    return shouldWarnOnDeliberateExit({
      dirty: desktopLocalDirty,
      unconfirmed: layoutUnconfirmed,
      conflict: layoutConflict,
      unavailable: layoutUnavailable,
      bootFailed: layoutBootFailed,
      hasValidPairedBase: hasValidPairedBase(),
    });
  }

  function suppressActiveLayoutSaveForDiscard() {
    allowUnload = true;
    layoutSaveEpoch += 1;
    try { activeDesktopSaveAbort?.abort(); } catch (_err) { /* ignore */ }
    layoutSaveSlot.clear();
  }

  function handleLocalDriverInput(event = {}) {
    renewDriverLease();
    if (layoutFenceBlocked()) return;
    if (!bootRestoreCompleted && layoutBootFailed && event?.type === 'pointerdown' && event.repeat !== true && event.isPrimary !== false) {
      void retryBootRestore();
    }
  }

  const DRIVER_INPUT_EVENTS = ['pointerdown', 'keydown', 'wheel', 'touchstart'];

  function installDriverInputListeners() {
    for (const eventName of DRIVER_INPUT_EVENTS) {
      window.addEventListener(eventName, handleLocalDriverInput, { capture: true, passive: true });
    }
  }

  function removeDriverInputListeners() {
    for (const eventName of DRIVER_INPUT_EVENTS) {
      window.removeEventListener(eventName, handleLocalDriverInput, { capture: true });
    }
  }

  // ---- Bootstrap fetch (preserved for session renewal, not displayed) ----

  async function stabilizeBootstrap() {
    bootstrapStable = false;
    bootstrapError = '';
    let previousAutoputerId = '';
    let attempt = 0;
    bootstrapNotAnsweringNoted = false;
    const deadline = Date.now() + BOOTSTRAP_STABILITY_DEADLINE_MS;
    appendBootLine('Resolving active computer');

    while (authenticated && Date.now() < deadline) {
      attempt++;
      let res;
      try {
        res = await fetchBootstrapProbe();
      } catch (err) {
        if (err instanceof AuthRequiredError) {
          throw err;
        }
        bootstrapError = err?.name === 'AbortError' ? 'Computer boot is still pending' : 'Bootstrap request failed';
        appendBootLine(
          err?.name === 'AbortError'
            ? `Bootstrap probe ${attempt} is still waiting; retrying`
            : `Bootstrap probe ${attempt} lost contact; retrying`,
          'warn'
        );
        noteBootstrapNotAnswering(attempt);
        await delay(BOOTSTRAP_STABILITY_DELAY_MS);
        continue;
      }
      if (!res.ok) {
        bootstrapError = `Bootstrap failed (${res.status})`;
        appendBootLine(`VM route returned ${res.status}; retrying`, 'warn');
        noteBootstrapNotAnswering(attempt);
        await delay(BOOTSTRAP_STABILITY_DELAY_MS);
        continue;
      }
      bootstrapData = await res.json();
      const autoputerId = (bootstrapData?.computer_id || '').trim();
      if (autoputerId !== '' && autoputerId === previousAutoputerId) {
        bootstrapStable = true;
        appendBootLine('Stable computer route confirmed');
        return true;
      }
      if (autoputerId !== '') {
        appendBootLine(previousAutoputerId ? 'Waiting for route to stabilize' : 'Computer route found');
      } else {
        appendBootLine('Waiting for computer identity');
      }
      previousAutoputerId = autoputerId;
      await delay(BOOTSTRAP_STABILITY_DELAY_MS);
    }
    bootstrapError = 'Desktop routing is still stabilizing';
    return false;
  }

  function noteBootstrapNotAnswering(attempt) {
    if (bootstrapNotAnsweringNoted || attempt < BOOTSTRAP_NOT_ANSWERING_AFTER_ATTEMPT) return;
    bootstrapNotAnsweringNoted = true;
    appendBootLine('Computer is not answering; it restarts by itself if it stays this way', 'warn');
  }

  async function fetchBootstrapProbe() {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), BOOTSTRAP_PROBE_TIMEOUT_MS);
    try {
      return await fetchWithRenewal('/api/shell/bootstrap', {
        method: 'GET',
        signal: controller.signal,
      });
    } finally {
      clearTimeout(timeout);
    }
  }

  // ---- Live channel (WebSocket) ----

  function connectLiveChannel() {
    if (!authenticated) return;
    liveStatus.set('connecting');
    try {
      const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
      const baseUrl = `${protocol}//${window.location.host}/api/ws`;
      const wsUrl = withDesktopSelector(lastLiveStreamSeq > 0 ? `${baseUrl}?after_seq=${lastLiveStreamSeq}` : baseUrl);
      ws = new WebSocket(wsUrl);
      const markConnected = () => {
        liveStatus.set('connected');
        wsReconnectAttempt = 0;
      };
      ws.onopen = markConnected;
      ws.onmessage = (event) => {
        markConnected();
        handleLiveMessage(event.data);
      };
      ws.onerror = () => {
        liveStatus.set('error');
      };
      ws.onclose = () => {
        if (wsClosedByLogout) {
          liveStatus.set('disconnected');
          return;
        }
        liveStatus.update((s) => s === 'error' ? s : 'disconnected');
        attemptWsReconnection();
      };
      for (const delayMs of [0, 100, 500, 1000]) {
        setTimeout(() => {
          if (ws?.readyState === WebSocket.OPEN) markConnected();
        }, delayMs);
      }
    } catch (_err) {
      liveStatus.set('error');
    }
  }

  function handleLiveMessage(raw) {
    let message;
    try {
      message = JSON.parse(raw);
    } catch (_err) {
      return;
    }
    if (message?.type === 'connected') {
      liveStatus.set('connected');
      return;
    }
    if (message?.type === 'event') {
      if (Number.isFinite(Number(message.stream_seq))) {
        lastLiveStreamSeq = Math.max(lastLiveStreamSeq, Number(message.stream_seq));
      }
      dispatchLiveEvent(message);
      if (desktopLiveEventAffectsSharedState(message) && !isOwnLiveEvent(message)) {
        handleRemoteDesktopStateUpdate(message);
      }
      return;
    }
    if (message?.type === 'ping' && ws?.readyState === WebSocket.OPEN) {
      try {
        ws.send(JSON.stringify({ type: 'ack', stream_seq: lastLiveStreamSeq }));
      } catch (_err) {
        // The close handler owns reconnect decisions.
      }
    }
  }

  async function attemptWsReconnection() {
    if (!authenticated) return;
    if (wsReconnecting) return;
    if (wsClosedByLogout) return;
    if (wsReconnectAttempt >= MAX_WS_RECONNECT_ATTEMPTS) {
      liveStatus.set('error');
      return;
    }
    wsReconnecting = true;
    wsReconnectAttempt++;
    const delay = WS_RECONNECT_BASE_DELAY * wsReconnectAttempt;
    try {
      await new Promise((resolve) => setTimeout(resolve, delay));
      const { renewed, transient } = await renewSession();
      if (transient) {
        // Auth service temporarily unavailable — don't dispatch authexpired.
        // Schedule a retry without incrementing the attempt counter further.
        wsReconnectAttempt--;
        setTimeout(() => attemptWsReconnection(), 3000);
        return;
      }
      if (!renewed) {
        dispatch('authexpired');
        return;
      }
      connectLiveChannel();
    } finally {
      wsReconnecting = false;
    }
  }

  // ---- Event handlers ----

  function requestAuth(detail = {}) {
    dispatch('authrequired', detail);
  }

  // A public route's page path, as links.resolveRoute fills it: one leading
  // slash, no trailing ones.
  function normalizePublicRoutePath(routePath) {
    return `/${String(routePath || '').trim().replace(/^\/+/, '')}`.replace(/\/+$/, '');
  }

  function windowsSnapshot() {
    let current = [];
    windows.subscribe((items) => {
      current = items || [];
    })();
    return current;
  }

  // A package's public route (contributes.links route rule) opens its app in
  // a large window; one window per page path, so opening the same page again
  // raises its window. A signed-out visitor's window is a guest window (the
  // app shows the page read-only).
  function openRoutedApp(appId, appContext = {}) {
    const key = links.routeContextFor(appId);
    const routePath = normalizePublicRoutePath(appContext[key] || '');
    const matchingWindows = windowsSnapshot().filter((win) =>
      normalizeAppId(win.appId) === appId &&
      win.mode !== 'closed' &&
      win.mode !== 'hidden' &&
      normalizePublicRoutePath(win.appContext?.[key] || '') === routePath
    );

    if (matchingWindows.length > 0) {
      const primary = matchingWindows.reduce((best, win) =>
        (win.zIndex || 0) > (best.zIndex || 0) ? win : best
      );
      for (const duplicate of matchingWindows) {
        if (duplicate.windowId !== primary.windowId) {
          closeWindow(duplicate.windowId);
        }
      }
      if (primary.mode === 'minimized') {
        restoreWindow(primary.windowId);
      } else {
        focusWindow(primary.windowId);
      }
      return;
    }

    const appDef = getAppDefinition(appId);
    openApp(appId, appDef?.name || appId, appDef?.icon || '', {
      ...appContext,
      [key]: routePath,
      guestMode: !authenticated,
      allowMultiple: true,
      windowGeometry: largePublicWindowGeometry(),
    });
  }

  function handleLaunchApp(event) {
    const appId = normalizeAppId(event.detail?.appId || '');
    const appDef = getAppDefinition(appId);
    if (!appDef) {
      showToast(`Could not open ${event.detail?.appName || 'app'}`, { kind: 'error' });
      return;
    }
    if (!desktopReady) {
      showToast('Desktop is still connecting');
      return;
    }
    const launchContext = event.detail.appContext || {};
    // A launch that names a page of the app's public route opens it as one.
    const routeKey = links.routeContextFor(appId);
    if (routeKey && launchContext[routeKey]) {
      openRoutedApp(appId, launchContext);
      return;
    }
    openApp(appId, event.detail.appName || appDef.name, event.detail.icon || appDef.icon, {
      ...(event.detail.appContext || {}),
      guestMode: !authenticated,
      preview: !authenticated,
    });
  }

  function handleWindowClose(event) {
    closeWindow(event.detail.windowId);
    settleCrashWindows([event.detail.windowId]);
    scheduleSave();
  }

  function handleWindowFocus(event) {
    clearWindowRestoreSuspension(event.detail.windowId);
    focusWindow(event.detail.windowId);
    desktopOverviewOpen = false;
    scheduleSave();
  }

  function handleWindowMinimize(event) {
    minimizeWindow(event.detail.windowId);
    scheduleSave();
  }

  function handleWindowMaximize(event) {
    maximizeWindow(event.detail.windowId);
    scheduleSave();
  }

  function handleWindowRestore(event) {
    restoreWindow(event.detail.windowId);
    scheduleSave();
  }

  // The taskbar chip's context menu (PromptSurface) acts through the same
  // handlers as the title bar buttons, so the desktop is saved the same way.
  function handleTrayWindowAction(event) {
    const { windowId, action } = event.detail || {};
    if (!windowId) return;
    const wrapped = { detail: { windowId } };
    if (action === 'close') handleWindowClose(wrapped);
    else if (action === 'minimize') handleWindowMinimize(wrapped);
    else if (action === 'maximize') handleWindowMaximize(wrapped);
    else if (action === 'restore') handleWindowRestore(wrapped);
    else if (action === 'focus') handleWindowFocus(wrapped);
  }

  function handleWindowMove(event) {
    moveWindow(event.detail.windowId, event.detail.x, event.detail.y);
    scheduleSave();
  }

  function handleWindowResize(event) {
    resizeWindow(
      event.detail.windowId,
      event.detail.x,
      event.detail.y,
      event.detail.width,
      event.detail.height,
      event.detail.anchor
    );
    scheduleSave();
  }

  function handleWindowAppContextChange(event) {
    updateWindowAppContext(
      event.detail?.windowId || '',
      event.detail?.appContext || {},
      event.detail?.title || ''
    );
    scheduleSave();
  }

  function handleLogout() {
    if (logoutRunPromise) return;
    const run = runLogout().finally(() => {
      if (logoutRunPromise === run) logoutRunPromise = null;
    });
    logoutRunPromise = run;
    void run;
  }

  async function runLogout() {
    const sessionEpoch = layoutSessionEpoch;
    const decision = await waitAndDecideDeliberateExit({
      slot: layoutSaveSlot,
      isBlocked: hasBlockedDirtyLayout,
      openChoice: (reason) => openLayoutExitChoice(
        'logout-confirm',
        reason === 'timeout'
          ? 'A desktop layout save is still in progress and your latest layout may not be saved. Stay to keep this tab, or sign out and discard.'
          : 'Unsaved desktop layout changes cannot be saved. Stay to keep them, or sign out and discard them.',
      ),
      isCurrent: () => layoutSessionEpoch === sessionEpoch && authenticated,
    });
    if (decision === 'proceed') {
      const send = flushOutgoingDesktopForSignOut();
      closeLiveChannel();
      dispatch('logout');
      void send;
      return;
    }
    if (decision === 'discard') {
      suppressActiveLayoutSaveForDiscard();
      const send = flushOutgoingDesktopForSignOut();
      closeLiveChannel();
      dispatch('logout');
      void send;
    }
  }

  // The prompt bar's door (lib/prompt-submit.ts): the focus goes to its app
  // agent, the rest to the conductor; the opened window is the host's.
  const promptSubmitter = createPromptSubmitter({
    ready: () => desktopReady,
    authenticated: () => authenticated,
    requestAuth: (detail) => requestAuth(detail),
    toast: (message, options) => showToast(message, options),
    authExpired: () => dispatch('authexpired'),
    scheduleSave: () => scheduleSave(),
  });
  const { routing: promptRoutingStore, route: promptRouteStore } = promptSubmitter;
  $: promptRouting = $promptRoutingStore;
  $: promptRoute = $promptRouteStore;
  const handlePromptSubmit = (event) => promptSubmitter.submit(event.detail || {});

  // A text file opens in the text opener's window, which reads the file and
  // opens its document itself (the Texture package, open-with.ts).
  function handleOpenTextFile(event) {
    const pathSegments = event.detail?.pathSegments || [];
    const fileName = event.detail?.fileName || pathSegments[pathSegments.length - 1] || 'Document';
    const appDef = getAppDefinition(TEXT_OPENER_APP_ID);
    if (!appDef) {
      showToast(`Could not open ${fileName}`, { kind: 'error' });
      return;
    }
    openApp(TEXT_OPENER_APP_ID, appDef.name, appDef.icon, {
      windowTitle: fileName,
      fileName,
      openSourcePath: pathSegments.join('/'),
      importFile: event.detail?.importToTexture === true,
      allowMultiple: true,
    });
  }

  // Every app a file route names: the static table (file-routes.json) and the installed packages' `opens`.
  const isMediaAppId = (appId) => [...fileRoutes.routes, ...PACKAGE_MEDIA_ROUTES].some((route) => route.appId === appId);

  function handleOpenMediaFile(event) {
    if (!desktopReady) {
      showToast('Desktop is still connecting');
      return;
    }

    const detail = event.detail || {};
    const appId = normalizeAppId(detail.appId || '');
    // A package's `opens` routes its file types to its own id (PDF and EPUB to
    // 'reader'), so every app id the package routes name is accepted with the
    // static media apps, and so is any app Open with lists for this file.
    const fileName = detail.fileName || (detail.pathSegments || []).slice(-1)[0] || '';
    if (!isMediaAppId(appId) && !(fileName && canOpenWith(appId, fileName))) {
      showToast(`Could not open ${detail.fileName || 'media file'}`);
      return;
    }

    openApp(appId, detail.fileName || appId, getAppIcon(appId), {
      windowTitle: detail.fileName || appId,
      fileName: detail.fileName || '',
      filePath: detail.filePath || (detail.pathSegments || []).join('/'),
      mediaType: detail.mediaType || '',
      appHint: appId,
      openedWith: detail.openedWith === 'choice' ? 'choice' : 'default',
      preview: !authenticated,
      allowMultiple: true,
    });
    showToast(`Opened ${detail.fileName || appId}`);
  }

  function handleIconPositionsChanged() {
    scheduleSave();
  }

  function handleResetDesktop() {
    if (!authenticated) {
      requestAuth({ kind: 'reset_desktop' });
      return;
    }
    setWindows([], '');
    setIconPositions(getDefaultIconPositions());
    scheduleSave();
    showToast('Desktop layout reset');
  }

  function handleOpenComputeMonitor() {
    openApp('compute-monitor', 'Compute Monitor', getAppIcon('compute-monitor'), {
      windowTitle: 'Compute Monitor',
    });
  }

  function handleShowDesktopOverview() {
    refreshOverviewViewport();
    desktopOverviewOpen = true;
  }

  function handleShowDesktop() {
    toggleShowDesktop();
  }

  function handleCloseDesktopOverview() {
    desktopOverviewOpen = false;
  }

  function handleOverviewFocusWindow(event) {
    const windowId = event.detail?.windowId || '';
    if (!windowId) return;
    clearWindowRestoreSuspension(windowId);
    focusWindow(windowId);
    desktopOverviewOpen = false;
    scheduleSave();
  }

  function handleOverviewMinimizeWindow(event) {
    const windowId = event.detail?.windowId || '';
    if (!windowId) return;
    minimizeWindow(windowId);
    scheduleSave();
  }

  function handleOverviewCloseWindow(event) {
    const windowId = event.detail?.windowId || '';
    if (!windowId) return;
    closeWindow(windowId);
    settleCrashWindows([windowId]);
    scheduleSave();
  }

  function handleOverviewSuspendWindow(event) {
    const windowId = event.detail?.windowId || '';
    if (!windowId) return;
    const suspended = suspendWindowBody(windowId);
    if (suspended) {
      showToast('Window suspended');
      scheduleSave();
    }
  }

  function handleOverviewSuspendBackground() {
    const count = suspendBackgroundHeavyWindows($activeWindowId);
    showToast(count > 0 ? `Suspended ${count} background app${count === 1 ? '' : 's'}` : 'No background apps to suspend');
    if (count > 0) scheduleSave();
  }

  function handleOverviewOpenComputeMonitor() {
    handleOpenComputeMonitor();
    desktopOverviewOpen = false;
  }

  async function handleOverviewKeepActiveOnly(event) {
    desktopOverviewOpen = false;
    await handleKeepWindowOnly(event);
  }

  async function handleOverviewClearSavedWindows() {
    desktopOverviewOpen = false;
    await handleClearDesktopWindows();
  }

  async function handleClearDesktopWindows() {
    if (!authenticated) {
      requestAuth({ kind: 'reset_desktop' });
      return;
    }
    try {
      await persistWindowSet([], '');
      showToast('Saved desktop windows cleared');
    } catch (err) {
      if (err instanceof AuthRequiredError) {
        dispatch('authexpired');
        return;
      }
      showToast('Could not clear saved windows', { kind: 'error' });
    }
  }

  async function handleKeepWindowOnly(event) {
    if (!authenticated) {
      requestAuth({ kind: 'reset_desktop' });
      return;
    }
    const targetWindowId = event.detail?.windowId || '';
    const targetWindow = windowsSnapshot().find((win) => win.windowId === targetWindowId);
    if (!targetWindow) {
      showToast('Could not find the selected window', { kind: 'error' });
      return;
    }
    const keptWindow = {
      ...targetWindow,
      mode: targetWindow.mode === 'minimized' ? 'normal' : targetWindow.mode,
      restoreSuspended: false,
    };
    try {
      await persistWindowSet([keptWindow], keptWindow.windowId);
      showToast('Saved desktop reduced to one window');
    } catch (err) {
      if (err instanceof AuthRequiredError) {
        dispatch('authexpired');
        return;
      }
      showToast('Could not update saved windows', { kind: 'error' });
    }
  }

  // Notifications go through the notification.post pipeline; the
  // notifications.host surface (or the last resort) shows them (H4).
  function showToast(message, options = {}) {
    void postNotification(String(message ?? ''), { kind: options.kind, durationMs: options.durationMs });
  }

  // ---- Desktop context menu (owner, 2026-11-09: the desktop itself offers
  // "edit the background and theme", opening Settings on its Appearance tab) ----
  // Windows sit inside the desktop area, so the menu is offered only when the
  // press landed on the empty desktop (not a window, an icon or the prompt).
  let desktopMenuTarget = null;
  function noteDesktopMenuTarget(event) {
    desktopMenuTarget = event.target;
  }
  function onEmptyDesktop(target) {
    if (!(target instanceof Element)) return false;
    return !target.closest('[data-window], [data-desktop-icon], button, a, input, textarea, select, [data-context-menu-bound]:not([data-desktop-windows])');
  }
  function openSettingsOn(tab) {
    handleLaunchApp({ detail: { appId: 'settings', appContext: { settingsTab: tab, settingsTabSeq: Date.now() } } });
  }
  function desktopMenuItems() {
    if (!authenticated || !onEmptyDesktop(desktopMenuTarget)) return [];
    return [
      { id: 'change-background', label: 'Change background…', onSelect: () => openSettingsOn('appearance') },
      { id: 'change-theme', label: 'Change theme…', onSelect: () => openSettingsOn('appearance') },
      // The coverage fallback's desktop actions (context-coverage.ts) stay on the empty desktop.
      { id: 'show-desktop', label: 'Show desktop', onSelect: () => handleShowDesktop() },
      { id: 'overview', label: 'Window overview', onSelect: () => handleShowDesktopOverview() },
      { id: 'launcher', label: 'Launcher', onSelect: () => toggleLauncher() },
    ];
  }

  // ---- Lifecycle ----

  // The SDK's shell functions (lib/shell-services.ts) act through these.
  const unbindShellHost = bindShellHost({
    toast: (message, options) => showToast(message, options),
    requireAuth: (request) => requestAuth(request),
    sessionExpired: () => dispatch('authexpired'),
    openApp: (appId, context) => {
      const { appName, icon, appContext, ...rest } = context || {};
      handleLaunchApp({ detail: { appId, appName, icon, appContext: appContext || rest } });
    },
    openTextFile: (detail) => handleOpenTextFile({ detail }),
    openMediaFile: (detail) => handleOpenMediaFile({ detail }),
    setAppContext: (change) => handleWindowAppContextChange({ detail: change }),
    listWindows: () => windowsSnapshot()
      .filter((win) => win.mode !== 'closed')
      .map((win) => ({
        windowId: win.windowId,
        appId: win.appId,
        title: win.title || '',
        mode: win.mode,
        focused: win.windowId === $activeWindowId,
      })),
    closeOtherWindows: (keepId) => (keepId ? handleKeepWindowOnly({ detail: { windowId: keepId } }) : handleClearDesktopWindows()),
    resetDesktop: () => handleResetDesktop(),
    windowAction: (windowId, action) => handleTrayWindowAction({ detail: { windowId, action } }),
    showOverview: () => handleShowDesktopOverview(),
    showDesktop: () => handleShowDesktop(),
    logout: () => handleLogout(),
    prepareAccountSwitch: async (options = {}) => {
      const sessionEpoch = layoutSessionEpoch;
      const authAtEntry = authenticated;
      let discard = false;
      if (options?.deliberate === true) {
        const decision = await waitAndDecideDeliberateExit({
          slot: layoutSaveSlot,
          isBlocked: hasBlockedDirtyLayout,
          openChoice: (reason) => openLayoutExitChoice(
            'account-switch-confirm',
            reason === 'timeout'
              ? 'A desktop layout save is still in progress and your latest layout may not be saved. Stay to keep this tab, or switch accounts and discard.'
              : 'Unsaved desktop layout changes cannot be saved. Stay to keep them, or switch accounts and discard them.',
          ),
          isCurrent: () => layoutSessionEpoch === sessionEpoch && authenticated === authAtEntry,
        });
        if (decision === 'aborted') throw new Error('Account switch cancelled: session changed');
        if (decision === 'stay') throw new Error('Account switch cancelled: unsaved desktop layout changes');
        if (decision === 'discard') {
          discard = true;
          suppressActiveLayoutSaveForDiscard();
        }
      }
      const prepareId = beginLayoutSwitchPrepare();
      if (!discard) {
        sendCapturedOutgoingLayoutBestEffort();
        await waitForLayoutSaveToSettle(layoutSaveSlot, { timeoutMs: 750 });
        if (layoutSessionEpoch !== sessionEpoch || authenticated !== authAtEntry) {
          cancelLayoutSwitchPrepare(prepareId);
          throw new Error('Account switch cancelled: session changed');
        }
      }
      return { cancel: () => cancelLayoutSwitchPrepare(prepareId, { discardRequested: discard }) };
    },
    submitPrompt: (text, options) => handlePromptSubmit({ detail: { text, ...options } }),
  });
  // Commands and shortcuts (services/commands.ts): the shell captures keydown once,
  // and a declarative command acts through these.
  $: commands.setContext('window.app', ($windows.find((win) => win.windowId === $activeWindowId) || {}).appId || '');
  // The overview is a surface package; whether it is open is the host's, so
  // Escape closing it is a core command live while it is open.
  $: commands.setContext('overview.open', desktopReady && desktopOverviewOpen);
  const removeOverviewCommand = [
    commands.registerCommand(
      { id: 'core.closeOverview', title: 'Close Desktop Overview', scope: 'global', run: { handler: true }, when: 'overview.open' },
      'core',
      () => handleCloseDesktopOverview(),
    ),
    commands.registerKeybinding({ key: 'Escape', command: 'core.closeOverview', allowInInput: true }, 'core'),
    // Cmd/Ctrl+K opens the desk: a core command on a locked key, the host's
    // whichever prompt surface draws the desk button.
    commands.registerCommand(
      { id: 'core.toggleDesk', title: 'Open the desk', scope: 'global', run: { handler: true } },
      'core',
      () => toggleLauncher(),
    ),
    commands.registerKeybinding({ key: 'Mod+K', command: 'core.toggleDesk', allowInInput: true }, 'core'),
    // The recovery entry: the host's own, so a broken surface package cannot hide it.
    commands.registerCommand(
      { id: 'core.openRecovery', title: 'Open shell recovery', scope: 'global', run: { handler: true } },
      'core',
      () => openRecovery(),
    ),
    commands.registerKeybinding({ key: 'Mod+Alt+R', command: 'core.openRecovery', allowInInput: true }, 'core'),
  ];
  function openRecovery() {
    setLauncherOpen(false);
    recoveryRows = describeRecovery();
    recoveryOpen = true;
  }
  $: if (recoveryOpen && $activeSurfaces) recoveryRows = describeRecovery();
  async function restoreDefaultSurface(name) {
    try {
      await restoreSurfacePackage(name);
      showToast(`Restored ${name}`);
    } catch (err) {
      showToast(`Could not restore ${name}: ${err?.message || err}`, { kind: 'error' });
    }
    recoveryRows = describeRecovery();
  }
  // The prompt bar's target: the focused window's app agent and object (H3).
  $: promptTarget = promptTargetFor($windows, $activeWindowId, { authenticated });
  // registryRevision: installed packages join the launcher at run time.
  $: launcherApps = launcherAppsAt($registryRevision);
  function launcherAppsAt(_revision) {
    return LAUNCHER_APPS.map((app) => ({ id: app.id, name: app.name, icon: app.icon, description: app.description }));
  }
  const desktopIconApps = DESKTOP_ICON_APPS.map((app) => ({ id: app.id, name: app.name, icon: app.icon }));
  const removeKeyCapture = installKeyCapture();
  const unbindCommandActions = bindCommandActions({
    openApp: (app) => handleLaunchApp({ detail: { appId: app } }),
    openFile: (path) => shellOpenFile(path),
    copyText: (text, label) => void shellCopyText(text, label),
    setTheme: (theme) => { const result = setShellTheme(theme); if (!result.ok) showToast(`Could not apply the theme: ${result.errors[0] || theme}`, { kind: 'error' }); },
    toast: (message) => showToast(message),
  });
  const removeContextCoverage = installContextCoverage();
  onDestroy(() => {
    removeContextCoverage();
    unbindShellHost();
    promptSubmitter.dispose();
    removeOverviewCommand.forEach((remove) => remove());
    commands.setContext('overview.open', false);
    removeKeyCapture();
    unbindCommandActions();
  });

  // The desktop background: its own setting, never the theme's (desktop-background.ts).
  let backgroundPath = '';
  let backgroundFit = 'cover';
  $: backgroundStyle = backgroundLayerStyle(backgroundPath, backgroundFit);
  async function loadBackground() {
    backgroundPath = (await getSetting(BACKGROUND_KEY, BACKGROUND_SETTING_PKG)) ?? '';
    backgroundFit = (await getSetting(BACKGROUND_FIT_KEY, BACKGROUND_SETTING_PKG)) ?? 'cover';
  }
  // Re-read when the declaration arrives (package load order) and when sign-in changes.
  $: if ($settingSections || authenticated !== undefined) void loadBackground();
  const stopBackgroundPath = onSetting(BACKGROUND_KEY, (v) => { backgroundPath = v; }, BACKGROUND_SETTING_PKG);
  const stopBackgroundFit = onSetting(BACKGROUND_FIT_KEY, (v) => { backgroundFit = v; }, BACKGROUND_SETTING_PKG);
  onDestroy(() => { stopBackgroundPath(); stopBackgroundFit(); });

  onMount(() => {
    mounted = true;
    currentSessionId();
    installDriverInputListeners();
    refreshOverviewViewport();
    window.addEventListener('resize', refreshOverviewViewport);
    if (desktopAreaEl && typeof ResizeObserver !== 'undefined') {
      desktopAreaObserver = new ResizeObserver(() => {
        refreshOverviewViewport();
        refitPublicPreviewWindow();
      });
      desktopAreaObserver.observe(desktopAreaEl);
      const promptEl = desktopAreaEl.closest('[data-desktop]')?.querySelector('[data-prompt-surface]') || document.querySelector('[data-prompt-surface]');
      if (promptEl) desktopAreaObserver.observe(promptEl);
    }
    window.addEventListener('pagehide', handlePageHide);
    window.addEventListener('pageshow', handlePageShow);
    window.addEventListener('beforeunload', handleBeforeUnload);
    crashTicker = setInterval(crashTick, 1000);
    document.addEventListener('visibilitychange', handleVisibilityChange);
    lastAuthenticated = authenticated;
    stopChangelogWatch = startChangelogWatch(() => authenticated, (message) => showToast(message, { durationMs: 9000 }));
    // The boot recovery entry (?recovery=core, L4): the recovery surface opens at once.
    if (recoveryBoot) openRecovery();
    if (authenticated) {
      startAuthenticatedDesktop();
      // A page load with a live session mounts already signed in, so the
      // sign-in transition above never fires: read the installed set here too
      // (modularity check finding F1; docs/design/s12-runtime-install-build-2026-11-04.md).
      void refreshInstalledPackages();
      void loadProviderSelections();
    } else {
      enterPublicDesktop();
      // The prompt dock publishes its height after mount; fit the seeded
      // window to the settled box.
      void tick().then(() => requestAnimationFrame(refitPublicPreviewWindow));
    }

    // Subscribe to store changes for auto-save
    unsubscribeWindows = windows.subscribe(() => {
      if (stateLoaded && !applyingPersistedDesktopState) scheduleSave();
    });
    unsubscribeActive = activeWindowId.subscribe(() => {
      if (stateLoaded && !applyingPersistedDesktopState) scheduleSave();
    });
    unsubscribeIconPositions = iconPositions.subscribe(() => {
      if (stateLoaded && !applyingPersistedDesktopState) scheduleSave();
    });
  });

  onDestroy(() => {
    mounted = false;
    stopChangelogWatch();
    closeLayoutExitChoice();
    layoutSessionEpoch += 1;
    flushPendingKeepaliveNow();
    window.removeEventListener('resize', refreshOverviewViewport);
    desktopAreaObserver?.disconnect();
    window.removeEventListener('pagehide', handlePageHide);
    window.removeEventListener('pageshow', handlePageShow);
    window.removeEventListener('beforeunload', handleBeforeUnload);
    document.removeEventListener('visibilitychange', handleVisibilityChange);
    removeDriverInputListeners();
    closeLiveChannel();
    if (saveTimer) clearTimeout(saveTimer);
    if (crashTicker) clearInterval(crashTicker);
    resetCrashGuardState({ settle: true });
    if (unsubscribeWindows) unsubscribeWindows();
    if (unsubscribeActive) unsubscribeActive();
    if (unsubscribeIconPositions) unsubscribeIconPositions();
  });
</script>

<div
  class="desktop {desktopReady ? 'desktop-ready' : 'desktop-loading'}"
  data-desktop
  data-shell
  data-authenticated={authenticated}
  data-desktop-ready={desktopReady}
  data-desktop-dirty={desktopLocalDirty ? 'true' : 'false'}
  data-desktop-background={backgroundStyle ? 'image' : 'theme'}
>
  {#if backgroundStyle}
    <div class="desktop-background" data-desktop-background-layer style={backgroundStyle} aria-hidden="true"></div>
  {/if}
  <!-- Desktop surface (floating icons + windows, full viewport width) -->
  <!-- svelte-ignore a11y-no-static-element-interactions -->
  <div
    class="desktop-area {desktopReady ? 'state-loaded' : 'state-loading'}"
    bind:this={desktopAreaEl}
    data-desktop-windows
    on:contextmenu|capture={noteDesktopMenuTarget}
    on:pointerdown|capture={noteDesktopMenuTarget}
    use:contextMenu={{ label: 'Desktop actions', items: desktopMenuItems }}
  >
    {#if layoutNoticeKind}
      <div class="desktop-layout-notice" data-desktop-layout-notice data-desktop-layout-notice-kind={layoutNoticeKind} role="status" aria-live="polite">
        <p>{layoutNoticeMessage || 'Desktop layout notice'}</p>
        <div class="desktop-layout-notice-actions">
          {#if layoutNoticeKind === 'boot-failed' || layoutNoticeKind === 'unconfirmed'}
            <button type="button" data-desktop-layout-retry on:click={handleLayoutRetry}>Retry</button>
          {/if}
          <button type="button" data-desktop-layout-reload on:click={handleLayoutReloadClick}>Reload saved layout</button>
        </div>
        {#if layoutDiscardConfirm}
          <div class="desktop-layout-discard-confirm" data-desktop-layout-discard-confirm>
            <p>Discard unsaved desktop layout changes and reload the saved layout?</p>
            <button type="button" data-desktop-layout-confirm-discard on:click={handleLayoutConfirmDiscard}>Discard and reload</button>
            <button type="button" data-desktop-layout-cancel-discard on:click={handleLayoutCancelDiscard}>Cancel</button>
          </div>
        {/if}
      </div>
    {/if}
    <!--
      Ambient constellation behind the plane. Atmosphere, not content: it is
      dimmed in desktop-motion.css, is never interactive, and adds no DOM
      that a test could mistake for a window. The signed-out preview is where
      it earns its keep — it is the first signal that this is a running
      machine and not a screenshot.
    -->
    <div data-desktop-ambient-field aria-hidden="true">
      <ChoirField density="ambient" />
    </div>

    <!-- Floating desktop icons (z-index below windows) -->
    <ShellSlot
      name="desktop.icons"
      props={{ apps: desktopIconApps, positions: $iconPositions, selected: $selectedIconId, authenticated }}
      on={{
        move: (event) => moveIcon(event.detail.appId, event.detail.x, event.detail.y),
        arrange: (event) => setIconPositions(event.detail.positions || {}),
        select: (event) => selectedIconId.set(event.detail?.appId || ''),
        saved: handleIconPositionsChanged,
      }}
    />

    <!-- Floating windows (rendered on top of icons) -->
    {#if desktopReady && (!authenticated || crashGateOpen)}
      {#if restoreRecovery}
        <section class="desktop-recovery" data-desktop-recovery role="status" aria-live="polite">
          <div>
            <p class="recovery-kicker">Desktop recovery</p>
            <h2>Saved windows are paused</h2>
            {#if restoreRecovery.reason === 'crash'}
              <p data-desktop-recovery-crash>
                The page stopped before the desktop finished opening last time, and it is not known which window was
                the cause. {restoreRecovery.visibleCount} saved {restoreRecovery.visibleCount === 1 ? 'window is' : 'windows are'} waiting.
              </p>
            {:else}
              <p>
                {restoreRecovery.visibleCount} visible windows, including {restoreRecovery.heavyCount} heavy app windows, were saved for this computer.
                Loading them all at once can crash mobile Safari.
              </p>
            {/if}
            {#if restoreRecovery.topWindowTitle}
              <p class="recovery-top-window">
                Top saved window: <strong>{restoreRecovery.topWindowTitle}</strong>
              </p>
            {/if}
            {#if restoreRecoveryStatus}
              <p class="recovery-status" role="alert">{restoreRecoveryStatus}</p>
            {/if}
          </div>
          <div class="recovery-actions">
            <button
              type="button"
              class="recovery-primary"
              data-desktop-recovery-clear
              disabled={restoreRecoverySaving}
              on:click={handleClearRestoredWindows}
            >
              Clear saved windows
            </button>
            <button
              type="button"
              data-desktop-recovery-keep-top
              disabled={restoreRecoverySaving}
              on:click={handleKeepTopRestoredWindow}
            >
              Keep top window only
            </button>
            <button
              type="button"
              data-desktop-recovery-restore-all
              disabled={restoreRecoverySaving}
              on:click={handleRestoreAllWindows}
            >
              Restore all anyway
            </button>
          </div>
        </section>
      {/if}
      {#each $windows as win (win.windowId)}
        {#if win.mode !== 'closed' && win.mode !== 'hidden'}
          {@const holdCount = crashHoldFor(win, $crashHeldMap, $crashReopened)}
          <FloatingWindow
            windowId={win.windowId}
            appId={win.appId}
            title={win.title}
            x={win.x}
            y={win.y}
            width={win.width}
            height={win.height}
            mode={win.mode}
            zIndex={win.zIndex}
            active={win.windowId === $activeWindowId}
            restoredGeometry={win.restoredGeometry}
            overviewOpen={desktopOverviewOpen}
            overviewPreviewState={getOverviewPreviewState(win, overviewPreviewDecisions[win.windowId])}
            overviewPreviewStyle={getOverviewPreviewStyle(win, overviewPreviewDecisions[win.windowId])}
            on:close={handleWindowClose}
            on:focus={handleWindowFocus}
            on:minimize={handleWindowMinimize}
            on:maximize={handleWindowMaximize}
            on:restore={handleWindowRestore}
            on:move={handleWindowMove}
            on:resize={handleWindowResize}
          >
            {#if holdCount}
              <div class="app-content suspended-app-content" data-crash-held data-crash-held-count={holdCount} data-suspended-app-id={win.appId}>
                <div class="crash-held">
                  <p class="crash-held-text">
                    <strong>{win.title}</strong> was still opening when the page was reloaded or stopped, so it has not been opened again.
                    {#if crashSteps[win.windowId]}
                      It stopped while: {crashSteps[win.windowId]}.
                    {/if}
                    {#if holdCount >= HOLD_CLOSE_FIRST_AFTER}
                      It has now stopped the page {holdCount} times in a row. Closing it is the safer choice.
                    {/if}
                  </p>
                  <p class="crash-held-actions">
                    {#if holdCount >= HOLD_CLOSE_FIRST_AFTER}
                      <button type="button" data-crash-held-close on:click={() => handleCloseCrashHeld(win.windowId)}>Close</button>
                      <button type="button" data-crash-held-reopen on:click={() => handleReopenCrashHeld(win.windowId)}>Reopen</button>
                    {:else}
                      <button type="button" data-crash-held-reopen on:click={() => handleReopenCrashHeld(win.windowId)}>Reopen</button>
                      <button type="button" data-crash-held-close on:click={() => handleCloseCrashHeld(win.windowId)}>Close</button>
                    {/if}
                  </p>
                </div>
              </div>
            {:else if isWindowAppBodySuspended(win)}
              <div class="app-content suspended-app-content" data-suspended-app data-suspended-app-id={win.appId}>
                <div class="suspended-card">
                  <p class="suspended-kicker">Paused restore</p>
                  <h2>{win.title}</h2>
                  <p>This heavy app window is suspended until it is raised, so the desktop can recover without mounting every saved app at once.</p>
                  <button type="button" on:click={() => handleWindowFocus({ detail: { windowId: win.windowId } })}>Resume app</button>
                </div>
              </div>
            {:else}
              <AppHost
                {win}
                {currentUser}
                {authenticated}
                {theme}
              />
            {/if}
          </FloatingWindow>
        {/if}
      {/each}
    {/if}

    <ShellSlot
      name="overview"
      enabled={desktopReady && desktopOverviewOpen}
      props={{ windows: $windows, activeWindowId: $activeWindowId, authenticated, previewDecisions: overviewPreviewDecisions }}
      on={{
        close: handleCloseDesktopOverview,
        focuswindow: handleOverviewFocusWindow,
        minimizewindow: handleOverviewMinimizeWindow,
        closewindow: handleOverviewCloseWindow,
        suspendwindow: handleOverviewSuspendWindow,
        suspendbackground: handleOverviewSuspendBackground,
        opencomputemonitor: handleOverviewOpenComputeMonitor,
        keepactiveonly: handleOverviewKeepActiveOnly,
        clearsavedwindows: handleOverviewClearSavedWindows,
      }}
    >
      <LastResort kind="overview" windows={$windows} on:close={handleCloseDesktopOverview} on:focus={handleOverviewFocusWindow} />
    </ShellSlot>
  </div>

  {#if authenticated && !desktopReady}
    <div class="boot-console" data-boot-console aria-live="polite" role="status">
      <div class="boot-console-header">
        <span>CHOIR BIOS</span>
        <span>{bootstrapError || 'VM bootstrap'}</span>
      </div>
      <div class="boot-lines" data-boot-lines>
        {#each bootLines as line (line.id)}
          <div class="boot-line" class:warn={line.kind === 'warn'} class:error={line.kind === 'error'} data-boot-line>
            <span class="boot-time">{line.elapsed}</span>
            <span class="boot-message">{line.message}</span>
          </div>
        {/each}
        <div class="boot-line boot-cursor" data-boot-cursor>
          <span class="boot-time">..</span>
          <span class="boot-message">_</span>
        </div>
      </div>
    </div>
  {/if}

  {#if recoveryOpen}
    <LastResort kind="recovery" rows={recoveryRows} {recoveryBoot} on:close={() => (recoveryOpen = false)} on:restore={(event) => restoreDefaultSurface(event.detail.name)} />
  {/if}

  <ShellSlot name="notifications.host" props={{ notifications: $notifications }} on={{ dismiss: (event) => dismissNotification(event.detail?.id) }}>
    <LastResort kind="notifications" notifications={$notifications} on:dismiss={(event) => dismissNotification(event.detail.id)} />
  </ShellSlot>

  <ShellSlot
    name="launcher"
    enabled={$launcherState.open}
    props={{ placement: promptSurfacePlacement, apps: launcherApps, openCount: $openWindowList.length, authenticated, currentUser, showDesktopActive: $showDesktopMode }}
    on={{ close: (event) => setLauncherOpen(false, { restoreFocus: event.detail?.restoreFocus !== false }) }}
  >
    <LastResort
      kind="launcher"
      apps={launcherApps}
      on:close={() => setLauncherOpen(false, { restoreFocus: true })}
      on:recovery={() => openRecovery()}
      on:launch={(event) => { setLauncherOpen(false); handleLaunchApp({ detail: { appId: event.detail.app.id, appName: event.detail.app.name, icon: event.detail.app.icon } }); }}
    />
  </ShellSlot>

  <!-- The prompt bar: a surface package of the prompt slot (H3); the host keeps a last-resort field. -->
  <ShellSlot
    name="prompt"
    props={{
      authenticated,
      placement: promptSurfacePlacement,
      promptDisabled: !desktopReady,
      promptPlaceholder,
      promptStatus,
      promptRouting,
      liveStatus: $liveStatus,
      launcherOpen: $launcherState.open,
      launcherRestoreFocus: $launcherState.restoreFocus,
      target: promptTarget,
      route: promptRoute,
    }}
    on={{
      promptsubmit: handlePromptSubmit,
      windowaction: handleTrayWindowAction,
      launcher: (event) => setLauncherOpen(!!event.detail?.open, { restoreFocus: !!event.detail?.restoreFocus }),
    }}
  >
    <LastResort
      kind="prompt"
      disabled={!desktopReady}
      on:submit={(event) => handlePromptSubmit({ detail: { text: event.detail.text, focus: null } })}
      on:apps={() => toggleLauncher()}
    />
  </ShellSlot>
  <ModalHost />
  {#if authenticated && desktopReady && bootstrapData?.computer_id}
    <UpdateChip computerId={bootstrapData.computer_id} liveStatus={$liveStatus} />
  {/if}
</div>

<style>
  .desktop {
    display: flex;
    flex-direction: column;
    height: 100dvh;
    min-height: 100dvh;
    background: var(--choir-bg);
    overflow: hidden;
  }

  .desktop {
    position: relative;
  }

  /* The owner's background image: over the theme's bg (the letterbox colour and
     fallback), under the icons and windows. See desktop-background.ts. */
  .desktop-background {
    position: absolute;
    inset: 0;
    z-index: 0;
    pointer-events: none;
    background-color: var(--choir-bg);
  }

  .desktop.desktop-loading {
    visibility: hidden;
  }

  .desktop.desktop-loading :global(.prompt-surface),
  .desktop.desktop-loading :global(.desk-sheet),
  .desktop.desktop-loading .boot-console {
    visibility: visible;
  }

  .desktop.desktop-ready {
    visibility: visible;
  }

  /* Desktop area (window container) — full viewport width, no left rail */
  .desktop-area {
    flex: 1;
    position: relative;
    overflow: hidden;
    height: 100dvh;
    padding-block-start: var(--choir-prompt-surface-top-offset, 0px);
    padding-block-end: var(--choir-prompt-surface-bottom-offset, 64px);
  }

  /* Prevent flash of empty desktop while state loads (VAL-SHELL-022) */
  .desktop-area.state-loading {
    visibility: hidden;
  }

  .desktop-area.state-loaded {
    visibility: visible;
  }

  .boot-console {
    position: fixed;
    left: clamp(16px, 6vw, 72px);
    right: clamp(16px, 6vw, 72px);
    bottom: calc(var(--choir-prompt-surface-bottom-offset, 64px) + 24px);
    max-width: 760px;
    border: 0;
    border-radius: var(--choir-radius-panel, 26px);
    background: var(--choir-state-selected);
    box-shadow: 0 20px 60px color-mix(in srgb, var(--choir-shadow-color) 38%, transparent);
    color: var(--choir-status-success);
    font-family: ui-monospace, SFMono-Regular, Menlo, Consolas, monospace;
    z-index: 90;
  }

  .boot-console-header {
    display: flex;
    justify-content: space-between;
    gap: 1rem;
    box-shadow: 0 16px 32px color-mix(in srgb, var(--choir-shadow-color) 18%, transparent);
    padding: 0.65rem 0.8rem;
    color: var(--choir-text-accent);
    font-size: 0.72rem;
    font-weight: 800;
    text-transform: uppercase;
  }

  .boot-lines {
    display: grid;
    gap: 0.35rem;
    padding: 0.75rem 0.8rem 0.85rem;
  }

  .boot-line {
    display: grid;
    grid-template-columns: 3rem minmax(0, 1fr);
    gap: 0.6rem;
    align-items: baseline;
    min-width: 0;
    color: var(--choir-status-success);
    font-size: 0.8rem;
    line-height: 1.35;
  }

  .boot-line.warn {
    color: var(--choir-status-warning);
  }

  .boot-line.error {
    color: var(--choir-status-danger);
  }

  .boot-time {
    color: var(--choir-text-accent);
    font-size: 0.72rem;
  }

  .boot-message {
    overflow-wrap: anywhere;
  }

  .boot-cursor .boot-message {
    animation: boot-cursor-blink 1s steps(2, start) infinite;
  }

  @keyframes boot-cursor-blink {
    0%, 45% { opacity: 1; }
    46%, 100% { opacity: 0; }
  }

  .desktop-layout-notice {
    position: fixed;
    left: 50%;
    bottom: calc(var(--choir-prompt-surface-bottom-offset, 64px) + 16px);
    transform: translateX(-50%);
    z-index: 60;
    display: grid;
    gap: 0.5rem;
    max-width: min(32rem, calc(100vw - 24px));
    padding: 0.75rem 0.9rem;
    border-radius: var(--choir-radius-panel, 18px);
    background: var(--choir-surface-panel, #1f1f1f);
    color: var(--choir-text-primary, #fff);
    box-shadow: 0 8px 28px rgba(0, 0, 0, 0.28);
    pointer-events: none;
  }

  .desktop-layout-notice p {
    margin: 0;
    font-size: 0.82rem;
    line-height: 1.4;
  }

  .desktop-layout-notice-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.5rem;
    align-items: center;
  }

  .desktop-layout-discard-confirm {
    display: grid;
    gap: 0.4rem;
  }

  .desktop-layout-notice button {
    pointer-events: auto;
    min-height: 2.1rem;
    border: 0;
    border-radius: var(--choir-radius-control-sm, 12px);
    background: var(--choir-state-selected, #333);
    color: var(--choir-text-accent, #fff);
    cursor: pointer;
    font: inherit;
    font-size: 0.78rem;
    font-weight: 800;
    padding: 0.4rem 0.65rem;
  }

  .desktop-recovery {
    position: absolute;
    left: clamp(14px, 5vw, 56px);
    top: clamp(14px, 5vw, 56px);
    width: min(520px, calc(100vw - 28px));
    display: grid;
    gap: 1rem;
    padding: 1.1rem;
    border: 0;
    border-radius: var(--choir-radius-panel, 26px);
    background: var(--choir-state-selected);
    box-shadow: 0 28px 70px color-mix(in srgb, var(--choir-shadow-color) 42%, transparent), 0 0 48px var(--choir-state-active-glow);
    color: var(--choir-text-accent);
    z-index: 85;
  }

  .desktop-recovery h2,
  .desktop-recovery p {
    margin: 0;
  }

  .desktop-recovery h2 {
    margin-top: 0.2rem;
    font-size: clamp(1.2rem, 4vw, 1.55rem);
    letter-spacing: 0;
  }

  .desktop-recovery p {
    color: var(--choir-text-accent);
    line-height: 1.45;
  }

  .recovery-kicker {
    color: var(--choir-text-accent) !important;
    font-size: 0.72rem;
    font-weight: 800;
    letter-spacing: 0.12em;
    text-transform: uppercase;
  }

  .recovery-top-window {
    margin-top: 0.7rem !important;
    color: var(--choir-text-accent) !important;
  }

  .recovery-status {
    margin-top: 0.7rem !important;
    color: var(--choir-status-danger) !important;
  }

  .recovery-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 0.55rem;
  }

  .recovery-actions button {
    min-height: 40px;
    border: 0;
    border-radius: var(--choir-radius-control-sm, 14px);
    background: var(--choir-state-selected);
    color: var(--choir-text-accent);
    padding: 0.55rem 0.78rem;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 750;
    cursor: pointer;
  }

  .recovery-actions button:hover {
    box-shadow: 0 14px 34px var(--choir-state-active-glow);
    background: var(--choir-state-selected);
  }

  .recovery-actions button:disabled {
    cursor: wait;
    opacity: 0.58;
  }

  .recovery-actions .recovery-primary {
    background: var(--choir-state-selected);
    color: var(--choir-text-accent);
  }

  .suspended-app-content {
    align-items: center;
    justify-content: center;
    background: var(--choir-surface-pane);
  }

  .crash-held {
    max-width: 28rem;
    display: grid;
    gap: 0.75rem;
    padding: 1rem;
    color: var(--choir-text-primary);
  }

  .crash-held p {
    margin: 0;
    line-height: 1.5;
  }

  .crash-held-actions {
    display: flex;
    gap: 1.25rem;
  }

  .crash-held-actions button {
    min-height: 2.35rem;
    border: 0;
    background: none;
    color: var(--choir-text-accent);
    cursor: pointer;
    font: inherit;
    font-weight: 800;
    padding: 0;
  }

  .suspended-card {
    max-width: 28rem;
    display: grid;
    gap: 0.65rem;
    border: 0;
    border-radius: var(--choir-radius-panel, 26px);
    background: var(--choir-state-selected);
    padding: 1rem;
    color: var(--choir-text-accent);
  }

  .suspended-card h2,
  .suspended-card p {
    margin: 0;
  }

  .suspended-card h2 {
    font-size: 1.1rem;
    letter-spacing: 0;
  }

  .suspended-card p {
    color: var(--choir-text-accent);
    line-height: 1.45;
  }

  .suspended-kicker {
    color: var(--choir-status-warning) !important;
    font-size: 0.7rem;
    font-weight: 850;
    letter-spacing: 0.12em;
    text-transform: uppercase;
  }

  .suspended-card button {
    justify-self: start;
    min-height: 2.35rem;
    border: 0;
    border-radius: var(--choir-radius-control-sm, 14px);
    background: var(--choir-state-selected);
    color: var(--choir-text-accent);
    cursor: pointer;
    font: inherit;
    font-size: 0.82rem;
    font-weight: 800;
    padding: 0.5rem 0.72rem;
  }

  @media (max-width: 768px) {
    .boot-console {
      left: 12px;
      right: 12px;
      bottom: calc(var(--choir-prompt-surface-bottom-offset, 64px) + 12px);
    }

    .boot-console-header {
      font-size: 0.66rem;
      padding: 0.55rem 0.65rem;
    }

    .boot-lines {
      padding: 0.65rem;
    }

    .boot-line {
      grid-template-columns: 2.65rem minmax(0, 1fr);
      font-size: 0.72rem;
    }
  }
</style>
