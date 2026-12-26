// THE FIVE-STATE TABLE for "may the sign-in sheet be offered" (docs/changes/2026-11-28-the-sign-in-sheet-is-offered-only-when-signed-out.md; problem record
// docs/problems/the-sign-in-sheet-is-offered-while-the-key-cannot-be-read-2026-11-28.md). The inputs at the moment of a press are (au.signedIn, acs.state, acs.action).
//
//   state      au.signedIn  acs.state  acs.action  keyGate    ask bar / mic / Record / Mail ask                         first-run card
//   signed in  true         signedIn   ""          ""         the ask is sent (as main)                                 models card
//   signed out false        signedOut  signIn      "signin"   sign-in sheet; nothing sent; typed text stays              sign-in sentence
//   locked     false        locked     ""          "keyread"  try-again sheet (the shared words); nothing sent; text stays   the shared words, not "sign in"
//   unknown    false        unknown    ""          "keyread"  try-again sheet (the shared words); nothing sent; text stays   the shared words, not "sign in"
//   refused    true         rejected   signIn      ""         the ask is sent (as main); no sheet                       models card
//   (not answered yet: acs.state "" is main's behaviour: au.signedIn decides; no sheet for a signed-in listener, the sheet for a signed-out one)
//   (noSignIn, noPasskey, and any other state with no key: "signin", as on main)
//
// Each site does ONE thing per state: it sends only when au.signedIn, and opens a sheet only when keyGate is "signin" or "keyread", which keyGate answers only when au.signedIn is false.
// No site can both open and send. The pins below make the contracts say so. The function itself is run by signrule/ under the web host (the host cannot fake a locked account).
import { describe, expect, test } from 'bun:test';
import { existsSync, readFileSync } from 'node:fs';
import { join, resolve } from 'node:path';
import { code, contracts, trim } from './contract-rules.ts';
import { WORDS } from './words.ts';

const here = import.meta.dir;
const RULE = 'signrule/sign-rule.contract';

// Every `au.signedIn` in a contract, with what it does. A new one fails this test until it is read and listed: it must not decide a sheet.
const SIGNED_IN_LINES: Record<string, string[]> = {
  'account.contract': ['the key that asks `acs` again (an input of the account state, no sheet)'],
  'members-consent.contract': ['the key that asks the consent words again', 'the key that asks the microphone permission again'],
  'members-chat.contract': ['composerTools: the compact bar offers Expand, Dictate and Attach only when signed in (a boolean for the bar, no sheet)', 'the learned reprompt resource asks the computer only when signed in', 'chatDraftRestore puts the saved draft back only when signed in', 'chatSaveDraft saves the draft only when signed in', 'chatClearDraft clears the saved draft after a send only when signed in', 'chatSend sends choirAsk only when signed in', 'chatSkillsLoad refreshes the cached skill list only when signed in'],
  'members-choirdesk.contract': ['the key that asks live telemetry only when signed in (a boolean for the source, no sheet)', 'the key that asks live v4 textures only when signed in (a boolean for the source, no sheet)'],
  'members-mail.contract': ['askMail sends choirAsk only when signed in'],
  'members-notebook.contract': ['out of scope: passed to the notebook source as a boolean'],
  'members-onboarding.contract': ['obOfferTask: asks the onboarding module to offer the first run (no sheet)'],
  'members-settings.contract': ['out of scope: passed to the sources as a boolean (nine uses)', '', '', '', '', '', '', '', '', 'diagnosticSend gets signedIn as a boolean (signed out shows a message, no request, no sheet)'],
  'members-takes.contract': ['Record opens the microphone line only when signed in', 'takesDo sends only when signed in', 'takesLoadTask runs when signed in', 'takeModerateResetOnSignOut wipes open report/block sheet state when signed out (no sheet)'],
  'models.contract': ['the microphone check is offered only when signed in (a display condition, no sheet; the microphone is never asked signed out)'],
  'onboarding.contract': ['the welcome card for a signed-out listener (its sentence is keyLine for a key that could not be read)', 'the welcome card for a signed-in listener'],
  'paper.contract': ['the first-run line for a signed-in listener'],
  'radio.contract': ['Report and Block are shown on another listener\'s take only when signed in (a display condition for two buttons, no sheet; a press is takesReport / takesAct, which say "Sign in to ..." when refused)'],
  'settings.contract': ['the Signed in row (already reads acs.state)', 'the Sign out button', 'the account block', 'the Blocked publishers section is shown only when signed in (no sheet)'],
  'spine.contract': ['pagesView re-reads open pages when au.signedIn flips so per-account desktop sync pulls on sign-in (no sheet)', 'askGate: the rule\'s first input', 'sendAsk sends the URL only when signed in', 'sendAsk sends the ask only when signed in'],
};

describe('the sign-in sheet rule', () => {
  test('S1 the rule is one function in one file', () => {
    expect(existsSync(join(here, RULE))).toBe(true);
    const t = readFileSync(join(here, RULE), 'utf8');
    expect(t).toMatch(/fn keyGate\(signedIn: bool, state: string\): string =/);
  });

  test('S2 askGate is the rule applied to au.signedIn and the account state, and nothing else decides it', () => {
    const spine = contracts().find((c) => c.name === 'spine.contract')!.lines.map(code).map(trim);
    expect(spine).toContain('derive askGate = keyGate(au.signedIn, acs.state)');
    const users = contracts().flatMap((c) => c.lines.map(code).map(trim).filter((l) => /\bkeyGate\(/.test(l)).map((l) => `${c.name}: ${l}`));
    expect(users).toEqual(['spine.contract: derive askGate = keyGate(au.signedIn, acs.state)']);
  });

  // A sheet is opened by `gate = "signin"` or `gate = askGate` (the sheet's own press handlers set it to "" and the microphone's to micperm.gate). Every such line sits under an `if` that names askGate
  // and not au.signedIn: nothing opens the sign-in sheet from the boolean alone.
  test('S3 every line that opens the sign-in or try-again sheet is decided by askGate, never by au.signedIn alone', () => {
    const bad: string[] = [];
    for (const c of contracts()) {
      const L = c.lines.map(code);
      L.forEach((raw, i) => {
        const l = trim(raw);
        if (!/^gate = (askGate|"signin"|"keyread")$/.test(l)) return;
        let j = i - 1; while (j >= 0 && trim(L[j]) === '') j--;
        const guard = trim(L[j] ?? '');
        if (!/^if /.test(guard) || !/askGate/.test(guard) || /au\.signedIn/.test(guard)) bad.push(`${c.name}:${i + 1}: ${l}   under   ${guard}`);
      });
    }
    expect(bad).toEqual([]);
  });

  test('S4 the sends of an ask, a bar URL and a take are not under a line that names askGate, and the three ask sites are under au.signedIn (the microphone\'s two sends are under askGate == "", pinned in S4b; that keyGate is "" only when signed in is S8)', () => {
    const sends: string[] = []; const bad: string[] = [];
    for (const c of contracts()) {
      const L = c.lines.map(code).map(trim);
      L.forEach((l, i) => {
        if (!/^send (acct|qm|tpm) = (choirAsk|queueAct\("openWeb"|takesAct)/.test(l)) return;
        let j = i - 1; while (j >= 0 && L[j] === '') j--;
        const guard = L[j] ?? '';
        sends.push(`${c.name}: ${l}`);
        if (/askGate/.test(guard)) bad.push(`${c.name}:${i + 1}: a send under askGate: ${guard}`);
      });
    }
    expect(bad).toEqual([]);
    expect(sends.length).toBeGreaterThan(3);
    const spine = readFileSync(join(here, 'spine.contract'), 'utf8');
    // the three sites that send an ask or open a URL in the bar: signed in only
    expect(spine).toMatch(/if au\.signedIn and askLink != ""\n\s+send qm = queueAct\("openWeb", askLink\)/);
    expect(spine).toMatch(/if au\.signedIn and askLink == ""\n\s+if layer == "chat"\n\s+chatSend\(\)\n[\s\S]*?else if canAsk\n\s+send acct = choirAsk\(text=askText, aim=pg\.top\)/);
    expect(readFileSync(join(here, 'members-mail.contract'), 'utf8')).toMatch(/if au\.signedIn\n\s+send acct = choirAsk\(text=q, aim=pg\.top\)/);
  });

  test('S4b the microphone: turning hands-free on and opening the models page need askGate "" (turning it off never does), and its sheet opens only where askGate is not ""', () => {
    const spine = readFileSync(join(here, 'spine.contract'), 'utf8');
    expect(spine).toMatch(/if micOn or \(askGate == "" and dl\.hearingReady and micperm\.gate == ""\)\n\s+send up = choirHandsFreeToggle\(\)/);
    expect(spine).toMatch(/if micOn == false and askGate == "" and dl\.hearingReady == false\n\s+send pms = pagesOpen\(/);
    expect(spine).toMatch(/if micOn == false and askGate != ""\n\s+gate = askGate/);
  });

  // The ask is not sent and the typed text is not cleared where a sheet opens: the sheet branch of sendAsk sets only `gate`.
  test('S5 sendAsk: the sheet branches set only the gate (the text stays); the send branches clear it', () => {
    const spine = readFileSync(join(here, 'spine.contract'), 'utf8');
    const m = spine.match(/  action sendAsk\n((?:    .*\n)+)/);
    expect(m).not.toBeNull();
    const body = m![1].split('\n').map(trim).filter(Boolean);
    expect(body).toEqual([
      'let askText = ask',
      'let askLink = askUrl',
      'if askGate != "" and (canAsk or askLink != "")',
      'gate = askGate',
      'if au.signedIn and askLink != ""',
      'send qm = queueAct("openWeb", askLink)',
      'ask = ""',
      'chatClearDraft()',
      'else if au.signedIn and askLink == ""',
      'if layer == "chat"',
      'chatSend()',
      'else if chatSendPlanRes.kind == "picker"',
      'chatOpen()',
      'else if chatSendPlanRes.kind == "local" or chatSendPlanRes.kind == "blocked" or chatSendPlanRes.macroSlug != "" or chat.attachments.length > 0',
      'chatSend()',
      'else if canAsk',
      'send acct = choirAsk(text=askText, aim=pg.top)',
      'ask = ""',
      'chatClearDraft()',
    ]);
  });

  test('S6 every au.signedIn in a contract is listed with what it does', () => {
    const got: Record<string, number> = {};
    for (const c of contracts()) {
      const n = c.lines.map(code).filter((l) => /au\.signedIn/.test(l)).length;
      if (n > 0) got[c.name] = n;
    }
    const want: Record<string, number> = {};
    for (const [k, v] of Object.entries(SIGNED_IN_LINES)) want[k] = v.length;
    // a line may hold two uses (a count by line, not by use): the list's counts are by line
    expect(got).toEqual(want);
  });

  test('S7 the try-again words are the shared ones (words.ts), with no new wording', () => {
    const cs = readFileSync(join(here, 'consent.ts'), 'utf8');
    expect(cs).toContain('unreadable: WORDS.unknown');
    expect(WORDS.locked).toBe('Unlock your phone to continue.');
    expect(readFileSync(join(here, 'spine.contract'), 'utf8')).toContain('derive keyLine = acs.state == "locked" ? acs.message : cons.unreadable');
  });

  const exact = process.env.EXACT2 ?? resolve(here, '../.exact-src');
  test.skipIf(!existsSync(resolve(exact, 'scripts/app-cli.mjs')))('S8 the fixture passes under the web host: keyGate answers each of the nine cases as the table says', () => {
    const r = Bun.spawnSync([join(here, 'signrule/exact.mjs'), 'test', 'web'], { cwd: join(here, 'signrule'), env: { ...process.env, EXACT2: exact }, stdout: 'pipe', stderr: 'pipe' });
    const out = r.stdout.toString() + r.stderr.toString();
    expect(out).toContain('1 passed, 0 failed'); expect(r.exitCode).toBe(0);
  }, 280000);
});
