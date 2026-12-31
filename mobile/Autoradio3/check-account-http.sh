#!/bin/bash
# Exercise the staged native account code in Exact, without browser globals.
set -euo pipefail
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
bash "$(dirname "$0")/stage-app.sh" "$work/ios" ios
cd "$work/ios"
head -1 app.ts >probe.ts
cat >>probe.ts <<'TS'
import {nativePasskeyBegin, nativePasskeyFinish} from './account-host'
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
  view:
    column:
      button "Prepare" testId="prepare" press=load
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
  expect no failures
CONTRACT
"${EXACT3_BIN:-exact}" test app.contract
