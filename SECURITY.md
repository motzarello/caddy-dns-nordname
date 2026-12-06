# Security policy

## Reporting a vulnerability

Please do not open a public issue for security problems.

Use **Security → Report a vulnerability** on this repository to send a private
report. Include the version or image tag you use and the steps to reproduce.
You should get an answer within a week.

## Supported versions

Only the latest release of the module and the most recent image of each Caddy
minor version receive fixes.

## Handling your API key

- The key belongs in an environment variable or a file outside the repository,
  never in the Caddyfile you share or commit.
- Use a NordName user with only the **ACME client** role, so a leaked key can
  only add or remove `_acme-challenge` TXT records.
- Restrict the key to the public IP address of the machine running Caddy with
  the IP whitelist in the NordName panel.
