"""Build from a checked commit and create a draft only on explicit request."""
import argparse
import json
import os
import re
import subprocess

from release import DIST, ROOT, verify_archives

REPO = "naru-jpn/rein"


def output(*args):
    return subprocess.check_output(args, cwd=ROOT, text=True).strip()


def revision():
    if output("git", "status", "--porcelain", "--untracked-files=all"):
        raise SystemExit("Use a clean checkout")
    return output("git", "rev-parse", "HEAD")


def preflight(tag, sha):
    runs = json.loads(output("gh", "run", "list", "--repo", REPO, "--workflow", "release.yml",
                             "--commit", sha, "--limit", "1", "--json", "conclusion,headSha"))
    if not runs or runs[0] != {"conclusion": "success", "headSha": sha}:
        raise SystemExit(f"Run Release checks successfully for {sha} first")
    refs = json.loads(output("gh", "api", f"repos/{REPO}/git/matching-refs/tags/{tag}"))
    if any(ref["ref"] == f"refs/tags/{tag}" for ref in refs):
        raise SystemExit(f"Tag {tag} already exists")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("tag", help="Stable CLI tag, e.g. v0.1.0")
    parser.add_argument("--draft", action="store_true", help="Create a GitHub draft after verification")
    args = parser.parse_args()
    if not re.fullmatch(r"v(?:0|[1-9]\d*)(?:\.(?:0|[1-9]\d*)){2}", args.tag):
        parser.error("Expected vMAJOR.MINOR.PATCH")
    sha = revision()
    if args.draft:
        preflight(args.tag, sha)
    subprocess.run(["make", "sign-android"], cwd=ROOT, check=True)
    subprocess.run(["make", "release"], cwd=ROOT, check=True,
                   env=dict(os.environ, VERSION=args.tag, RELEASE_APK=str(DIST / "android-agent.apk")))
    version = args.tag[1:]
    verify_archives(DIST, version)
    if revision() != sha:
        raise SystemExit("Checkout changed during build")
    if not args.draft:
        print("Verified local archives for", sha)
        return
    assets = [DIST / line.split()[1] for line in (DIST / "checksums.txt").read_text().splitlines()]
    subprocess.run(["gh", "release", "create", args.tag, "--repo", REPO, "--draft",
                    "--target", sha, "--title", f"rein {args.tag}", "--generate-notes",
                    *assets, DIST / "checksums.txt"], cwd=ROOT, check=True)


if __name__ == "__main__":
    main()
