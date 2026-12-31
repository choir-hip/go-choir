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
