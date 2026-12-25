#!/usr/bin/python3 -I
"""check-store-aab.py <aab>

Reads a store .aab back and says whether it is what archive-android-store.sh makes: the .aab extension, base/manifest/AndroidManifest.xml, a non-empty shared library
for BOTH arm64-v8a and armeabi-v7a, and a JAR signature (META-INF/MANIFEST.MF and a .RSA, .EC or .DSA block). When a working jarsigner is found (JAVA_HOME, else
Homebrew's openjdk@21, else PATH) `jarsigner -verify` must also say the jar is verified; its exit status alone is 0 for an unsigned jar, and it must report no unsigned entries. It does not read the package id
or version out of the protobuf manifest, and it cannot tell an upload key from another key. Exit 0 and a summary on stdout, or exit 1 and the reason on stderr."""
import os, re, shutil, subprocess, sys, zipfile

ABIS = ("arm64-v8a", "armeabi-v7a")
MANIFEST = "base/manifest/AndroidManifest.xml"


def no(message):
    sys.stderr.write("check-store-aab: " + message + "\n")
    sys.exit(1)


def jarsigner():
    """A jarsigner that runs, or None. JAVA_HOME, when set, is the only place looked (macOS's /usr/bin/jarsigner is a stub that fails without a JDK)."""
    if os.environ.get("JAVA_HOME"):
        candidates = [os.path.join(os.environ["JAVA_HOME"], "bin", "jarsigner")]
    else:
        candidates = ["/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home/bin/jarsigner", shutil.which("jarsigner")]
    for tool in candidates:
        try:
            if tool and subprocess.run([tool, "-help"], capture_output=True).returncode == 0:
                return tool
        except OSError:
            pass
    return None


def main(argv):
    if len(argv) != 1:
        no("usage: check-store-aab.py <aab>")
    path = argv[0]
    if not path.endswith(".aab"):
        no("not an .aab by its name: " + path)
    if not os.path.isfile(path):
        no("no such file: " + path)
    try:
        with zipfile.ZipFile(path) as bundle:
            if bundle.testzip() is not None:
                no("the bundle is damaged (a CRC does not match)")
            sizes = {entry.filename: entry.file_size for entry in bundle.infolist()}
    except (zipfile.BadZipFile, OSError):
        no("not a zip archive: " + path)
    if not sizes.get(MANIFEST):
        no("the bundle has no " + MANIFEST)
    for abi in ABIS:
        libraries = [name for name in sizes if re.fullmatch("base/lib/" + abi + r"/[^/]+\.so", name)]
        if not libraries or not all(sizes[name] for name in libraries):
            no("base/lib/%s/ holds no library, or an empty one: the bundle must carry %s" % (abi, " and ".join(ABIS)))
    if not sizes.get("META-INF/MANIFEST.MF") or not any(re.fullmatch(r"META-INF/[^/]+\.(RSA|EC|DSA)", name) for name in sizes):
        no("the bundle is unsigned (no META-INF/MANIFEST.MF with a .RSA, .EC or .DSA block)")
    tool = jarsigner()
    if tool:
        verdict = subprocess.run([tool, "-J-Duser.language=en", "-verify", path], capture_output=True, text=True, errors="replace")
        said = verdict.stdout + verdict.stderr      # an entry added after signing still reads "jar verified", with this warning
        if verdict.returncode != 0 or "jar verified" not in said or "unsigned entries" in said:
            no("jarsigner -verify did not verify the bundle (exit %d)" % verdict.returncode)
    print("check-store-aab: %s holds %s, signature %s" % (os.path.basename(path), " and ".join(ABIS),
                                                          "verified by jarsigner" if tool else "present (no jarsigner to verify it)"))


if __name__ == "__main__":
    main(sys.argv[1:])
