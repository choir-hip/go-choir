import fs from 'node:fs';
const { chromium } = await import(process.env.PLAYWRIGHT_PATH || 'playwright');
const T = process.env.PROBE_T;
const base = 'http://127.0.0.1:18960';
const stateDir = T + '/inbox-webstate';
const report = { platform: 'web', steps: {}, checks: {} };
const check = (name, ok, detail) => {
  report.checks[name] = { ok: !!ok, detail };
  console.log((ok ? 'PASS ' : 'FAIL ') + name + (detail !== undefined ? ' :: ' + JSON.stringify(detail) : ''));
};
const sleep = ms => new Promise(r => setTimeout(r, ms));
const browser = await chromium.launch({ headless: true });
const page = await browser.newPage({ viewport: { width: 390, height: 844 } });
const pageErrors = [];
page.on('pageerror', e => pageErrors.push('PAGEERROR ' + e.message));
page.on('console', m => { if (m.type() === 'error') pageErrors.push('CONSOLE ' + m.text()); });
await page.goto(base + '/', { waitUntil: 'load' });
await page.waitForFunction(() => document.body.innerText.includes('Layout v1'));
await page.waitForTimeout(800);
const webLog = () => page.locator('body').innerText();
const getWebLog = () => page.evaluate(() => localStorage.getItem('inbox-probe-log') || '');
const draftState = () => page.evaluate(() => {
  const ae = document.activeElement;
  const el = document.querySelector('input[aria-label="Draft message"]');
  return {
    value: el?.value ?? null,
    activeTag: ae?.tagName ?? null,
    activeAria: ae?.getAttribute?.('aria-label') ?? null,
    activeIsDraft: ae === el,
    selStart: el?.selectionStart ?? null,
    selEnd: el?.selectionEnd ?? null,
  };
});
const uiState = async () => {
  const body = await webLog();
  const line = body.split('\n').find(l => l.startsWith('Layout v')) || '';
  return { line, body };
};
await page.locator('button', { hasText: 'Play tone' }).click();
await page.waitForTimeout(800);
let st = await uiState();
let log = await getWebLog();
const startPos = Number((st.line.match(/· (\d+) ms/) || [])[1] || 0);
check('ui_playing_after_play', st.line.includes('playback playing') && startPos > 0, { line: st.line, startPos });
check('audio_ctx_running', /playback start ctx=running/.test(log), log.split('\n').filter(l => l.includes('playback start') || l.includes('playback tick')).slice(0, 4));
report.steps.afterPlay = { line: st.line, startPos };

await page.locator('input[aria-label="Draft message"]').click();
await page.keyboard.type('unsent draft survives v2', { delay: 15 });
await page.waitForTimeout(400);
let d = await draftState();
const beforeV2Pos = Number(((await uiState()).line.match(/· (\d+) ms/) || [])[1] || 0);
check('draft_typed_focused', d.value === 'unsent draft survives v2' && d.activeIsDraft && d.selStart === d.value.length, d);
report.steps.beforeLayout2 = { draft: d, pos: beforeV2Pos };

fs.writeFileSync(stateDir + '/layout.txt', '2\n');
await page.waitForFunction(() => document.body.innerText.includes('New message arrived'));
await page.waitForTimeout(500);
d = await draftState();
st = await uiState();
log = await getWebLog();
const afterV2Pos = Number((st.line.match(/· (\d+) ms/) || [])[1] || 0);
check('v2_layout_applied', st.body.includes('Layout v2') && st.body.includes('Pinned notice') === false, st.line);
check('v2_draft_preserved', d.value === 'unsent draft survives v2', d.value);
check('v2_focus_preserved', d.activeIsDraft, d);
check('v2_caret_preserved', d.selStart === 'unsent draft survives v2'.length && d.selEnd === d.selStart, { selStart: d.selStart, selEnd: d.selEnd });
check('v2_playback_playing', st.line.includes('playback playing') && afterV2Pos > beforeV2Pos + 300, { beforeV2Pos, afterV2Pos, line: st.line });
const startCountV2 = (log.match(/playback start /g) || []).length;
const destroyCountV2 = (log.match(/destroy wasPlaying/g) || []).length;
check('v2_single_playback_start_no_destroy', startCountV2 === 1 && destroyCountV2 === 0, { startCountV2, destroyCountV2 });
report.steps.afterLayout2 = { draft: d, line: st.line, pos: afterV2Pos, startCountV2, destroyCountV2 };
await page.screenshot({ path: T + '/inbox-web-1-v2.png', fullPage: true });

// Interrupt a delayed layout request before it responds.
fs.writeFileSync(stateDir + '/delay_ms.txt', '5000\n');
fs.writeFileSync(stateDir + '/layout.txt', '3\n');
await page.waitForTimeout(900);
const duringDelayBeforeKill = await draftState();
await fetch(base + '/health').catch(() => {});
const beforeKillPos = Number(((await uiState()).line.match(/· (\d+) ms/) || [])[1] || 0);
const serverPid = Number(fs.readFileSync(stateDir + '/server.pid', 'utf8').trim());
process.kill(serverPid, 'SIGTERM');
await page.waitForFunction(() => (localStorage.getItem('inbox-probe-log') || '').includes('poll error'), null, { timeout: 4000 });
await page.waitForTimeout(700);
d = await draftState();
st = await uiState();
const afterKillPos = Number((st.line.match(/· (\d+) ms/) || [])[1] || 0);
check('interrupt_draft_preserved', d.value === 'unsent draft survives v2', d.value);
check('interrupt_focus_preserved', d.activeIsDraft, d);
check('interrupt_playback_continued', st.line.includes('playback playing') && afterKillPos > beforeKillPos, { duringDelayBeforeKill, beforeKillPos, afterKillPos });
report.steps.afterInterrupt = { draft: d, line: st.line, beforeKillPos, afterKillPos, logTail: (await getWebLog()).split('\n').slice(-12) };

// Restore server with layout 3; next poll applies v3.
fs.writeFileSync(stateDir + '/delay_ms.txt', '0\n');
await page.waitForTimeout(200);
const { spawn } = await import('node:child_process');
const srv = spawn('python3', ['-u', T + '/inbox-server.py', '18960'], {
  env: { ...process.env, PROBE_DIR: stateDir, PROBE_STATIC: T + '/inbox-web' },
  detached: true, stdio: ['ignore', fs.openSync(T + '/inbox-web-server.log', 'a'), fs.openSync(T + '/inbox-web-server.log', 'a')],
});
srv.unref();
fs.writeFileSync(stateDir + '/server.pid', String(srv.pid));
await sleep(700);
await page.waitForFunction(() => document.body.innerText.includes('Pinned notice'), null, { timeout: 5000 });
await page.waitForTimeout(500);
d = await draftState();
st = await uiState();
log = await getWebLog();
const afterV3Pos = Number((st.line.match(/· (\d+) ms/) || [])[1] || 0);
check('v3_layout_applied', st.body.includes('Layout v3') && st.body.includes('Pinned notice'), st.line);
check('v3_draft_preserved', d.value === 'unsent draft survives v2', d.value);
check('v3_focus_preserved', d.activeIsDraft, d);
check('v3_playback_continued', st.line.includes('playback playing') && afterV3Pos > afterKillPos + 300, { afterKillPos, afterV3Pos, line: st.line });
check('v3_single_start_no_destroy', (log.match(/playback start /g) || []).length === 1 && (log.match(/destroy wasPlaying/g) || []).length === 0, {
  starts: (log.match(/playback start /g) || []).length, destroys: (log.match(/destroy wasPlaying/g) || []).length });
report.steps.afterV3 = { draft: d, line: st.line, afterV3Pos };
await page.screenshot({ path: T + '/inbox-web-2-v3.png', fullPage: true });

await page.locator('button', { hasText: 'Stop tone' }).click();
await page.waitForTimeout(500);
st = await uiState();
d = await draftState();
log = await getWebLog();
check('stop_tone_stopped', st.line.includes('playback stopped') && /playback stop reason=stop/.test(log), st.line);
check('stop_draft_preserved', d.value === 'unsent draft survives v2', d);
report.steps.afterStop = { draft: d, line: st.line, focusAfterStop: d };
report.pageErrors = pageErrors.filter(x => x.startsWith('PAGEERROR'));
report.expectedNetworkConsole = pageErrors.filter(x => !x.startsWith('PAGEERROR'));
check('no_page_errors', report.pageErrors.length === 0, report.pageErrors);
check('console_only_content_resource_errors', report.expectedNetworkConsole.every(x => x.startsWith('CONSOLE Failed to load resource')), report.expectedNetworkConsole);
fs.writeFileSync(T + '/inbox-web-log.txt', log);
fs.writeFileSync(T + '/inbox-web-report.json', JSON.stringify(report, null, 2));
await browser.close();
console.log('WEB_PROBE_DONE');
