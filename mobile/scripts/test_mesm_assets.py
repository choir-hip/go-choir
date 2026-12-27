"""Failure list: silent cast drift, absent notices, damaged weights, links and unexpected files."""
from pathlib import Path
import runpy
import tempfile
import unittest

CHECK = Path(__file__).with_name("check-mesm-assets.py")


class CompactAssets(unittest.TestCase):
    def test_cast_and_pins(self):
        mod = runpy.run_path(str(CHECK))
        assets = mod["compact_assets"]()
        names = {a.path for a in assets}
        self.assertEqual(len(names), 21)
        self.assertEqual({p for p in names if p.startswith("voices/")},
                         {"voices/miles.pdn", "voices/maeve.pdn", "voices/hadley.pdn"})
        self.assertTrue({"LICENSE", "NOTICE", "v3/models/v3.pdn", "pv/engine/pdn.wasm"} <= names)
        self.assertEqual(sum(a.bytes for a in assets), 19496443)
        for bad in ["", "['heart']", "['heart', 'miles', 'maeve', 'fake']",
                    "['heart', 'miles', 'miles', 'hadley']"]:
            with self.assertRaises(ValueError):
                mod["compact_assets"]("export const COMPACT_ROTATION_CAST: readonly string[] = Object.freeze(" + bad + ");")

    def test_invalid_tree(self):
        mod = runpy.run_path(str(CHECK))
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for a in mod["compact_assets"]():
                path = root / a.path
                path.parent.mkdir(parents=True, exist_ok=True)
                path.touch()
            with self.assertRaisesRegex(mod["Refused"], "LICENSE is 0 bytes"):
                mod["verify"](root)
            (root / "NOTICE").unlink()
            with self.assertRaisesRegex(mod["Refused"], "missing NOTICE"):
                mod["verify"](root)
            (root / "NOTICE").symlink_to(root / "LICENSE")
            with self.assertRaisesRegex(mod["Refused"], "symlink"):
                mod["verify"](root)
            (root / "NOTICE").unlink()
            (root / "NOTICE").touch()
            (root / "extra").touch()
            with self.assertRaisesRegex(mod["Refused"], "unexpected file"):
                mod["verify"](root)
