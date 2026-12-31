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
