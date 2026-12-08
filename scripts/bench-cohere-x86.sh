#!/usr/bin/env bash
# Measure Cohere Transcribe 2 Nano (CrispASR GGUF) against parakeet.cpp on an
# x86 Linux machine, built for AVX2 only so the instruction set matches Node A's
# Xeon E-2236 (AVX2, FMA, no AVX-512, no VNNI) even when the runner's CPU has
# more. Station S1 research: docs/reference/COHERE-TRANSCRIBE-2-NANO.md.
#
# Run on a GitHub-hosted ubuntu-latest runner (4 vCPU) or any x86 box:
#   scripts/bench-cohere-x86.sh WORKDIR [THREADS]        (THREADS default 1,4)
# On a runner with fewer than 6 cores the 6-thread row cannot be measured: pass
# the highest thread count the machine has and say so in the record.
#
# It needs: git cmake g++ curl ffmpeg python3. It downloads only pinned
# revisions, checks every model's SHA-256, and writes WORKDIR/out/results.jsonl
# plus the transcripts; then it prints the `compare` table. One job at a time.
set -euo pipefail

WORK=${1:?usage: bench-cohere-x86.sh WORKDIR [THREADS]}
THREADS=${2:-1,4}
HERE=$(cd "$(dirname "$0")" && pwd)
mkdir -p "$WORK"/{src,models,audio,out}
cd "$WORK"

CRISPASR_REV=4ea2cfa354ef9d78fbcd9a93149a9b82fa622c62   # CrispStrobe/CrispASR, MIT
PARAKEET_REV=2eac2e77d9c7ef8899f7a86a46e693ac5ac1a5cd   # mudler/parakeet.cpp, the worker's pin
COHERE_HF=https://huggingface.co/cstr/cohere-transcribe-2.0-nano-GGUF/resolve/9a191d6b52e9f34aeb69411cb801c0ec4931f857
PARAKEET_HF=https://huggingface.co/mudler/parakeet-cpp-gguf/resolve/07a08a3a405d20c5434b9a1442f6e6cf571f57ad

grep -q ' avx2 ' /proc/cpuinfo || { echo "no AVX2 on this machine" >&2; exit 78; }
echo "cpu flags: $(grep -m1 '^flags' /proc/cpuinfo | tr ' ' '\n' | grep -E '^(avx2|fma|avx512f|avx512_vnni|avx_vnni)$' | tr '\n' ' ')"

fetch() { # url file sha256
  [ -f "$2" ] && echo "$3  $2" | sha256sum -c - >/dev/null 2>&1 && return 0
  curl -fsSL "$1" -o "$2"; echo "$3  $2" | sha256sum -c -
}
cd models
fetch $COHERE_HF/cohere-transcribe-2-nano-q8_0.gguf cohere-transcribe-2-nano-q8_0.gguf 190d17c4cc5eb57cea55d4b8dae41ec1c033c6f7e8a7bd1efcd526d0cc4e9037
fetch $COHERE_HF/cohere-transcribe-2-nano-q5_k.gguf cohere-transcribe-2-nano-q5_k.gguf 3382370e11f8bc6bf69e98873af20fc8fdb04f30bdc57521640f740405f5acbe
fetch $COHERE_HF/cohere-transcribe-2-nano-q4_k.gguf cohere-transcribe-2-nano-q4_k.gguf 8371a9b6f043166d2775094de78bf070f949959abb5739be247c5300b8deb3b6
fetch $PARAKEET_HF/tdt_ctc-110m-q8_0.gguf tdt_ctc-110m-q8_0.gguf 614feee3a990cf0e672b0314f4da0c80ae8da9094507f5ccb7c42e43b5fc5a12
fetch $PARAKEET_HF/silero-vad-f16.gguf silero-vad-f16.gguf 8160489282352accc0e95925c2f6bf3d76fb8f7bccdce5c7e46808cb15e8443c
cd ..

# Both engines are built with AVX2 and FMA on and everything newer off.
GGML_FLAGS="-DGGML_NATIVE=OFF -DGGML_AVX=ON -DGGML_AVX2=ON -DGGML_FMA=ON -DGGML_F16C=ON -DGGML_BMI2=ON \
 -DGGML_AVX512=OFF -DGGML_AVX512_VBMI=OFF -DGGML_AVX512_VNNI=OFF -DGGML_AVX512_BF16=OFF -DGGML_AVX_VNNI=OFF -DGGML_AMX_TILE=OFF"
if [ ! -x src/crispasr/build/bin/crispasr ]; then
  git clone -q https://github.com/CrispStrobe/CrispASR.git src/crispasr
  git -C src/crispasr checkout -q $CRISPASR_REV
  git -C src/crispasr submodule update --init ggml third_party/c2pa-audio
  cmake -S src/crispasr -B src/crispasr/build -DCMAKE_BUILD_TYPE=Release $GGML_FLAGS \
    -DCRISPASR_BUILD_TESTS=OFF -DCRISPASR_BUILD_SERVER=OFF
  cmake --build src/crispasr/build -j"$(nproc)"
fi
if [ ! -x src/parakeet/build/examples/cli/parakeet-cli ]; then
  git clone -q https://github.com/mudler/parakeet.cpp.git src/parakeet
  git -C src/parakeet checkout -q $PARAKEET_REV
  git -C src/parakeet submodule update --init --recursive -q
  cmake -S src/parakeet -B src/parakeet/build -DCMAKE_BUILD_TYPE=Release $GGML_FLAGS \
    -DPARAKEET_BUILD_CLI=ON -DPARAKEET_BUILD_SERVER=OFF -DPARAKEET_BUILD_TESTS=OFF \
    -DPARAKEET_WITH_CED=OFF -DPARAKEET_WITH_VOICEDETECT=OFF
  cmake --build src/parakeet/build -j"$(nproc)"
fi

# Audio: two public NPR episodes by feed guid. The enclosure is read from the
# live feed (dynamic ad insertion means two fetches may differ by seconds), so
# the wav's length and sha256 are recorded in audio/SHA256SUMS.
episode() { # name feed guid
  [ -f "audio/$1.wav" ] && return 0
  curl -fsSL "$2" -o "audio/$1.xml"
  url=$(python3 -I - "audio/$1.xml" "$3" <<'PY'
import html, re, sys
t = open(sys.argv[1]).read()
for m in re.finditer(r"<item>.*?</item>", t, re.S):
    if sys.argv[2] in m.group(0):
        print(html.unescape(re.search(r'enclosure[^>]*url="([^"]+)"', m.group(0)).group(1)))
        break
else:
    sys.exit("guid not in feed (the feed keeps only recent episodes): pass your own wav in audio/")
PY
)
  curl -fsSL -A "Mozilla/5.0" "$url" -o "audio/$1.mp3"
  ffmpeg -loglevel error -y -i "audio/$1.mp3" -ar 16000 -ac 1 "audio/$1.wav"
}
episode upfirst https://feeds.npr.org/510318/podcast.xml dd45e198-1161-436c-b229-e68d51cddd5f
episode planetmoney https://feeds.npr.org/510289/podcast.xml c1a4114a-d661-4e44-8e4b-6f0c0833878c
( cd audio && sha256sum ./*.wav > SHA256SUMS )

python3 -I "$HERE/bench-cohere-transcribe.py" run --out out --audio audio/upfirst.wav audio/planetmoney.wav \
  --threads "$THREADS" --crispasr src/crispasr/build/bin/crispasr --cohere-models models \
  --parakeet src/parakeet/build/examples/cli/parakeet-cli --parakeet-model models/tdt_ctc-110m-q8_0.gguf \
  --vad-model models/silero-vad-f16.gguf
for a in upfirst planetmoney; do
  python3 -I "$HERE/bench-cohere-transcribe.py" compare --out out --audio-name "$a" --ref "$a.parakeet-110m-q8.t${THREADS%%,*}.json"
done
