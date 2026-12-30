import { test, expect } from 'bun:test';
import { readFileSync } from 'node:fs';

// The clean Exact 3 client's playback lifecycle lives in app.contract; this
// pins the failure/retry boundary proved offline by regressions.mjs.
const contract = readFileSync(new URL('./app.contract', import.meta.url), 'utf8');
const between = (start: string, end: string) => {
  const from = contract.indexOf(start);
  const to = contract.indexOf(end, from + start.length);
  if (from < 0 || to < 0) throw new Error(`missing contract section: ${start}`);
  return contract.slice(from, to);
};

test('a pending cut or narration failure surfaces while paused and retries on Play', () => {
  const cut = between('  derive cutReady =', '  derive playLabel =');
  expect(cut).toContain('derive cutFailed = page.platform == "web" && hasTrack && !isVideo && playSeq > 0 && !pending(cut) && (failed(cut) || (cut.key == audioKey && cut.url == ""))');
  const failure = between('  action refuseCut:', '  action retryReader:');
  expect(failure).toContain('if cutFailed && status != "Failed":');
  expect(failure).toContain('task cutFailure when cutFailed && status != "Failed":');
  expect(failure).not.toContain('when playing');
  expect(failure).not.toContain('if playing &&');
  const toggle = between('  action togglePlay:', '  action advance(');
  expect(toggle).toContain('elif status == "Failed" || cutFailed:');
  expect(toggle.split('elif status == "Failed" || cutFailed:')[1]).toContain('elapsed = 0\n          duration = 0\n          sounded = false\n          cutVoice = narratorId\n          playSeq = playSeq + 1');
});

test('native hosts delegate playback, verified clips, and voice previews to local/autoradio-deck while Web keeps audio elements', () => {
  expect(contract).toContain('use deckPlay, deckSyncQueue, deckAct, deckWipe, deckSample, deckStopSample, deckObserve, DeckItem, DeckSnapshot, DeckAck from "local/autoradio-deck"');
  expect(contract).toContain('clipRecord=(isClip ? track.record : "")');
  expect(contract).toContain('send nativeSampleCmd = deckSample(text=voiceSampleText(value, pickedLabel), voice=value, rate=speed)');
  expect(contract).toContain('resource deck = deckObserve() when page.platform != "web" as shape DeckSnapshot else empty()');
  expect(contract).toContain('task followDeck when page.platform != "web" && current(deck) key=deck.seq:');
  expect(contract).toContain('if page.platform == "web":\n        if takeVisible && takePlaying != "":');
});
