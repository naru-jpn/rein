# Security policy

## Report a vulnerability privately

Please keep suspected vulnerabilities out of public issues and pull requests.
If the repository offers **Security → Report a vulnerability**, use that form.
While the repository is private, contact a maintainer directly through the
private channel you use to coordinate repository access.

Include the affected version or commit, host and target OS, prerequisites,
minimal reproduction steps and potential impact. Use a test account and
remove credentials, device identifiers, personal data and signing material.
Share only the details needed to reproduce the problem.

## Supported versions

Before the first release, security fixes target `main`. After the first
release, fixes target the latest release line. Backports to older versions
are not guaranteed.

## Running rein safely

rein can read screen contents and perform actions with the permissions of the
connected device. Use dedicated test devices, test accounts and trusted hosts.

- Keep the [HTTP API](docs/http-api.md) on loopback. Set `REIN_SERVE_TOKEN`
  to require authentication, including on shared hosts. If you enable remote
  access, restrict the network and use an encrypted tunnel.
- Only grant [MCP clients](docs/mcp.md) you trust access to rein. Pin the
  intended device with `-d`. Treat text returned by apps as untrusted input
  and review actions that send data or change account state.
- Check screenshots, UI trees, logs and `rein doctor` output before sharing.
  They can expose private messages, local paths and device identifiers.
- Stop the HTTP server or MCP client when finished. Device agents can stay
  active after a command exits. Run `rein agent stop` for each target.
