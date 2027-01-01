import {test,expect} from 'bun:test'
import {readFileSync} from 'node:fs'
const contract=readFileSync(new URL('./app.contract',import.meta.url),'utf8')
test('the prompt and full height vertical radio scroll are shared',()=>{
  expect(contract).toMatch(/if !trayOpen:\n +textarea .*testId="ask-draft"/)
  expect(contract).toMatch(/scroll .*id="radio-scroll".*height="100%".*overflow-y="auto"/)
})
test('private reads and directory discovery can issue Exact HTTP',()=>{
  for(const name of ['openWorkspace','findShows'])expect(contract).toMatch(new RegExp('send \\w+ = '+name+'\\('))
  for(const line of contract.split('\n').filter(s=>/resource \w+ = (openWorkspace|findShows)\(/.test(s)))
    expect(line).toContain('when desktop &&')
})
test('signed shelves, transcripts and live desk use the same sent request path',()=>{
  for(const name of ['listVideos','computerPodcasts','showTranscript','deskReading'])
    expect(contract).toMatch(new RegExp('send \\w+ = '+name+'\\('))
})
test('Apple search is a public source outside the account transport',()=>{
  expect(contract).toContain('source searchDirectory(term: string)')
  expect(readFileSync(new URL('./stage-app.sh',import.meta.url),'utf8')).not.toContain('itunes.apple.com')
})
test('Ask works from the reader and failures settle for the current ticket',()=>{
  const ask=contract.slice(contract.indexOf('  action menuAskDocument:'),contract.indexOf('  action menuReloadStory:'))
  expect(ask).not.toContain('page.platform')
  expect(ask).toContain('focus("ask-draft")')
  expect(contract).toContain('failed(listingReply) ? blankLibrary(activeTicket)')
  expect(contract).toContain('draftOwner == currentOwner && !pending(account) ? draft')
})
test('anonymous text cannot block the next account and extraction is available without a browser viewer',()=>{
  expect(contract).toContain('draftOwner == "" && draft != "" && currentOwner != ""')
  expect(contract).toContain('if (web && directory || fileView) && fileMenuOpen && canAct:')
  expect(contract).toContain('if web:\n                button (ownDownload')
})
// Failure list for iOS blank Radio after story/shows navigation:
// 1. homeId took .at(0) while launchRadio pushed a newer home visit, leaving top(nav).id unbound on iOS UINavigationController.
// 2. home used `if homeId >= 0:` instead of keying its route mount on home.id like paper/reader/shows.
// 3. revealPlayer raised "home" without pushing home onto nav on compact phones.
// 4. routeWindow skipped syncing frontWindow to top(nav).name on compact phones when focusRequested was set.
test('home route tracks latest home visit, keys all stack visits, and keeps compact nav synced',()=>{
  expect(contract).toContain('derive homeId = match stack(nav).filter(entry => entry.name == "home").at(-1) { case some(home) => home.id, case none => -1 }')
  expect(contract).toContain('elif top(nav).name == "home" && stack(nav).filter(entry => entry.name == "home").length > 1:')
  expect(contract).toContain('for home in stack(nav).filter(entry => entry.name == "home") key=home.id:')
  expect(contract).toContain('if home.id == homeId:')
  expect(contract).toMatch(/scroll navigationKey=`\$\{home\.id\}` id="radio-scroll"/)
  expect(contract).toContain('box navigationKey=`${home.id}` position="absolute" inset=0 opacity=0 inert=true pointer-events="none" aria-hidden=true')
  expect(contract).toContain('box navigationKey=`${e.id}` position="absolute" inset=0 opacity=0 inert=true pointer-events="none" aria-hidden=true')
  const reveal=contract.slice(contract.indexOf('  action revealPlayer:'),contract.indexOf('  task revealPlayingVideo'))
  expect(reveal).toContain('if homeId < 0 || (!desktop && top(nav).name != "home"):')
  expect(reveal).toContain('nav = push(nav, path("home"))')
  const routeWin=contract.slice(contract.indexOf('  action routeWindow:'),contract.indexOf('  task routeChanged'))
  expect(routeWin).toContain('!desktop && (top(nav).name == "home" || top(nav).name == "paper" || top(nav).name == "reader" || top(nav).name == "shows")')
})

// Failure list for voice phrase pauses and iPhone thermal load:
// 1. SimplexMark ran every(frame, frameStep) forever when idle or playing, locking ProMotion
//    CADisplayLink at 120 Hz and burning CPU/GPU even while reading or paused.
// 2. MesmDeckVoice.swift and MesmDeckVoice.kt passed chunk-local (sIdx, sIdx == last) to
//    joinSentence, leaving untrimmed trailing + leading silence at every chunk boundary.
// 3. Provider.swift streamed Mesm chunks through AVQueuePlayer (separate AVPlayerItem per
//    2-3 sentence WAV), adding 150-400 ms inter-item silence gaps and multi-second batch stalls.
// 4. Native streaming synthesis ran unthrottled to EOF at 100% CPU even when buffered minutes
//    ahead or paused, heating the phone and triggering thermal throttling.
test('SimplexMark sleeps at 0 Hz when idle and avoids 120 Hz CADisplayLink during playback',()=>{
  const mark=contract.slice(contract.indexOf('component SimplexMark('),contract.indexOf('component DocumentFlow('))
  // Only hero launch splash uses every(frame, frameStep)
  expect(mark).toMatch(/task heroFrames when hero && !calm:\n +every\(frame, frameStep\)/)
  // Non-hero playing uses throttled timer (no 120 Hz frame wake), and idle stops after settling
  expect(mark).toContain('task playFrames when !hero && !calm && motion == "playing":')
  expect(mark).toContain('every(50, frameStep)')
  expect(mark).toContain('task settleFrames when !hero && (calm || motion != "playing") && tick - since < 550:')
  expect(mark).toContain('every(33, frameStep)')
  // Idle settles to rest instead of swaying indefinitely
  expect(contract).toContain('m == "working" || m == "playing" || m == "listening" ? tPhrase(ph)')
})

test('iOS streaming voice uses gapless AVAudioEngine, sentence-level segments, global joins, and backpressure',()=>{
  const provider=readFileSync(new URL('./deck/apple/Provider.swift',import.meta.url),'utf8')
  const voiceSwift=readFileSync(new URL('./deck/apple/MesmDeckVoice.swift',import.meta.url),'utf8')
  const voiceKt=readFileSync(new URL('./deck/android/MesmDeckVoice.kt',import.meta.url),'utf8')
  const deckKt=readFileSync(new URL('./deck/android/Deck.kt',import.meta.url),'utf8')

  // iOS gapless AVAudioEngine + AVAudioPlayerNode + AVAudioUnitTimePitch (no AVQueuePlayer for streaming speech)
  expect(provider).toContain('AVAudioEngine')
  expect(provider).toContain('AVAudioPlayerNode')
  expect(provider).toContain('AVAudioUnitTimePitch')
  expect(provider).not.toContain('AVQueuePlayer')
  expect(provider).toContain('AVAudioEngineConfigurationChange')
  expect(provider).toContain('mediaServicesWereResetNotification')
  expect(provider).toContain('MPNowPlayingInfoCenter.default().playbackState')

  // Global sentence boundaries in joinSentence (no double-silence at chunk seams)
  expect(voiceSwift).toContain('sentenceIndex:')
  expect(voiceSwift).toContain('totalSentences:')
  expect(voiceKt).toContain('globalSentenceIndex')

  // Sliding-window backpressure & pause gating on both iOS and Android
  expect(voiceSwift).toContain('waitForDemand')
  expect(provider).toContain('streamNeedsMoreAudio')
  expect(voiceKt).toContain('waitForDemand')
  expect(deckKt).toContain('waitForStreamDemand')

  // Mesm pump checks completion before sleeping 5ms
  const pump=voiceSwift.slice(voiceSwift.indexOf('private func pump('),voiceSwift.indexOf('private func synthSentenceOnThread('))
  expect(pump.indexOf('__mesmBusy')).toBeLessThan(pump.indexOf('RunLoop.current.run'))
})

// Failure list for 5-10s "Starting playback..." stalls & thermal load in iOS Mesm:
// 1. In-process JavaScriptCore JSContext has no JIT on iOS (W^X), making Phonon voices
//    (miles/maeve/hadley) run at 1.15x-1.80x RTF (5-8s per sentence, 11-27s cold load)
//    and heating the phone; WKWebView WebContent has Apple's JIT (28-92ms, 48x-175x real-time).
// 2. WKWebView must stay strictly offline via custom WKURLSchemeHandler (`mesm://local/...`)
//    with CSP blocking external origins, and automatically fall back to in-process JSContext
//    if iOS suspends or terminates WebContent in background.
// 3. Cancellation in JSContext fallback must not destroy the loaded JSContext unnecessarily.
// 4. Streaming buffer high/low water marks and next-story prefetch threshold must scale with
//    playback rate (e.g. 1.6x), and startStreamingSpeech must emit estimated duration immediately.
test('iOS Mesm uses offline WKWebView JIT primary with JSContext fallback and speed-scaled prefetch',()=>{
  const voiceSwift=readFileSync(new URL('./deck/apple/MesmDeckVoice.swift',import.meta.url),'utf8')
  const provider=readFileSync(new URL('./deck/apple/Provider.swift',import.meta.url),'utf8')

  expect(voiceSwift).toContain('import WebKit')
  expect(voiceSwift).toContain('WKURLSchemeHandler')
  expect(voiceSwift).toContain('WKWebView')
  expect(voiceSwift).toContain('webViewWebContentProcessDidTerminate')
  expect(voiceSwift).toContain('decidePolicyFor navigationAction')
  expect(voiceSwift).toContain("wasm-unsafe-eval")
  // JSContext fallback preserved for background suspension safety
  expect(voiceSwift).toContain('JSContext')
  // Speed-scaled buffer and prefetch window in Provider.swift
  expect(provider).toContain('prefetchLeadSeconds')
  expect(provider).toContain('bufferHighWater')
})
