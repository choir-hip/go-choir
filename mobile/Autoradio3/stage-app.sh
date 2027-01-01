#!/bin/bash
# Exact resolves within one app root. Both native admission and Web release
# use this same source tree. Only Web loads the browser deck and voice engine.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
stage=${1:?usage: stage-app.sh new-directory}
mkdir "$stage"
cp -R "$here"/{app.json,app.contract,themes} "$stage/"
mkdir -p "$stage/modules"
cp -R "$here/deck" "$stage/modules/autoradio-deck"
if [[ ${2:-host} == ios || ${2:-host} == android ]]; then
  # Only source-inspection tests run without a pinned toolchain.
  if [[ ${3:-} != --sources-only ]]; then
    root=${EXACT3:-${EXACT_TOOLCHAIN_ROOT:-}}
    if [[ -z $root ]]; then root=$(cd "$(dirname "$(command -v exact)")/../.." && pwd); fi
    test "$(git -C "$root" rev-parse HEAD)" = "$(cat "$here/../exact3-web.pin")"
    src="$root/modules/schema/src/local/install/kv-storage"
    dest="$stage/modules/kv-storage"
    mkdir -p "$dest"/{apple,android,web}
    cp "$src/module.contract" "$dest/"
    cp "$src/"{Store,Provider}.swift "$dest/apple/"
    cp "$src/KvStorage.kt" "$dest/android/"
    cp "$src/index.mjs" "$dest/web/"
  fi
fi
mkdir "$stage/assets"
cp -R "$here/../AutoradioLab/assets/brush" "$stage/assets/"
platform=${2:-host}
port_platform=host
if [[ $platform == web ]]; then port_platform=web; fi
if [[ $platform == android ]]; then
  mkdir -p "$stage/assets/fonts" "$stage/android"
  cp "$here"/android-fonts/*.ttf "$here/android-fonts/LICENSE.txt" "$stage/assets/fonts/"
  cat >"$stage/android/AndroidManifest.xml" <<'XML'
<manifest xmlns:android="http://schemas.android.com/apk/res/android">
  <application>
    <service android:name="exact.local.autoradio_deck.DeckService"
             android:exported="false"
             android:foregroundServiceType="mediaPlayback"/>
  </application>
</manifest>
XML
  bun "$here/theme-data.mjs" "$stage/app.contract" --android-serif
elif [[ $platform == web ]]; then
  bun "$here/theme-data.mjs" "$stage/app.contract" --web
else
  bun "$here/theme-data.mjs" "$stage/app.contract"
fi
if [[ $platform != web ]]; then
  # Bundle compact on-device Mesm voices (Heart, Miles, Maeve, Hadley) + glue
  # into assets/mesm and assets/mesm-glue when staged on the build host.
  mesm_src="${MESM_RESOURCES:-}"
  if [[ -z $mesm_src ]]; then
    if [[ -d "$here/../AutoradioLab/mesm-resources/Mesm" ]]; then
      mesm_src="$here/../AutoradioLab/mesm-resources"
    else
      common_dir=$(git -C "$here" rev-parse --git-common-dir 2>/dev/null || true)
      if [[ -n $common_dir && -d "$common_dir/../.lane/trees/qa-mac/mobile/AutoradioLab/mesm-resources/Mesm" ]]; then
        mesm_src="$common_dir/../.lane/trees/qa-mac/mobile/AutoradioLab/mesm-resources"
      fi
    fi
  fi
  if [[ -n $mesm_src && -d "$mesm_src/Mesm" && -f "$mesm_src/glue/mesm.bundle.js" ]]; then
    mkdir -p "$stage/assets/mesm" "$stage/assets/mesm-glue"
    cp -RL "$mesm_src/Mesm/." "$stage/assets/mesm/"
    cp -L "$mesm_src/glue/mesm.bundle.js" "$stage/assets/mesm-glue/mesm.bundle.js"
  fi
  if [[ -f "$here/../AutoradioLab/assets/appicon/default.png" ]]; then
    cp "$here/../AutoradioLab/assets/appicon/default.png" "$stage/assets/app-icon.png"
  fi
  # Native hosts delegate playback, audio session and media service ownership
  # solely to local/autoradio-deck so Exact's stock audio host does not compete.
  bun -e '
    const fs = require("node:fs");
    const path = require("node:path");
    const p = process.argv[1];
    const plat = process.argv[2];
    const cfg = JSON.parse(fs.readFileSync(p, "utf8"));
    delete cfg.audio_session;
    if (plat === "ios" || plat === "android") {
      cfg.packages.push("local/kv-storage")
      cfg.grants.push("storage.files")
    }
    const appId = process.env.AUTORADIO_APP_ID || (process.env.AUTORADIO_RELEASE === "1" ? "news.choir.autoradio" : cfg.id);
    const appVersion = process.env.AUTORADIO_VERSION || (process.env.AUTORADIO_RELEASE === "1" ? "1.3.0" : cfg.app.version);
    const buildNum = Number(process.env.AUTORADIO_BUILD_NUMBER || (process.env.AUTORADIO_RELEASE === "1" ? "1" : "1"));
    cfg.id = appId;
    cfg.app = { ...(cfg.app || {}), id: appId, version: appVersion };
    if (fs.existsSync(path.join(path.dirname(p), "assets/app-icon.png"))) {
      cfg.icons = [{ src: "assets/app-icon.png", sizes: "1024x1024", type: "image/png" }];
    }
    if (fs.existsSync(path.join(path.dirname(p), "assets/mesm/v3/models/v3.pdn"))) {
      cfg.assets = [...new Set([...(cfg.assets || []), "assets/mesm", "assets/mesm-glue"])];
    }
    cfg.host = cfg.host || {};
    cfg.host.ios = {
      ...(cfg.host.ios || {}),
      bundleId: appId,
      buildNumber: String(buildNum),
      associatedDomains: ["webcredentials:choir.news"],
    };
    cfg.host.android = {
      ...(cfg.host.android || {}),
      applicationId: appId,
      buildNumber: String(buildNum),
    };
    if (plat === "android") {
      cfg.android = {
        ...(cfg.android || {}),
        permissions: [
          "android.permission.FOREGROUND_SERVICE",
          "android.permission.FOREGROUND_SERVICE_MEDIA_PLAYBACK",
          "android.permission.POST_NOTIFICATIONS",
        ],
      };
    }
    fs.writeFileSync(p, JSON.stringify(cfg, null, 2) + "\n");
  ' "$stage/app.json" "$platform"
fi
stage_ts() {
  # Native TypeScript rejects explicit .ts suffixes (TS5097). Limit the
  # rewrite to relative module specifiers, including type re-exports.
  sed -E "s#(from ['\"])(\\.\\./AutoradioLab/|\\./)([a-z0-9-]+)\\.ts(['\"])#\\1./\\3\\4#g" \
    "$1" >"$stage/$2"
}
for source in "$here"/{app,edition-cache,edition-store,desktop,landing,video,launcher,document,library,package-change,listener,desk,computer,publication-route,playable-clip,programme,reader-nav,story-cache,story-speech,shows,session,ask,workspace,write,upload,mail-write}.ts \
              "$here"/../AutoradioLab/{learning-model,skill-model,shows-youtube-model,archive-search,launcher-model,epub,takes-model,choir-desk-v4-model,telemetry-time,telemetry-model,texture-v2,texture-v4-state,texture-scenario,activity-model,paper-model,artwork,citation-text,story-text,texture-body,reader-markdown,imported-model,files-model,mail-model,mail-sanitize,words,passkey-ceremony,xml,podcast-model,podcast-feed,rothko-field,rothko-brush,rothko-dab,theme-color,reader-source-text,clip-record,voice-catalog}.ts; do
  stage_ts "$source" "${source##*/}"
done
if [[ $platform != ios && $platform != android ]]; then
  stage_ts "$here/edition-kv.ts" "edition-kv.ts"
else
  perl -i -pe 's@\./edition-kv@local/kv-storage@' "$stage/edition-store.ts"
fi
echo "export {savePage,savedPage,savedStory} from './edition-store'" >>"$stage/app.ts"
for port in surface tray account upload record cut slow-host timeout; do
  stage_ts "$here/$port-$port_platform.ts" "$port-host.ts"
done
if [[ $platform == web ]]; then
  stage_ts "$here/account-http.ts" "account-http.ts"
  stage_ts "$here/secrets-host.ts" "secrets-host.ts"
  for source in "$here"/{cut,briefing,commands-web}.ts "$here"/../AutoradioLab/{slow-host,clip-fingerprint,clip-locator,mesm-tts}.ts; do
    stage_ts "$source" "${source##*/}"
  done
  # Native compiles away `if page.platform == "web"` view guards for pickMailFile,
  # stopRecording and publishTake, so exporting attachMail/takeCommand on host
  # fails Exact's undeclared-export check. Stage them on Web only.
  echo "export {attachMail,takeCommand} from './commands-web'" >>"$stage/app.ts"
else
  if [[ $platform == ios || $platform == android ]]; then
    stage_ts "$here/account-http-native.ts" "account-http.ts"
    stage_ts "$here/secrets-native.ts" "secrets-host.ts"
    # Native hosts keep Choir session keys in Apple Keychain / Android Keystore.
    perl -0777 -i -pe 'my $c = s/export const grants = "([^"]+)"/export const grants = "$1\\nnet.fetch https:\/\/choir.news\\nsecret.keep choir.key\\nsecret.keep choir.key-id"/; die "expected grants line in app.ts\n" unless $c == 1' "$stage/app.ts"
  else
    stage_ts "$here/account-http.ts" "account-http.ts"
    stage_ts "$here/secrets-host.ts" "secrets-host.ts"
  fi
  # The shared Exact 2 paint model imports this module by its original name.
  echo "export {isSlowHost,fieldTier} from './slow-host-host'" >"$stage/slow-host.ts"
  # Standalone resources have no browser fetch. Bind the same Reader calls
  # to Exact's public GET carrier, including the retry generation.
  perl -0777 -i -pe 's/export async function resolveStory\(/async function resolveStory(/ or die "missing browser resolver"' "$stage/app.ts"
  perl -0777 -i -pe 's@source publicFront@source resolveStory(route: string, tick: number) -> Resolved:\n  url "https://choir.news/api/platform/publications/resolve?route={route}&retry={tick}"\n  timeout 15000\n\nsource publicFront@ or die "missing front source"' "$stage/app.contract"
  # Standalone native apps have no serving origin; point the two remaining public API sources at choir.news.
  perl -0777 -i -pe 'my $c = s/[ \t]*origin serving\n([ \t]*)url "\//$1url "https:\/\/choir.news\//g; die "expected 2 origin serving rewrites, got $c\n" unless $c == 2' "$stage/app.contract"
fi
bun "$here/policy-data.mjs" "$stage/app.ts"
