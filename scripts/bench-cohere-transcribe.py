#!/usr/bin/env python3
"""Benchmark Cohere Transcribe 2 Nano (CrispASR GGUF) against parakeet.cpp.

Station S1 research (docs/reference/COHERE-TRANSCRIBE-2-NANO.md). Standard
library only; runs on macOS and Linux (a GitHub x86 runner).

  bench-cohere-transcribe.py run --out DIR --audio A.wav [B.wav ...]
      --threads 1,6 --crispasr BIN --cohere-models DIR --quants q8_0,q5_k,q4_k
      --parakeet BIN --parakeet-model M.gguf --vad-model V.gguf

  bench-cohere-transcribe.py compare --out DIR --audio-name NAME

`run` executes every (engine, quant, audio, threads) once, one at a time
(never two jobs at once: that would spoil the real-time factor), and appends
a JSON line to DIR/results.jsonl with wall seconds, audio seconds, the
real-time factor (wall / audio), the peak resident set of that child (from
wait4, not a shared maximum) and the machine's CPU flags. `compare` reads
the transcripts and reports, for each pair, the word disagreement rate and
how far the word start times differ on the words both engines wrote.
"""
import argparse, difflib, json, os, platform, re, statistics, subprocess, sys, time, wave


def audio_seconds(path):
    with wave.open(path, "rb") as w:
        return w.getnframes() / w.getframerate()


def cpu_flags():
    try:
        if platform.system() == "Linux":
            t = open("/proc/cpuinfo").read()
            fl = re.search(r"^flags\s*:(.*)$", t, re.M).group(1).split()
            return {k: (k in fl) for k in ("avx", "avx2", "avx512f", "avx512_vnni", "avx_vnni", "fma")}
        out = subprocess.run(["sysctl", "-n", "machdep.cpu.brand_string"], capture_output=True, text=True).stdout.strip()
        return {"brand": out}
    except Exception as e:  # a flag read failing is recorded, never read as absence
        return {"error": str(e)}


def timed(cmd, stdout_path=None):
    t0 = time.monotonic()
    out = open(stdout_path, "wb") if stdout_path else subprocess.DEVNULL
    p = subprocess.Popen(cmd, stdout=out, stderr=subprocess.DEVNULL)
    _, status, ru = os.wait4(p.pid, 0)
    wall = time.monotonic() - t0
    if stdout_path:
        out.close()
    rss = ru.ru_maxrss * (1 if platform.system() == "Darwin" else 1024)  # bytes on macOS, KiB on Linux
    return os.waitstatus_to_exitcode(status), wall, rss / (1 << 30)


def cmd_run(a):
    os.makedirs(a.out, exist_ok=True)
    threads = [int(x) for x in a.threads.split(",")]
    jobs = []
    for q in [x for x in a.quants.split(",") if x]:
        model = os.path.join(a.cohere_models, f"cohere-transcribe-2-nano-{q}.gguf")
        jobs.append(("cohere-" + q, q, model))
    if a.parakeet:
        jobs.append(("parakeet-110m-q8", "q8_0", a.parakeet_model))
    for wav in a.audio:
        name = os.path.splitext(os.path.basename(wav))[0]
        dur = audio_seconds(wav)
        for label, q, model in jobs:
            for t in threads:
                if label.startswith("cohere"):
                    base = os.path.join(a.out, f"{name}.{label}.t{t}")
                    cmd = [a.crispasr, "-m", model, "-f", wav, "-l", "en", "-t", str(t), "-ojf", "-of", base]
                    rc, wall, rss = timed(cmd)
                    transcript = base + ".json"
                else:
                    transcript = os.path.join(a.out, f"{name}.{label}.t{t}.json")
                    cmd = [a.parakeet, "transcribe", "--model", model, "--input", wav, "--vad", "--vad-model", a.vad_model,
                           "--threads", str(t), "--timestamps", "--json"]
                    rc, wall, rss = timed(cmd, transcript)
                rec = {"audio": name, "audio_s": round(dur, 1), "engine": label, "quant": q, "threads": t, "exit": rc,
                       "wall_s": round(wall, 1), "rtf": round(wall / dur, 4), "x_realtime": round(dur / wall, 1),
                       "peak_rss_gib": round(rss, 2), "transcript": os.path.basename(transcript),
                       "machine": platform.platform(), "cpu": cpu_flags(), "ncpu": os.cpu_count()}
                with open(os.path.join(a.out, "results.jsonl"), "a") as f:
                    f.write(json.dumps(rec) + "\n")
                print(json.dumps({k: rec[k] for k in ("audio", "engine", "threads", "exit", "wall_s", "x_realtime", "peak_rss_gib")}), flush=True)


def norm(w):
    return re.sub(r"[^a-z0-9']", "", w.lower())


def load_words(path):
    d = json.load(open(path))
    out = []
    if "transcription" in d:  # CrispASR -ojf
        for seg in d["transcription"]:
            for w in seg.get("words", []):
                out.append((w["text"], w["offsets"]["from"] / 1000.0, w["offsets"]["to"] / 1000.0))
    else:  # parakeet-cli --json
        for w in d["words"]:
            out.append((w["w"], w["start"], w["end"]))
    return [(norm(t), s, e) for t, s, e in out if norm(t)]


def pct(xs, p):
    xs = sorted(xs)
    return xs[min(len(xs) - 1, int(p * len(xs)))] if xs else float("nan")


def cmd_compare(a):
    names = sorted(f for f in os.listdir(a.out) if f.startswith(a.audio_name + ".") and f.endswith(".json"))
    ref_name = a.ref or next(f for f in names if "parakeet" in f)
    ref = load_words(os.path.join(a.out, ref_name))
    print(f"reference {ref_name}: {len(ref)} words")
    for f in names:
        if f == ref_name:
            continue
        hyp = load_words(os.path.join(a.out, f))
        sm = difflib.SequenceMatcher(None, [w[0] for w in ref], [w[0] for w in hyp], autojunk=False)
        sub = ins = dele = 0
        deltas = []
        for op, i1, i2, j1, j2 in sm.get_opcodes():
            if op == "equal":
                deltas += [abs(ref[i1 + k][1] - hyp[j1 + k][1]) for k in range(i2 - i1)]
            else:
                sub += min(i2 - i1, j2 - j1)
                dele += max(0, (i2 - i1) - (j2 - j1))
                ins += max(0, (j2 - j1) - (i2 - i1))
        n = len(ref)
        print(f"{f}: words {len(hyp)} disagree {(sub + ins + dele) / n:.3f} (sub {sub} ins {ins} del {dele}) "
              f"matched {len(deltas)} start-delta s median {statistics.median(deltas):.2f} p90 {pct(deltas, .9):.2f} p99 {pct(deltas, .99):.2f}")


def main():
    p = argparse.ArgumentParser()
    sp = p.add_subparsers(dest="cmd", required=True)
    r = sp.add_parser("run")
    r.add_argument("--out", required=True)
    r.add_argument("--audio", nargs="+", required=True)
    r.add_argument("--threads", default="1,6")
    r.add_argument("--crispasr", required=True)
    r.add_argument("--cohere-models", required=True)
    r.add_argument("--quants", default="q8_0,q5_k,q4_k")
    r.add_argument("--parakeet", default="")
    r.add_argument("--parakeet-model", default="")
    r.add_argument("--vad-model", default="")
    c = sp.add_parser("compare")
    c.add_argument("--out", required=True)
    c.add_argument("--audio-name", required=True)
    c.add_argument("--ref", default="")
    a = p.parse_args()
    {"run": cmd_run, "compare": cmd_compare}[a.cmd](a)


if __name__ == "__main__":
    sys.exit(main())
