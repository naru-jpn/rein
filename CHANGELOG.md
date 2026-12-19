# Changelog

This project follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and uses [Semantic Versioning](https://semver.org/). During 0.x development,
the public API may change between minor releases.

## Unreleased

## 0.1.0 - 2026-12-20

### Added

- Inspect and control Android and iOS apps from the CLI, Go packages, HTTP API
  or an MCP client.
- Find controls with shared selectors, wait for UI or visual changes and
  capture numbered screenshots.
- Tap, swipe and perform multi-touch gestures on connected devices.
- Check host prerequisites with `rein doctor` and prepare devices with `rein setup`.
- Build standalone macOS and Linux archives with an embedded Android agent.
  macOS builds also include the iOS agent sources.
- Trace observed elements to their original nodes with `include=hierarchy`
  and Go's `Observation.Source`. Ordinary observations remain compact.
- Distinguish app content from SpringBoard overlays on iOS with `attrs.treeSource`.
- Read Android sibling drawing order and window metadata. On Android API 34+
  request a confirmed accessibility cache reset with `fresh=1`.

### Changed

- Both device agents now use protocol 0.10.0 (build 10). Rebuild the agent
  for your platform to use the new platform-specific metadata.

### Fixed

- Recover iOS connections after USB mode changes during screen capture.
  The HTTP server can retry interrupted device reads once without replaying actions.
