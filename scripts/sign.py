"""Sign the Android release locally using interactive password prompts."""
import os
from pathlib import Path
import re
import subprocess
import tempfile

from versions import ROOT, check

UNSIGNED = ROOT / "agents/android/app/build/outputs/apk/release/app-release-unsigned.apk"
SIGNED = ROOT / "dist/android-agent.apk"


def tool(name):
    sdk = os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT")
    return str(Path(sdk) / "build-tools/35.0.0" / name) if sdk else name


def fingerprint():
    digest = os.getenv("REIN_CERT_SHA256", "").replace(":", "").lower()
    if not re.fullmatch("[0-9a-f]{64}", digest):
        raise ValueError("Set REIN_CERT_SHA256 to the trusted signing certificate SHA-256")
    return digest


def verify(apk):
    expected = fingerprint()
    certs = subprocess.check_output([tool("apksigner"), "verify", "--print-certs", apk], text=True)
    digests = re.findall(r"^Signer #\d+ certificate SHA-256 digest: (\w+)$", certs, re.M)
    if digests != [expected] or "CN=Android Debug" in certs:
        raise ValueError("Unexpected signing certificate or Android debug key")
    version, build = check()
    metadata = subprocess.check_output([tool("aapt"), "dump", "badging", apk], text=True)
    package = f"package: name='io.rein.agent' versionCode='{build}' versionName='{version}'"
    if not metadata.startswith(package) or "application-debuggable" in metadata:
        raise ValueError(f"Expected non-debuggable {package}")


def main():
    fingerprint()
    check()
    key = Path(os.environ["REIN_KEYSTORE"]).expanduser().resolve(strict=True)
    if key.is_relative_to(ROOT):
        raise ValueError("Keep the keystore outside the checkout")
    SIGNED.parent.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=SIGNED.parent) as tmp:
        apk = Path(tmp) / "agent.apk"
        subprocess.run([tool("zipalign"), "-c", "4", UNSIGNED], check=True)
        subprocess.run([tool("apksigner"), "sign", "--ks", key, "--ks-key-alias",
                        os.environ["REIN_KEY_ALIAS"], "--out", apk, UNSIGNED], check=True)
        verify(apk)
        apk.replace(SIGNED)
    print("Verified", SIGNED)


if __name__ == "__main__":
    main()
