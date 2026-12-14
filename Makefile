# Build rein. See docs/setup.md for prerequisites.

# Default to the JDK bundled with Android Studio on macOS.
JAVA_HOME ?= /Applications/Android Studio.app/Contents/jbr/Contents/Home
# Leave empty to use the Xcode selected by xcode-select.
DEVELOPER_DIR ?=
# Set a signing team and a unique bundle prefix for physical iOS devices.
TEAM ?=
BUNDLE_PREFIX ?= io.rein.agent

IOS_PROJECT := agents/ios/ReinAgent.xcodeproj
IOS_BUILD   := agents/ios/build
XCODEBUILD  := $(if $(DEVELOPER_DIR),DEVELOPER_DIR="$(DEVELOPER_DIR)") xcodebuild

.PHONY: all host android-agent ios-agent-sim ios-agent-device ios-project test test-agents test-android-agent test-ios-agent e2e clean

all: host android-agent

## host: Build bin/rein.
host:
	go build -o bin/rein ./cmd/rein

## android-agent: Build debug APKs for the agent and test fixture.
android-agent:
	cd agents/android && JAVA_HOME="$(JAVA_HOME)" ./gradlew assembleDebug

## ios-agent-sim: Build the agent for iOS Simulator.
ios-agent-sim:
	$(XCODEBUILD) build-for-testing -project $(IOS_PROJECT) -scheme ReinAgent \
		-destination 'generic/platform=iOS Simulator' -derivedDataPath $(IOS_BUILD)

## ios-agent-device: Sign the device build with TEAM.
ios-agent-device:
	@test -n "$(TEAM)" || (echo "TEAM=<your Apple development team ID> is required" >&2; exit 1)
	$(XCODEBUILD) build-for-testing -project $(IOS_PROJECT) -scheme ReinAgent \
		-destination 'generic/platform=iOS' -derivedDataPath $(IOS_BUILD) \
		-allowProvisioningUpdates DEVELOPMENT_TEAM=$(TEAM) REIN_BUNDLE_PREFIX=$(BUNDLE_PREFIX)

## ios-project: Regenerate the Xcode project after updating source lists.
ios-project:
	python3 agents/ios/tools/generate-project.py

## test: Vet and test the host without a device.
test:
	go vet ./... && go test ./...

## test-android-agent: Run JVM tests without an emulator.
test-android-agent:
	cd agents/android && JAVA_HOME="$(JAVA_HOME)" ./gradlew :app:testDebugUnitTest

## test-ios-agent: Run HTTP server tests on macOS without a simulator.
test-ios-agent:
	$(if $(DEVELOPER_DIR),DEVELOPER_DIR="$(DEVELOPER_DIR)") swiftc -o /tmp/rein-ios-http-tests \
		agents/ios/AgentUITests/HTTPServer.swift agents/ios/Tests/HTTPServerTests.swift && /tmp/rein-ios-http-tests

## test-agents: Run both agent test suites.
test-agents: test-android-agent test-ios-agent

## e2e: Run integration tests on DEVICE. See docs/architecture.md.
e2e:
	@test -n "$(DEVICE)" || (echo "DEVICE=<serial or UDID> is required" >&2; exit 1)
	REIN_E2E_DEVICE=$(DEVICE) go test -tags e2e -count=1 -v -timeout 30m ./e2e

clean:
	rm -rf bin $(IOS_BUILD) agents/android/app/build agents/android/fixture/build

# Use a local debug APK for development archives. Published versions require RELEASE_APK.
.PHONY: release
ifeq ($(strip $(RELEASE_APK)),)
release: android-agent
endif
release:
	python3 scripts/release.py

.PHONY: android-release sign-android
## android-release: Build the unsigned Android agent.
android-release:
	cd agents/android && JAVA_HOME="$(JAVA_HOME)" ./gradlew :app:assembleRelease

## sign-android: Sign locally and verify the release certificate.
sign-android: android-release
	JAVA_HOME="$(JAVA_HOME)" python3 scripts/sign.py
