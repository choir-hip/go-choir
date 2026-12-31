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
