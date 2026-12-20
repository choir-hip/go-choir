"""Tests for scripts/measure-autocapital-ref, run with fake engines (no model, no network).

  python3 -I scripts/measure_autocapital_ref_test.py
"""
import importlib.machinery
import importlib.util
import json
import os
import stat
import struct
import sys
import tempfile
import unittest
import wave

HERE = os.path.dirname(os.path.abspath(__file__))
loader = importlib.machinery.SourceFileLoader("measure_ref", os.path.join(HERE, "measure-autocapital-ref"))
spec = importlib.util.spec_from_loader("measure_ref", loader)
m = importlib.util.module_from_spec(spec)
loader.exec_module(m)


def write_wav(path, seconds, rate=16000, tone=0):
    with wave.open(path, "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(rate)
        w.writeframes(b"".join(struct.pack("<h", tone) for _ in range(int(seconds * rate))))


def write_text(path, text):
    with open(path, "w") as f:
        f.write(text)


def write_exe(path, body):
    with open(path, "w") as f:
        f.write("#!/bin/sh\n" + body)
    os.chmod(path, os.stat(path).st_mode | stat.S_IEXEC)


class MeasureRefTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.d = self.tmp.name
        self.wav = os.path.join(self.d, "ref.wav")
        write_wav(self.wav, 2.0)
        self.model = os.path.join(self.d, "m.tstt")
        write_text(self.model, "model")
        self.stt = os.path.join(self.d, "tstt")
        write_exe(self.stt, 'echo \'{"text": "the quick brown fox", "words": []}\'\n')
        self.text = os.path.join(self.d, "t.txt")
        write_text(self.text, "hello world")
        # A fake TTS writes a 1.5 second WAV to the {out_wav} path it is given.
        self.tts = os.path.join(self.d, "tts.py")
        write_text(self.tts,
            "import sys, wave\nw = wave.open(sys.argv[2], 'wb'); w.setnchannels(1); w.setsampwidth(2); w.setframerate(16000)\n"
            "w.writeframes(b'\\x00\\x00' * 24000); w.close()\n")

    def tearDown(self):
        self.tmp.cleanup()

    def run_cli(self, label, out, tts=True, stt=True):
        argv = ["run", "--host-label", label, "--repeat", "2", "--out", out]
        if stt:
            argv += ["--stt-bin", self.stt, "--stt-model", self.model, "--stt-wav", self.wav, "--stt-label", "fake-tstt"]
        if tts:
            argv += ["--tts-cmd", "%s %s {text_file} {out_wav}" % (sys.executable, self.tts), "--tts-text-file", self.text, "--tts-label", "fake-tts"]
        self.assertEqual(m.main(argv), 0)
        with open(out) as f:
            return json.load(f)

    def test_run_records_costs_hashes_and_the_host(self):
        doc = self.run_cli("node-a", os.path.join(self.d, "a.json"))
        self.assertEqual(doc["schema"], m.SCHEMA)
        self.assertEqual(doc["host"]["label"], "node-a")
        self.assertIn("cpu_model", doc["host"])
        stt, tts = doc["stt"], doc["tts"]
        self.assertAlmostEqual(stt["audio_seconds"], 2.0)
        self.assertEqual(stt["threads"], 1)
        self.assertEqual(stt["output_text"], "the quick brown fox")
        self.assertTrue(stt["repeat_identical"])
        self.assertEqual(len(stt["runs"]), 2)
        self.assertGreater(stt["real_time_factor"], 0)
        self.assertIsNotNone(stt["cpu_seconds_per_audio_second"])
        self.assertAlmostEqual(tts["audio_seconds"], 1.5)
        self.assertTrue(tts["repeat_identical"])
        self.assertEqual(len(stt["model_sha256"]), 64)

    def test_an_engine_not_given_is_skipped_with_a_reason(self):
        doc = self.run_cli("mac", os.path.join(self.d, "m.json"), tts=False, stt=False)
        self.assertIn("skipped", doc["stt"])
        self.assertIn("skipped", doc["tts"])

    def test_compare_reports_identity_and_word_error(self):
        a = self.run_cli("node-a", os.path.join(self.d, "a.json"))
        b = self.run_cli("node-b", os.path.join(self.d, "b.json"))
        out = m.compare([a, b])
        self.assertTrue(out["stt"]["bit_identical_across_hosts"])
        self.assertEqual(out["stt"]["max_wer"], 0.0)
        self.assertEqual(out["problems"], [])
        # A host whose engine heard one word differently is a measured divergence.
        c = json.loads(json.dumps(b))
        c["host"]["label"] = "mac"
        c["stt"]["output_text"] = "the quick brown fix"
        c["stt"]["output_sha256"] = m.sha256_text(c["stt"]["output_text"])
        out = m.compare([a, c])
        self.assertFalse(out["stt"]["bit_identical_across_hosts"])
        self.assertAlmostEqual(out["stt"]["max_wer"], 0.25)

    def test_compare_refuses_different_inputs(self):
        a = self.run_cli("node-a", os.path.join(self.d, "a.json"))
        b = json.loads(json.dumps(a))
        b["host"]["label"] = "node-b"
        b["stt"]["input_sha256"] = "0" * 64
        out = m.compare([a, b])
        self.assertTrue(any("different input" in p for p in out["problems"]))

    def test_wer(self):
        self.assertEqual(m.wer("a b c d", "a b c d"), 0.0)
        self.assertAlmostEqual(m.wer("a b c d", "a x c d"), 0.25)
        self.assertEqual(m.wer("", ""), 0.0)

    def test_tts_command_must_name_both_placeholders(self):
        with self.assertRaises(RuntimeError):
            args = type("A", (), {"tts_cmd": "echo hi", "tts_text_file": self.text, "repeat": 1, "timeout": 5, "tts_label": "", "tts_threads": 1})()
            m.measure_tts(args)

    def test_output_carries_no_money_field(self):
        doc = self.run_cli("node-a", os.path.join(self.d, "a.json"))
        blob = json.dumps(doc).lower()
        for bad in ("usd", "dollar", "price", "balance", "credit"):
            self.assertNotIn(bad, blob)


if __name__ == "__main__":
    unittest.main()
