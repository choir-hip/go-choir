#!/usr/bin/env python3
"""Verify the compact iOS Mesm resource directory using the shared Web pins."""
import argparse
import ast
from pathlib import Path
import re
import runpy
import sys

ROOT = Path(__file__).resolve().parents[2]
pins = runpy.run_path(str(ROOT / "scripts/deploy-mesm-tts"))
Refused = pins["Refused"]


def compact_assets(source=None):
    if source is None:
        source = (ROOT / "mobile/AutoradioLab/voice-choice.ts").read_text(encoding="utf-8")
    matches = re.findall(r"^export const COMPACT_ROTATION_CAST: readonly string\[\] = Object\.freeze\((\[.*?\])\);$", source, re.M)
    if len(matches) != 1:
        raise ValueError("expected one literal compact rotation cast")
    cast = ast.literal_eval(matches[0])
    if (not all(isinstance(v, str) and re.fullmatch("[a-z]+", v) for v in cast)
            or len(cast) != 4 or len(set(cast)) != 4 or cast[0] != "heart"):
        raise ValueError("expected Heart followed by three distinct Phonon voices")
    weights = {f"voices/{v}.pdn" for v in cast[1:]}
    _, assets = pins["load_assets"]()
    if not weights.issubset({a.path for a in assets}):
        raise ValueError("compact voice missing from pinned assets")
    return [a for a in assets if not a.path.startswith("voices/") or a.path in weights]


def verify(root):
    return pins["verify_dir"](root, compact_assets())


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("root", type=Path)
    args = parser.parse_args()
    try:
        print(f"Compact Mesm assets verified ({verify(args.root)} bytes)")
    except (OSError, ValueError, SyntaxError, Refused) as error:
        sys.exit(f"check-mesm-assets: {error}")
