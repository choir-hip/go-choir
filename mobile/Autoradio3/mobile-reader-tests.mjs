// Replay the same correction as Web through Exact's hostless network.
import {readFileSync} from 'node:fs'
const [A,B]=JSON.parse(readFileSync(new URL('../../docs/evidence/k27-front-pair.json',import.meta.url))).editions
const a=A.stories[1], b=B.stories[0]
const front='https://choir.news/api/platform/publications/front?limit=100'
const url=s=>'https://choir.news/api/platform/publications/resolve?route='+encodeURIComponent(s.route.permalink)
const feed=s=>JSON.stringify({stories:[s,A.stories[0]].map(row=>({...row,dek:'Summary'}))})
const answer=(s,id=s.revision_id)=>JSON.stringify({
  route:{...s.route,path:s.route.permalink,state:'active'},
  publication:{id:s.publication_id,title:s.title,slug:'fixture',state:'published',kind:'story'},
  version:{revision:s.latest_revision,id,content_hash:s.content_digest,projection_hash:'fixture',source_revision_hash:'fixture',manifest_hash:'fixture',published_at:A.clock},
  artifact:{content:s.body,media_type:'text/plain',render_model:[]}
})
for(const s of [a,b])console.log(`
test "Read displayed v${s.latest_revision} during playback":
  answer fetch "${front}" with 200 ${feed(s)}
  answer fetch "${url(s)}" with 200 ${answer(s)}
  answer call "renderSpeech" with {"url":"app:/tmp/first.wav"}
  tap "mobile-play"
  answer call "renderSpeech" with {"url":"app:/tmp/second.wav"}
  tap "report-play"
  expect fetch "${url(s)}" times == 0
  tap "mobile-read"
  expect text "mobile-body" == ${JSON.stringify(s.body)}
  expect tree has "mobile-audio"
  tap "report-ended"
  expect text "mobile-body" == ${JSON.stringify(s.body)}
  expect state index == 1
  expect state sourceURL == "app:/tmp/second.wav"
  expect fetch "${url(s)}" times == 1
  tap "mobile-back"
  expect text "mobile-headline" == ${JSON.stringify(A.stories[0].title)}
  expect tree has "mobile-audio"
  expect sent renderSpeech times == 2
  expect fetch "${front}" times == 1
  expect no failures`)
for(const [reason,response] of [['correction','200 '+answer(b)],['wrong version id','200 '+answer(a,b.revision_id)],['withdrawal','404 {}']])console.log(`
test "Reject ${reason} for displayed article":
  answer fetch "${front}" with 200 ${feed(a)}
  answer fetch "${url(a)}" with ${response}
  tap "mobile-read"
  expect tree has "mobile-unavailable"
  expect tree missing "mobile-body"
  expect fetch "${url(a)}" times == 1
  tap "mobile-back"
  expect enabled "mobile-read"
  expect no failures`)
console.log(`
test "Missing pin cannot open latest":
  answer fetch "${front}" with 200 ${feed({...a,route:b.route})}
  expect tree missing "mobile-read"
  expect enabled "mobile-play"
  expect no failures

test "Releasing a response after Back cannot open the reader":
  answer fetch "${front}" with 200 ${feed(a)}
  answer fetch "${url(a)}" with 200 ${answer(a)}
  defer fetch "${url(a)}"
  tap "mobile-read"
  tap "mobile-back"
  answer call "renderSpeech" with {"url":"app:/tmp/other.wav"}
  tap "mobile-next"
  answer fetch "${url(A.stories[0])}" with 200 ${answer(A.stories[0])}
  tap "mobile-read"
  expect text "mobile-body" == ${JSON.stringify(A.stories[0].body)}
  release fetch "${url(a)}"
  expect text "mobile-body" == ${JSON.stringify(A.stories[0].body)}
  expect no failures`)

const live={...a,revision_id:undefined}
const blocks=JSON.parse(answer(a))
blocks.artifact.media_type='text/plain; charset=utf-8'
blocks.artifact.render_model=['# '+a.title,a.body].map((text,i)=>({
  id:'block-'+i,kind:i?'paragraph':'heading',text,start:0,end:text.length,span_id:'s'+i,text_hash:'fixture'
}))
blocks.references=[{target_kind:'external',title:'Source report',citation_numbers:[1]}]
console.log(`
test "Resolve a live-shaped front and suppress the repeated heading":
  answer fetch "${front}" with 200 ${feed(live)}
  answer fetch "${url(a)}" with 200 ${JSON.stringify(blocks)}
  tap "mobile-read"
  expect text "mobile-article-title" == ${JSON.stringify(a.title)}
  expect tree missing "mobile-block-0"
  expect text "mobile-block-1" == ${JSON.stringify(a.body)}
  expect text "mobile-source-0" == "[1] Source report"
  tap "mobile-programme"
  expect enabled "mobile-read"
  expect no failures

test "Reject a substituted id without a front revision_id":
  answer fetch "${front}" with 200 ${feed(live)}
  answer fetch "${url(a)}" with 200 ${answer(a,b.revision_id)}
  tap "mobile-read"
  expect tree has "mobile-unavailable"
  expect tree missing "mobile-body"
  expect no failures`)
for(const field of ['publication_id','revision_id'])console.log(`
test "Reject empty ${field}":
  answer fetch "${front}" with 200 ${feed({...a,[field]:''})}
  expect tree missing "mobile-read"
  expect enabled "mobile-play"
  expect no failures`)

const paperFeed=JSON.stringify({stories:A.stories.map(row=>({...row,revision_id:undefined,dek:'Summary'}))})
console.log(`
test "Browse the second headline without changing the first programme":
  answer fetch "${front}" with 200 ${paperFeed}
  answer fetch "${url(a)}" with 200 ${answer(a)}
  answer call "renderSpeech" with {"url":"app:/tmp/first.wav"}
  tap "mobile-play"
  answer call "renderSpeech" with {"url":"app:/tmp/second.wav"}
  tap "report-play"
  tap "mobile-paper"
  expect text "paper-title-0" == ${JSON.stringify(A.stories[0].title)}
  expect text "paper-title-1" == ${JSON.stringify(a.title)}
  expect fetch "${url(a)}" times == 0
  tap "paper-read-1"
  expect state page == ${JSON.stringify(a.route.permalink)}
  expect text "mobile-body" == ${JSON.stringify(a.body)}
  expect tree has "mobile-front"
  expect state index == 0
  expect state sourceURL == "app:/tmp/first.wav"
  expect tree has "mobile-audio"
  tap "mobile-back"
  expect tree missing "mobile-body"
  expect state page == ""
  expect enabled "paper-read-1"
  tap "mobile-programme"
  expect text "mobile-headline" == ${JSON.stringify(A.stories[0].title)}
  expect sent renderSpeech times == 2
  expect fetch "${front}" times == 1
  expect no failures

test "Paper rejects a later correction and returns directly to the programme":
  answer fetch "${front}" with 200 ${paperFeed}
  answer fetch "${url(a)}" with 200 ${answer(b)}
  tap "mobile-paper"
  tap "paper-read-1"
  expect tree has "mobile-unavailable"
  tap "mobile-programme"
  expect enabled "mobile-paper"
  expect sent renderSpeech times == 0
  expect no failures

test "Bad Paper pin cannot open latest or prevent a neighbour opening":
  answer fetch "${front}" with 200 ${feed({...a,route:b.route})}
  tap "mobile-paper"
  expect disabled "paper-read-0"
  expect enabled "paper-read-1"
  tap "paper-radio"
  expect enabled "mobile-paper"
  expect no failures`)

const corrected=JSON.stringify({stories:B.stories.map(row=>({...row,dek:'Summary'}))})
console.log(`
test "Paper refresh replaces A with B without retitling the queue":
  answer fetch "${front}" with 200 ${paperFeed}
  answer call "renderSpeech" with {"url":"app:/tmp/first.wav"}
  tap "mobile-play"
  answer call "renderSpeech" with {"url":"app:/tmp/second.wav"}
  tap "report-play"
  tap "mobile-paper"
  answer fetch "${url(a)}" with 200 ${answer(a)}
  answer fetch "${front}" with 200 ${corrected}
  tap "paper-read-1"
  expect text "mobile-body" == ${JSON.stringify(a.body)}
  tap "mobile-back"
  expect fetch "${front}" times == 1
  tap "paper-refresh"
  clock +10
  expect fetch "${front}" times == 2
  expect state editionNumber == 1
  expect text "paper-title-0" == ${JSON.stringify(b.title)}
  expect state sourceURL == "app:/tmp/first.wav"
  expect sent renderSpeech times == 2
  answer fetch "${url(b)}" with 200 ${answer(b)}
  tap "paper-read-0"
  expect text "mobile-body" == ${JSON.stringify(b.body)}
  tap "mobile-programme"
  expect text "mobile-headline" == ${JSON.stringify(A.stories[0].title)}
  tap "report-ended"
  expect state sourceURL == "app:/tmp/second.wav"
  expect text "mobile-headline" == ${JSON.stringify(a.title)}
  tap "mobile-paper"
  expect state editionNumber == 1
  expect text "paper-title-0" == ${JSON.stringify(b.title)}
  expect no failures

test "An open article keeps A across a delayed Paper refresh":
  answer fetch "${front}" with 200 ${paperFeed}
  tap "mobile-paper"
  answer fetch "${front}" with 200 ${corrected}
  defer fetch "${front}"
  tap "paper-refresh"
  clock +10
  expect disabled "paper-refresh"
  answer fetch "${url(a)}" with 200 ${answer(a)}
  tap "paper-read-1"
  release fetch "${front}"
  clock +10
  expect text "mobile-body" == ${JSON.stringify(a.body)}
  tap "mobile-back"
  clock +10
  expect state editionNumber == 1
  expect text "paper-title-0" == ${JSON.stringify(b.title)}
  expect no failures`)
for(const status of [200,503])console.log(`
test "Keep A after an unusable refresh ${status} and refuse withdrawn content":
  answer fetch "${front}" with 200 ${paperFeed}
  tap "mobile-paper"
  answer fetch "${front}" with ${status} {"stories":[]}
  tap "paper-refresh"
  clock +10
  expect state editionNumber == 0
  expect tree has "paper-refresh-error"
  expect enabled "paper-refresh"
  expect text "paper-title-1" == ${JSON.stringify(a.title)}
  answer fetch "${url(a)}" with 404 {}
  tap "paper-read-1"
  expect tree has "mobile-unavailable"
  expect tree missing "mobile-body"
  expect no failures`)

console.log(`
test "Each explicit refresh reads once and a failed repeat retains B":
  answer fetch "${front}" with 200 ${paperFeed}
  tap "mobile-paper"
  answer fetch "${front}" with 200 ${corrected}
  tap "paper-refresh"
  clock +10
  answer fetch "${front}" with 503 {}
  tap "paper-refresh"
  clock +10
  expect state editionNumber == 1
  expect text "paper-title-0" == ${JSON.stringify(b.title)}
  expect tree has "paper-refresh-error"
  answer fetch "${front}" with 200 ${paperFeed}
  tap "paper-refresh"
  clock +10
  expect state editionNumber == 2
  expect tree missing "paper-refresh-error"
  expect text "paper-title-1" == ${JSON.stringify(a.title)}
  expect fetch "${front}" times == 4
  expect sent renderSpeech times == 0
  expect no failures`)
