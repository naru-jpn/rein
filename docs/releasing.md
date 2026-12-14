# Releasing rein

Use a clean checkout of the exact commit you intend to release. The examples
use a prospective first CLI release, `v0.1.0`. Only the command with
`--draft` writes to GitHub. Publication is a separate manual step.

## Versioning

Use a stable CLI tag of the form `vMAJOR.MINOR.PATCH`. The executable reports
the version without the leading `v`. CLI-only changes can keep the existing
agent version. When shipping new device code, update the agent version so
installed agents can be refreshed and increment both platform build numbers.

1. Set `Version` in `agent/types.go`.
2. Update `versionName` and `versionCode` in `agents/android/app/build.gradle.kts`.
3. Update `MARKETING_VERSION` and `CURRENT_PROJECT_VERSION` in
   `agents/ios/tools/generate-project.py` and run `make ios-project`.
4. Run `python3 scripts/versions.py` and review the generated project diff.

Move the relevant [changelog](../CHANGELOG.md) entries into a dated release
section and keep an Unreleased section for future changes. Check the
[third-party notices](../THIRD_PARTY_NOTICES.md) against the release inputs.

## Prerequisites

- Use a current stable Go toolchain, Make, Python 3.9+, JDK 17 and Android
  SDK Platform 35 with Build Tools 35.0.0. Export `JAVA_HOME` and `ANDROID_HOME`.
- For drafts, authenticate the GitHub CLI with read access to Actions and
  permission to create releases in `naru-jpn/rein`.
- Keep the dedicated Android keystore and an encrypted backup outside the
  checkout. Reuse the same signing identity for updates. Recover the existing
  key if it is missing. A different signer can prevent in-place updates.
- iOS users sign their own device builds. No Apple signing credentials are
  needed for packaging.

## Android signing

Get the expected SHA-256 certificate fingerprint from the trusted signing
record. For initial enrollment, inspect the dedicated key with
`keytool -list -v -keystore "$REIN_KEYSTORE" -alias "$REIN_KEY_ALIAS"` and
record its certificate fingerprint separately. Do not derive the expected
fingerprint from an incoming APK.

```sh
export REIN_KEYSTORE="$HOME/.keys/rein.jks"
export REIN_KEY_ALIAS=rein
export REIN_CERT_SHA256='<trusted SHA-256 fingerprint, with or without colons>'
```

Enter passwords interactively. Keep the key, passwords and local settings
out of Git, build logs and GitHub Actions.

For a standalone signing check, run `make sign-android`. It builds the release
variant, checks alignment, signs locally and runs `apksigner verify`. It checks
the certificate, application ID, debug flag, agent version and build number
before writing `dist/android-agent.apk`. Versioned packaging repeats these
checks even for a prebuilt APK.

## Prepare and verify

Run **Actions → Release checks → Run workflow** on the release branch.
This runs the full CI suite, including development packaging, without
release credentials. Check that the run covers the intended commit.

For a local rehearsal, run the following from the repository root.

```sh
python3 scripts/draft.py v0.1.0
(cd dist && shasum -a 256 -c checksums.txt)
```

The script signs locally and builds four archives for macOS and Linux on
amd64 and arm64. It verifies their checksums, executable permissions and
license files. Each build replaces `dist/checksums.txt`. Use only the four
archives listed there. Keep the raw APK local.

Extract the archive matching your host into an empty directory. Check
`./rein version --verbose` for the CLI version, commit, agent version and
embedded build. Run `./rein doctor` and the relevant
[device checks](architecture.md#end-to-end-tests) on dedicated targets.
For Android upgrade testing, start with the previous release signed by the
same key. Use a separate test device for debug builds.

## Create and review a draft

```sh
python3 scripts/draft.py v0.1.0 --draft
```

This requires a successful latest Release checks run for the local commit
and an unused tag. It rebuilds and verifies the artifacts, then creates a
draft targeting that commit with generated notes, four archives and
`checksums.txt`. If the upload fails, inspect any partial draft before retrying.

Review the draft target, tag, notes and assets against the changelog.
Download the draft assets into an empty directory, verify their checksums
against the final local build and repeat the smoke test. Publish manually
only after review. Check the published downloads, tag target and installation
instructions. Record the release and leave the signing material offline.
