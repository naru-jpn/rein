# Contributing to rein

A small reproduction, a clearer example or a regression test is a good first
contribution. For a change to the CLI, API or device protocol, open an issue
first so we can discuss the use case and compatibility.

For suspected vulnerabilities, follow the [security policy](SECURITY.md).

## Start locally

Install Go 1.22 or later and Make. From the repository root, run:

```sh
make host
./bin/rein version --verbose
make test
```

This builds the host, runs Go vet and runs the host tests. You can do all three
without a mobile SDK or device. For device work, follow the [setup guide](docs/setup.md).

## Make and test a change

Keep the Go host standard-library only. Format changed Go files with `gofmt`.
Keep OS-specific behavior in the platform adapters and use the shared device
interfaces for selectors and waits. Use synthetic UI data in fixtures.

Add a regression test for a fix when possible. Run `make test` and the checks
that apply to your change.

| Change | Additional checks |
| --- | --- |
| Android agent | `make test-android-agent` with the Android toolchain |
| iOS agent | `make test-ios-agent` on macOS with Swift |
| Embedded assets | `make release` followed by `go test -tags embedded ./...` |
| Device interaction | Follow the [end-to-end setup](docs/architecture.md#end-to-end-tests) on a dedicated test device, then run e.g. `make e2e DEVICE=emulator-5554` |

For changes to packaging or signing, run `python3 -m unittest discover -s scripts`.
See the [release guide](docs/releasing.md) for versioning and maintainer checks.

## Open a pull request

- Explain the user-visible problem and how to verify the change. Link related issues.
- List the checks you ran and any platforms you could not test.
- Update affected examples, references and the [Unreleased section](CHANGELOG.md#unreleased).
- If dependencies or bundled files change, review [third-party notices](THIRD_PARTY_NOTICES.md).

Write documentation and commit messages in English. Conventional Commits are
welcome, for example `fix(ios): preserve element bounds after rotation` or
`docs: clarify Android setup`.

By submitting a contribution, you agree to license it under the [MIT License](LICENSE).
