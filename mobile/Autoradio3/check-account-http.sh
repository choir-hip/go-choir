#!/bin/bash
# Exercise the staged native account code in Exact, without browser globals.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bash "$(dirname "$0")/stage-app.sh" "$work/ios" ios
cd "$work/ios"
head -1 app.ts >probe.ts
mv app.ts client.ts
cat >>probe.ts <<'TS'
import {openWorkspace,findShows} from "./client"
import {nativePasskeyBegin,nativePasskeyFinish} from "./account-host"
export async function verifyWorkspace(): Promise<string> {
  const scope = await openWorkspace('listener-id','','scope','','test')
  const wrong = await openWorkspace('listener-id','other','Files','','wrong')
  const mail = await openWorkspace('listener-id','desktop','Mail','','mail')
  const files = await openWorkspace('listener-id','desktop','Files','','files')
  const textures = await openWorkspace('listener-id','desktop','Textures','','textures')
  const shows = await findShows('',true)
  return [mail.rows[0]?.title,files.rows[0]?.title,textures.rows[0]?.title,shows[0]?.title].join('/') + '/' + scope.computer + '/' + (wrong.error ? 'refused' : 'wrong')
}
export async function complete(): Promise<string> {
  const session = await nativePasskeyFinish('login','{}')
  return session.owner + '/' + session.label
}
export async function challenge(): Promise<string> {
  const result = await nativePasskeyBegin('login','',0)
  return result.ok ? result.options : 'unavailable'
}
TS
mv probe.ts app.ts
cat >app.contract <<'CONTRACT'
component App:
  mutation result as shape string
  action load:
    send result = challenge()
  action finish:
    send result = complete()
  action verify:
    send result = verifyWorkspace()
  view:
    column:
      button "Prepare" testId="prepare" press=load
      button "Check" testId="check" press=verify
      button "Finish" testId="finish" press=finish

test "Sign-in prepares the server challenge on the native worker":
  answer fetch "https://choir.news/auth/app/login/begin" method POST with 200 {"publicKey":{"challenge":"fixture"}}
  tap "prepare"
  expect request POST "https://choir.news/auth/app/login/begin" {}
  expect state result == "{\"challenge\":\"fixture\"}"
  answer fetch "https://choir.news/auth/app/login/finish" method POST with 200 {"api_key":"choir_sk_fixture","key_id":"fixture"}
  answer fetch "https://choir.news/auth/whoami" method GET with 200 {"handle":"listener","computer_entitled":true}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/desktop/state" method GET with 200 {"owner_id":"listener-id"}
  tap "finish"
  expect state result == "listener-id/listener"
  answer fetch "https://choir.news/auth/whoami" method GET with 200 {"handle":"listener","computer_entitled":true}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/desktop/state" method GET with 200 {"owner_id":"listener-id"}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/email/messages?folder=inbox&limit=100" method GET with 200 {"messages":[{"id":"one","subject":"Letter"}]}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/files" method GET with 200 [{"type":"directory","name":"Folder"}]
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/texture/documents?limit=500" method GET with 200 {"documents":[{"doc_id":"one","title":"Notebook"}]}
  answer fetch "https://choir.news/api/compute/status" method GET with 200 {"computers":[{"computer_id":"desktop"}]}
  answer fetch "https://choir.news/api/platform/podcast-popular?limit=30" method GET with 200 {"feeds":[{"title":"Podcast","feed_url":"https://example.org/feed"}]}
  tap "check"
  expect state result == "Letter/Folder/Notebook/Podcast/desktop/refused"
  expect no failures
CONTRACT
"${EXACT3_BIN:-exact}" test app.contract
