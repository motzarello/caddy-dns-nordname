# Changelog

All notable changes to this project are documented here.
The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and the module follows [Semantic Versioning](https://semver.org/).

Image tags follow the Caddy version they contain, not the module version.

## [Unreleased]

### Changed

- The image runs `apk upgrade` on top of the official `caddy` image and sets
  `cap_net_bind_service` on the binary, as the official image does.
- The current Caddy version is rebuilt every Monday, so Alpine and Go security
  fixes reach the image between Caddy releases.
- Dependabot also proposes new versions of the `golang.org/x` modules.

### Added

- `vulncheck` workflow: scans the Caddy binary of the published image with
  govulncheck every week.

## [0.1.0] - 2026-12-06

### Added

- libdns provider for the NordName DNS API v3: read the zone, add records,
  delete records by ID or by lookup.
- Caddy module `dns.providers.nordname` with `api_token` and `endpoint`
  options and support for placeholders such as `{env.NORDNAME_API_TOKEN}`.
- TTLs below 3600 seconds are raised to 3600, the minimum NordName accepts.
- Retries for reads and deletes on HTTP 429, 5xx and connection errors;
  record creation is never retried, to avoid duplicates.
- Docker image for linux/amd64 and linux/arm64, rebuilt for every new Caddy
  release.
