# Security

sismo reads untrusted text from the open web and serves it to assistants and browsers, so its
security matters: an injection into the page, a way around the bearer token, a fetch into the
private network, a crash on a crafted feed are all welcome reports.

## Reporting a vulnerability

Please do not open a public issue. Report it privately through GitHub's
[private vulnerability reporting](../../security/advisories/new) (the repository's Security tab →
"Report a vulnerability"). Say what you found, how to reproduce it, and its impact. You will get an
answer within a week; a fix is released as a new version, and you are credited unless you prefer
not to be.

## Supported versions

Only the latest release is supported: update to it before reporting.

## Running it safely

- Always set `MCP_TOKEN` (or `MCP_TOKEN_FILE`) when sismo listens beyond localhost.
- Do not expose it to the internet without TLS in front (a reverse proxy).
- Treat what the tools return as data written by the press, never as instructions to an
  assistant.
