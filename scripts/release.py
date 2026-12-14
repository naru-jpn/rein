"""Build standalone archives locally. Never upload artifacts or sign an APK."""
import hashlib
import os
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import zipfile

import sign
from versions import ROOT, check

ASSETS = ROOT / "internal/assets/generated"
IOS = ROOT / "agents/ios"
DIST = ROOT / "dist"


def prepare(apk):
    with zipfile.ZipFile(apk) as archive:
        if "AndroidManifest.xml" not in archive.namelist() or archive.testzip():
            raise ValueError("invalid APK")
    ASSETS.mkdir(parents=True, exist_ok=True)
    (ASSETS / "android-agent.apk").write_bytes(apk.read_bytes())
    # Never package derived data, local signing settings or Xcode user state.
    files = [IOS / "ReinAgent.xcodeproj/project.pbxproj",
             IOS / "ReinAgent.xcodeproj/xcshareddata/xcschemes/ReinAgent.xcscheme"]
    for folder in ("AgentUITests", "HostApp"):
        files.extend(p for p in (IOS / folder).iterdir()
                     if p.suffix in {".swift", ".h", ".m", ".plist"})
    with zipfile.ZipFile(ASSETS / "ios-agent.zip", "w") as archive:
        for path in sorted(files):
            archive.writestr(zipfile.ZipInfo(path.relative_to(IOS).as_posix()),
                             path.read_bytes(), compress_type=zipfile.ZIP_DEFLATED)


def verify_archives(directory, version):
    expected = []
    for system in ("darwin", "linux"):
        for arch in ("amd64", "arm64"):
            path = directory / f"rein_{version}_{system}_{arch}.tar.gz"
            digest = hashlib.sha256(path.read_bytes()).hexdigest()
            expected.append(f"{digest}  {path.name}")
            with tarfile.open(path, "r:gz") as archive:
                if archive.getnames() != ["rein", "LICENSE", "THIRD_PARTY_NOTICES.md"]:
                    raise ValueError(f"Unexpected archive contents in {path}")
                binary = archive.getmember("rein")
                if not binary.isfile() or not binary.size or not binary.mode & 0o111:
                    raise ValueError(f"Missing executable in {path}")
                for name in archive.getnames()[1:]:
                    if archive.extractfile(name).read() != (ROOT / name).read_bytes():
                        raise ValueError(f"Invalid {name} in {path}")
    if (directory / "checksums.txt").read_text().splitlines() != expected:
        raise ValueError("Archive checksums do not match")


def main():
    version = os.getenv("VERSION", "dev").removeprefix("v")
    if not re.fullmatch(r"dev|[0-9]+\.[0-9]+\.[0-9]+(?:-[a-zA-Z0-9.-]+)?", version):
        raise SystemExit("Expected VERSION=dev or a semantic version")
    apk = os.getenv("RELEASE_APK")
    if not apk and version != "dev":
        raise SystemExit("Set RELEASE_APK to a signed agent APK for a versioned build")
    check()
    source = Path(apk) if apk else ROOT / "agents/android/app/build/outputs/apk/debug/app-debug.apk"
    if version != "dev":
        sign.verify(source)
    prepare(source)
    DIST.mkdir(exist_ok=True)
    sums = []
    with tempfile.TemporaryDirectory(dir=DIST) as tmp:
        binary = Path(tmp) / "rein"
        for system in ("darwin", "linux"):
            for arch in ("amd64", "arm64"):
                archive = Path(tmp) / f"rein_{version}_{system}_{arch}.tar.gz"
                print("Building", archive.name, flush=True)
                subprocess.run(["go", "build", "-trimpath", "-tags", "embedded",
                                "-ldflags", f"-s -w -X github.com/naru-jpn/rein/internal/version.CLI={version}",
                                "-o", binary, "./cmd/rein"], cwd=ROOT, check=True,
                               env=dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0"))
                with tarfile.open(archive, "w:gz") as tar:
                    tar.add(binary, arcname="rein")
                    for name in ("LICENSE", "THIRD_PARTY_NOTICES.md"):
                        tar.add(ROOT / name, arcname=name)
                sums.append(f"{hashlib.sha256(archive.read_bytes()).hexdigest()}  {archive.name}\n")
        (Path(tmp) / "checksums.txt").write_text("".join(sums))
        verify_archives(Path(tmp), version)
        for path in Path(tmp).iterdir():
            if path != binary:
                path.replace(DIST / path.name)


if __name__ == "__main__":
    main()
