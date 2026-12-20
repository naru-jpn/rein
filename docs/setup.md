# Installation and setup

Choose one installation method, then prepare [Android](#android) or [iOS](#ios).
Use `rein doctor android` or `rein doctor ios` to diagnose a single platform.

| Target | Host | Requirements |
| --- | --- | --- |
| Android device or emulator | macOS or Linux | Android 8.0 (API 26) or later, ADB server |
| iOS Simulator | macOS | Xcode with a compatible iOS 17 or later simulator runtime |
| Physical iOS device | macOS | Xcode, iOS 17 or later, USB and a signing team |

## Homebrew

Install the CLI from the [rein tap](https://github.com/naru-jpn/homebrew-tap):

```sh
brew install naru-jpn/tap/rein
rein version --verbose
```

The build should report `embedded`. Homebrew installs the same executable as the
standalone archive. Continue with [Android](#android) or [iOS](#ios) setup.

- Upgrade with `brew upgrade naru-jpn/tap/rein`.
- Remove the CLI with `brew uninstall naru-jpn/tap/rein`. This leaves device agents in place.
- If you no longer use this tap, remove it with `brew untap naru-jpn/tap`.

## Standalone archives

Download `checksums.txt` and the archive for your host OS and CPU from
[GitHub Releases](https://github.com/naru-jpn/rein/releases/latest). Use `darwin` for macOS, `linux` for Linux,
`arm64` for Apple Silicon or ARM64 Linux, and `amd64` for x86-64.
Run the following in a fresh directory containing both downloads. This example
uses v0.1.0 on Apple Silicon. Adjust the filename for other platforms or releases.

```sh
archive=rein_0.1.0_darwin_arm64.tar.gz
grep -F "  $archive" checksums.txt | shasum -a 256 -c - &&
  tar -xzf "$archive" &&
  mkdir -p "$HOME/.local/bin" &&
  install -m 755 rein "$HOME/.local/bin/rein" &&
  export PATH="$HOME/.local/bin:$PATH" &&
  rein version --verbose
```

Expect `embedded` in the build field. The executable carries the Android APK
and, on macOS, the iOS sources. Go, Gradle and the JDK are only needed for source builds.

## Build from source

From the checkout root, use Make and Go 1.22 or later.

```sh
make host
export PATH="$PWD/bin:$PATH"
rein version --verbose
```

This produces a development binary in `bin/`. Keep it in the checkout so it can
locate agent builds relative to the executable. Shell exports last for the current session.

## Android

Install Android SDK Platform-Tools and put `adb` on your path.

**Source builds only.** Install JDK 17, Android SDK Platform 35 and the SDK build tools.
Set `ANDROID_HOME` or supply `sdk.dir` in `agents/android/local.properties`.
Set `JAVA_HOME` if you do not use the default Android Studio JDK on macOS.
Build both the agent and the separate test fixture with `make android-agent`.

1. Start an emulator, or enable developer options and USB debugging on a device.
2. Connect the device by USB and accept its authorization prompt.
3. Start ADB and verify that the state is `device`.

```sh
adb start-server
adb devices
rein doctor android
rein devices
```

The first operation that requires an agent installs it when missing or out of date.
A compatible running agent is reused. If Android rejects an update because the signing
key changed, use an APK signed with the original key or manually remove only the old
`io.rein.agent` package after considering its data. rein never automatically uninstalls it.

## iOS

Install Xcode and the required platform components. If several Xcode versions are installed,
select one explicitly before running both setup and device commands.

```sh
export DEVELOPER_DIR=/Applications/Xcode.app/Contents/Developer
```

### Simulator

```sh
rein setup ios
rein doctor ios
```

Boot a simulator from Xcode and check `rein devices`. Simulators share the host's loopback
network. To run two at once, assign different ports, for example `rein -d "$UDID" -port 7101 elements`.
Use that port for subsequent commands on that simulator.

### Physical device

1. Connect by USB, trust the Mac and enable Developer Mode on the device.
2. Pair it in Xcode and wait for device preparation to finish. Enable UI Automation
   under Developer settings if the switch is present.
3. Sign in to Xcode and choose a development team. Substitute its ten-character ID below.

```sh
rein setup ios --team ABCDE12345
rein doctor ios
rein devices
```

Setup permits Xcode to update provisioning. The default bundle prefix is
`io.rein.agent.<TEAM_ID>`. Use `--bundle-prefix com.example.rein` for a custom prefix.
The host app and test runner use the `.host` and `.runner` suffixes. Trust the developer
profile on the device if prompted. The first launch uses `xcodebuild test-without-building`.

Use `--force` with the same setup arguments to rebuild. A successful build replaces the
active reference for that target. Failure leaves the previous reference intact.

## Overrides and local files

- `REIN_ANDROID_AGENT_APK` selects an APK. Development builds otherwise search for
  `agents/android/app/build/outputs/apk/debug/app-debug.apk`.
- `REIN_IOS_XCTESTRUN` selects an existing run file. Keep the associated test products
  beside it. Unset the override to use setup results again.
- `make ios-agent-sim` and `make ios-agent-device TEAM=ABCDE12345 BUNDLE_PREFIX=com.example.rein`
  are developer alternatives that write into `agents/ios/build/`. Development builds search
  there if no matching setup result is active.
- Agent files live under `rein/agents/<agent-version>` in the OS user cache
  (`~/Library/Caches` on macOS, `$XDG_CACHE_HOME` or `~/.cache` on Linux).
  After clearing the cache, rerun iOS setup. Android restores its APK on demand.

## Troubleshooting

| Symptom | Next step |
| --- | --- |
| No devices | Check `adb devices`, the USB cable, or `xcrun simctl list devices booted`. |
| Several devices | Use `-d` or set `REIN_DEVICE` to a serial or UDID. |
| ADB unavailable | Start the server and check `ADB_SERVER_SOCKET`. |
| iOS agent missing after an Xcode update | Repeat setup with the selected Xcode and original signing options. |
| iOS agent startup fails | Inspect `~/Library/Caches/rein/ios-agent-<UDID>.log` and check trust, signing and Developer Mode. |
| Wrong iOS hierarchy | Launch or activate the intended app, or pass `-app` before the command. |
| Screen never settles | Ignore a changing timer or wait for a specific result. See [waits](reference.md#choosing-a-wait). |

Run `rein agent stop` when finished, especially on a personal device.

## Building archives locally

Run `make release` with Python 3.9+, Go and the Android build tools.
Development archives use the local debug APK. To skip Gradle, provide `RELEASE_APK`.
Versioned builds require a prebuilt signed APK matching the agent version.
Set `REIN_CERT_SHA256` and the Android tool paths as described in the
[release guide](releasing.md#android-signing). Versioned builds verify
the signature, signer, application ID, debug flag and agent version before packaging.

```sh
make release VERSION=v0.1.0 RELEASE_APK=/path/to/signed-agent.apk
(cd dist && shasum -a 256 -c checksums.txt)
```

Each of the four local archives contains the `rein` executable, `LICENSE` and
`THIRD_PARTY_NOTICES.md`. The build does not upload files.
