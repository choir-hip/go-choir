#!/usr/bin/env python3
"""archive-android-store.sh, check-store-aab.py and the signing pass-through of exact-env.sh. No Gradle, no Exact: a temporary mobile/ tree holds the real
scripts and stubs for everything native; BUN is a stub that records what it was given and writes a synthetic .aab.

    python3 -m unittest mobile/scripts/test_archive_android_store.py

Failure list (what must not happen):
  F1 a development identity (AR_VARIANT, AR_APP_ID, AR_APP_NAME, AR_APP_JSON) reaches a store build
  F2 a build outside the build tree, or with ALLOW_NO_MODELS
  F3 a build with a signing variable missing or an unreadable keystore (Gradle would fall back to the debug key)
  F4 a refusal, or the output, prints a password; a password lands in the arguments of the Exact command
  F5 the signing variables are dropped by `env -i`, or invented when the caller set none
  F6 one versionCode given twice; a default at or below the record; a refusal burns a number
  F7 Exact fails, names no artifact, or writes a bundle that is wrong, and the script still succeeds
  F8 a bundle with one ABI, an empty library, no signature, no manifest or another extension passes the check
  F9 the 32-bit Hermes bundle directory, the only way to name one, is dropped by `env -i`
"""
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest import mock
import warnings
import zipfile

SCRIPTS = Path(__file__).resolve().parent
SIGNING = ("EXACT_KEYSTORE", "EXACT_KEYSTORE_PASSWORD", "EXACT_KEY_ALIAS", "EXACT_KEY_PASSWORD")
STORE_PASSWORD = "store-pw 'quoted' $HOME \\ s3cret"
KEY_PASSWORD = "key-pw-s3cret-7Q"
HERMES = "HERMES_LEAN_SYS_DIR_armv7_linux_androideabi"

GOOD = {
    "base/manifest/AndroidManifest.xml": b"manifest",
    "base/lib/arm64-v8a/libexactcanvas.so": b"\x7fELF64",
    "base/lib/armeabi-v7a/libexactcanvas.so": b"\x7fELF32",
    "META-INF/MANIFEST.MF": b"Manifest-Version: 1.0\n",
    "META-INF/UPLOAD.RSA": b"signature",
}


def write_zip(path, entries):
    with zipfile.ZipFile(path, "w") as bundle:
        for name, data in entries.items():
            bundle.writestr(name, data)


def executable(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)
    path.chmod(0o755)


def fake_java(root, said="jar verified.", status=0):
    executable(root / "bin" / "jarsigner", f'#!/bin/sh\n[ "$1" != -help ] || exit 0\necho "{said}"\nexit {status}\n')
    return str(root)


class CheckStoreAab(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.java = fake_java(self.tmp / "java")

    def check(self, entries=None, name="app.aab", java=None, write=True, path=None):
        aab = self.tmp / name
        if write:
            write_zip(aab, GOOD if entries is None else entries)
        return subprocess.run(["/usr/bin/python3", "-I", str(SCRIPTS / "check-store-aab.py"), str(aab)],
                              capture_output=True, text=True, env={"JAVA_HOME": java or self.java, "PATH": path or "/usr/bin:/bin"})

    def refused(self, result, said):
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn(said, result.stderr)

    def without(self, prefix):
        return {k: v for k, v in GOOD.items() if not k.startswith(prefix)}

    def test_signed_dual_abi_bundle_passes(self):
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("arm64-v8a", result.stdout)
        self.assertIn("armeabi-v7a", result.stdout)

    def test_every_signature_block_kind_passes(self):
        for kind in ("RSA", "EC", "DSA"):
            entries = self.without("META-INF/UPLOAD")
            entries[f"META-INF/UPLOAD.{kind}"] = b"signature"
            self.assertEqual(self.check(entries).returncode, 0, kind)

    def test_single_abi_is_refused(self):
        self.refused(self.check(self.without("base/lib/armeabi-v7a/")), "armeabi-v7a")
        self.refused(self.check(self.without("base/lib/arm64-v8a/")), "arm64-v8a")

    def test_empty_library_is_refused(self):
        self.refused(self.check(dict(GOOD, **{"base/lib/armeabi-v7a/libexactcanvas.so": b""})), "armeabi-v7a")

    def test_unsigned_is_refused(self):
        self.refused(self.check(self.without("META-INF/UPLOAD")), "unsigned")
        self.refused(self.check(self.without("META-INF/MANIFEST.MF")), "unsigned")

    def test_jarsigner_verdict_is_read_not_only_its_status(self):
        said = fake_java(self.tmp / "unsigned-java", "jar is unsigned.", 0)
        self.refused(self.check(java=said), "jarsigner")
        added = fake_java(self.tmp / "added-java", "jar verified. This jar contains unsigned entries which have not been integrity-checked.", 0)
        self.refused(self.check(java=added), "jarsigner")
        failed = fake_java(self.tmp / "bad-java", "jarsigner: java.lang.SecurityException", 1)
        self.refused(self.check(java=failed), "jarsigner")
        signer_err = fake_java(self.tmp / "signer-err-java", "jar verified.\nWarning: This jar contains entries with signer errors.", 0)
        self.refused(self.check(java=signer_err), "jarsigner")

    def test_jarsigner_falls_back_to_homebrew_and_path_when_java_home_missing(self):
        spec = importlib.util.spec_from_file_location("check_store_aab", SCRIPTS / "check-store-aab.py")
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        brew_jdk = self.tmp / "brew-jdk"
        path_jdk = self.tmp / "path-jdk"
        fake_java(brew_jdk)
        fake_java(path_jdk)
        missing = str(self.tmp / "no-such-jdk")
        with mock.patch.object(mod, "HOMEBREW_JARSIGNER", str(brew_jdk / "bin" / "jarsigner")), \
             mock.patch.dict(os.environ, {"JAVA_HOME": missing, "PATH": f"{path_jdk / 'bin'}:/usr/bin:/bin"}):
            self.assertEqual(mod.jarsigner(), str(brew_jdk / "bin" / "jarsigner"))
        with mock.patch.object(mod, "HOMEBREW_JARSIGNER", str(self.tmp / "no-brew-jarsigner")), \
             mock.patch.dict(os.environ, {"JAVA_HOME": missing, "PATH": f"{path_jdk / 'bin'}:/usr/bin:/bin"}):
            self.assertEqual(mod.jarsigner(), str(path_jdk / "bin" / "jarsigner"))

    def test_duplicate_and_symlink_entries_are_refused(self):
        dup = self.tmp / "dup.aab"
        with warnings.catch_warnings():
            warnings.simplefilter("ignore", UserWarning)
            with zipfile.ZipFile(dup, "w") as bundle:
                for name, data in GOOD.items():
                    bundle.writestr(name, data)
                bundle.writestr("base/manifest/AndroidManifest.xml", b"duplicate")
        self.refused(self.check(name="dup.aab", write=False), "duplicate entry")

        sym = self.tmp / "sym.aab"
        with zipfile.ZipFile(sym, "w") as bundle:
            for name, data in GOOD.items():
                bundle.writestr(name, data)
            info = zipfile.ZipInfo("base/lib/arm64-v8a/link.so")
            info.external_attr = 0o120777 << 16
            bundle.writestr(info, b"target.so")
        self.refused(self.check(name="sym.aab", write=False), "symlink entry")

    def test_missing_manifest_is_refused(self):
        self.refused(self.check(self.without("base/manifest/")), "AndroidManifest.xml")

    def test_wrong_extension_is_refused(self):
        self.refused(self.check(name="app.apk"), ".aab")

    def test_missing_file_and_non_zip_are_refused(self):
        self.refused(self.check(name="none.aab", write=False), "no such file")
        (self.tmp / "text.aab").write_text("not a zip")
        self.refused(self.check(name="text.aab", write=False), "not a zip")


# The stub for `bun exact.mjs android --bundle ... --json`: records its arguments and environment, writes the bundle it is told to.
BUN_STUB = r"""#!/bin/sh
printf '%s\n' "$@" > "$STUB/args"
/usr/bin/env > "$STUB/env"
[ ! -e "$STUB/fail" ] || exit 7
[ -e "$STUB/silent" ] || { mkdir -p "$STUB/out" && cp "$STUB/bundle.aab" "$STUB/out/app-release.aab"; printf '{"path":"%s","target":"android","trust":"production"}\n' "$STUB/out/app-release.aab"; }
"""


class ArchiveAndroidStore(unittest.TestCase):
    def setUp(self):
        self.tmp = Path(tempfile.mkdtemp()).resolve()
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.stub = self.tmp / "stub"
        self.stub.mkdir()
        write_zip(self.stub / "bundle.aab", GOOD)
        mobile = self.tmp / "mobile"
        scripts = mobile / "scripts"
        (mobile / "AutoradioLab").mkdir(parents=True)
        scripts.mkdir()
        shutil.copy(SCRIPTS.parent / "AutoradioLab" / "app.json", mobile / "AutoradioLab")
        for name in ("archive-android-store.sh", "check-store-aab.py", "exact-env.sh", "app-identity.sh"):
            shutil.copy(SCRIPTS / name, scripts)
        for name in ("check-exact-pin.sh", "stage-app.sh", "gen-build-info.sh"):
            executable(scripts / name, "#!/bin/sh\nexit 0\n")
        executable(scripts / "build-tree.sh", f'#!/bin/sh\n[ "$1" != path ] || {{ echo elsewhere; exit 0; }}\n[ ! -e "{self.stub}/not-tree" ]\n')
        (scripts / "check-android-model-runtime.py").write_text("")
        # STUB reaches the stub through its own text: `env -i` would drop a variable.
        executable(self.stub / "bun", BUN_STUB.replace("$STUB", str(self.stub)))
        self.script = scripts / "archive-android-store.sh"
        self.out = self.tmp / "store"
        keystore = self.tmp / "upload.jks"
        keystore.write_text("keystore")
        self.env = {
            "HOME": str(self.tmp), "PATH": "/usr/bin:/bin", "BUN": str(self.stub / "bun"),
            "JAVA_HOME": fake_java(self.tmp / "java"), "AR_ANDROID_STORE_OUT_DIR": str(self.out),
            "EXACT_KEYSTORE": str(keystore), "EXACT_KEYSTORE_PASSWORD": STORE_PASSWORD,
            "EXACT_KEY_ALIAS": "upload", "EXACT_KEY_PASSWORD": KEY_PASSWORD,
        }

    def run_script(self, **changes):
        env = {k: v for k, v in dict(self.env, **changes).items() if v is not None}
        result = subprocess.run(["/bin/sh", str(self.script)], capture_output=True, text=True, env=env, cwd=self.tmp)
        for secret in (STORE_PASSWORD, KEY_PASSWORD):
            self.assertNotIn(secret, result.stdout + result.stderr)
        return result

    def claims(self):
        claims = self.out / "claims"
        return sorted(int(p.name) for p in claims.iterdir()) if claims.is_dir() else []

    def child_env(self):
        return dict(line.split("=", 1) for line in (self.stub / "env").read_text().splitlines() if "=" in line)

    def refused(self, said, **changes):
        result = self.run_script(**changes)
        self.assertEqual(result.returncode, 1, result.stdout + result.stderr)
        self.assertIn(said, result.stderr)
        self.assertFalse((self.stub / "args").exists(), "Exact ran after a refusal")
        return result

    def test_a_signed_dual_abi_bundle_is_built_and_copied(self):
        result = self.run_script(AR_BUILD_NUMBER="41")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue((self.out / "Autoradio-1-1.1-41.aab").is_file())
        self.assertEqual((self.stub / "args").read_text().split(),
                         ["exact.mjs", "android", "--bundle", "--abis", "arm64-v8a,armeabi-v7a", "--json"])
        child = self.child_env()
        for name in SIGNING:
            self.assertEqual(child[name], self.env[name], name)
        self.assertEqual((child["EXACT_VERSION"], child["EXACT_BUILD_NUMBER"], child["APP_ID"]), ("1.1", "41", "news.choir.autoradio"))
        self.assertNotIn("EXACT_VARIANT", child)
        self.assertNotIn(HERMES, child)

    def test_the_armv7_hermes_directory_passes_when_named(self):
        result = self.run_script(**{HERMES: "/some where/hermes"})
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.child_env()[HERMES], "/some where/hermes")

    def test_a_relative_keystore_is_made_absolute(self):
        self.assertEqual(self.run_script(EXACT_KEYSTORE="upload.jks").returncode, 0)
        self.assertEqual(self.child_env()["EXACT_KEYSTORE"], str(self.tmp / "upload.jks"))

    def test_exact_env_passes_no_signing_variable_the_caller_did_not_set(self):
        sh = f'HERE="{self.tmp}/mobile"; . "$HERE/scripts/exact-env.sh"; exact_run android'
        env = {"HOME": str(self.tmp), "PATH": "/usr/bin:/bin", "BUN": self.env["BUN"], "UNRELATED_SECRET": "x"}
        result = subprocess.run(["/bin/sh", "-c", sh], capture_output=True, text=True, env=env)
        self.assertEqual(result.returncode, 0, result.stderr)
        child = self.child_env()
        for name in SIGNING + ("UNRELATED_SECRET", HERMES):
            self.assertNotIn(name, child)

    def test_exact_env_refuses_line_break_in_signing_variable(self):
        sh = f'HERE="{self.tmp}/mobile"; . "$HERE/scripts/exact-env.sh"; exact_run android'
        env = dict(self.env, EXACT_KEY_PASSWORD="two\nlines")
        result = subprocess.run(["/bin/sh", "-c", sh], capture_output=True, text=True, env=env)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("line break", result.stderr)
        self.assertNotIn("two\nlines", result.stdout + result.stderr)
        self.assertFalse((self.stub / "args").exists())

    def test_non_exact_helpers_never_see_signing_passwords(self):
        stage_env = self.stub / "stage-env"
        jarsigner_env = self.stub / "jarsigner-env"
        executable(self.tmp / "mobile" / "scripts" / "stage-app.sh", f'#!/bin/sh\n/usr/bin/env > "{stage_env}"\nexit 0\n')
        executable(self.tmp / "java" / "bin" / "jarsigner", f'#!/bin/sh\n[ "$1" != -help ] || exit 0\n/usr/bin/env > "{jarsigner_env}"\necho "jar verified."\nexit 0\n')
        result = self.run_script(AR_BUILD_NUMBER="42")
        self.assertEqual(result.returncode, 0, result.stderr)
        for p in (stage_env, jarsigner_env):
            text = p.read_text()
            for name in ("EXACT_KEYSTORE_PASSWORD", "EXACT_KEY_PASSWORD"):
                self.assertNotIn(name, text, f"{p.name} saw {name}")
            for secret in (STORE_PASSWORD, KEY_PASSWORD):
                self.assertNotIn(secret, text, f"{p.name} saw password value")

    def test_development_identities_are_refused(self):
        for name, value in (("AR_VARIANT", "lab"), ("AR_APP_ID", "news.choir.autoradio.lab"), ("AR_APP_NAME", "Autoradio"), ("AR_APP_JSON", "x.json")):
            self.refused(name, **{name: value})
        self.assertEqual(self.claims(), [])

    def test_no_models_and_another_tree_are_refused(self):
        self.refused("ALLOW_NO_MODELS", ALLOW_NO_MODELS="1")
        (self.stub / "not-tree").touch()
        self.refused("build tree")
        self.assertEqual(self.claims(), [])

    def test_missing_signing_variables_and_keystore_are_refused(self):
        for name in SIGNING:
            self.refused(name, **{name: None})
            self.refused(name, **{name: ""})
        self.refused("EXACT_KEYSTORE", EXACT_KEYSTORE=str(self.tmp / "none.jks"))
        self.refused("EXACT_KEYSTORE", EXACT_KEYSTORE=str(self.tmp))
        locked = self.tmp / "locked.jks"
        locked.write_text("keystore")
        locked.chmod(0)
        self.refused("EXACT_KEYSTORE", EXACT_KEYSTORE=str(locked))
        self.refused("line break", EXACT_KEY_PASSWORD="two\nlines")
        self.assertEqual(self.claims(), [])

    def test_a_build_number_is_given_once(self):
        self.assertEqual(self.run_script(AR_BUILD_NUMBER="7").returncode, 0)
        (self.stub / "args").unlink()
        self.refused("already given", AR_BUILD_NUMBER="7")
        for bad in ("0", "07", "x", "1000000000"):
            self.refused("whole number", AR_BUILD_NUMBER=bad)

    def test_default_numbers_only_go_up(self):
        self.assertEqual(self.run_script().returncode, 0)
        first = self.claims()[-1]
        self.assertEqual(self.run_script().returncode, 0)
        self.assertGreater(self.claims()[-1], first)
        (self.out / "last-build").write_text("900000000\n")
        self.assertEqual(self.run_script().returncode, 0)
        self.assertEqual(self.claims()[-1], 900000001)
        self.assertEqual((self.out / "last-build").read_text().strip(), "900000001")
        self.assertEqual(self.run_script(AR_BUILD_NUMBER="5").returncode, 0)
        self.assertEqual((self.out / "last-build").read_text().strip(), "900000001")

    def test_a_lost_record_does_not_give_a_claimed_number_again(self):
        (self.out / "claims").mkdir(parents=True)
        (self.out / "last-build").write_text("900000000\n")
        (self.out / "claims" / "900000001").mkdir()
        self.assertEqual(self.run_script().returncode, 0)
        self.assertEqual(self.claims(), [900000001, 900000002])

    def test_exact_failures_are_failures(self):
        for marker, said in (("fail", "exit 7"), ("silent", "JSON")):
            (self.stub / marker).touch()
            result = self.run_script()
            self.assertEqual(result.returncode, 1, result.stdout)
            self.assertIn(said, result.stderr)
            (self.stub / marker).unlink()

    def test_a_single_abi_bundle_fails_the_script(self):
        write_zip(self.stub / "bundle.aab", {k: v for k, v in GOOD.items() if "armeabi" not in k})
        result = self.run_script()
        self.assertEqual(result.returncode, 1, result.stdout)
        self.assertIn("armeabi-v7a", result.stderr)


class AppJson(unittest.TestCase):
    def test_android_names_no_update_store(self):
        app = json.loads((SCRIPTS.parent / "AutoradioLab" / "app.json").read_text())
        self.assertEqual(app["deploy"]["store"]["android"], "0")


if __name__ == "__main__":
    unittest.main()
