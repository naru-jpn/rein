"""Check the shared agent version independently of the CLI release."""
from pathlib import Path
import re

ROOT = Path(__file__).resolve().parents[1]


def check(root=ROOT):
    def matches(path, pattern):
        values = re.findall(pattern, (root / path).read_text())
        if not values:
            raise ValueError(f"Missing version information in {path}")
        return values

    version, = matches("agent/types.go", r'const Version = "([0-9]+\.[0-9]+\.[0-9]+)"')
    android = "agents/android/app/build.gradle.kts"
    name, = matches(android, r'versionName\s*=\s*"([^"]+)"')
    build, = matches(android, r'versionCode\s*=\s*([0-9]+)')
    if name != version:
        raise ValueError(f"Android versionName {name} differs from agent {version}")
    for path in ("agents/ios/tools/generate-project.py", "agents/ios/ReinAgent.xcodeproj/project.pbxproj"):
        names = matches(path, r"MARKETING_VERSION = ([^;]+);")
        builds = matches(path, r"CURRENT_PROJECT_VERSION = ([^;]+);")
        if set(names) != {version} or set(builds) != {build} or len(names) != len(builds):
            raise ValueError(f"Expected agent {version} (build {build}) in {path}")
    return version, build


if __name__ == "__main__":
    print("Agent version and build:", *check())
