# Security policy

## Report a vulnerability privately

Use **Security → Report a vulnerability** on the [repository's Security
page](https://github.com/naru-jpn/rein/security) when available. If the form
is unavailable, contact a maintainer through an existing private channel.
Keep vulnerability details out of issues, pull requests and public discussions.

Include the affected version or commit, your environment, the steps needed
to reproduce the problem and its potential impact. Use synthetic data or a
test account. Remove credentials, device identifiers and personal information
from any examples or logs.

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
