# caddy-dns-nordname

[![CI](https://github.com/motzarello/caddy-dns-nordname/actions/workflows/ci.yml/badge.svg)](https://github.com/motzarello/caddy-dns-nordname/actions/workflows/ci.yml)
[![Image](https://github.com/motzarello/caddy-dns-nordname/actions/workflows/image.yml/badge.svg)](https://github.com/motzarello/caddy-dns-nordname/actions/workflows/image.yml)

A [Caddy](https://caddyserver.com) DNS provider for [NordName](https://nordname.com).
It lets Caddy solve the ACME **DNS-01** challenge through the NordName API, so you can get
Let's Encrypt certificates for names that are not reachable from the internet, and wildcard
certificates such as `*.example.com`.

The repository contains:

| Path | What it is |
| --- | --- |
| `nordname/` | A [libdns](https://github.com/libdns/libdns) provider for the NordName DNS API v3 |
| `module.go` | The Caddy module `dns.providers.nordname` |
| `Dockerfile` | Caddy with the module built in |
| `.github/workflows/image.yml` | Publishes the image to `ghcr.io/motzarello/caddy-dns-nordname` for every Caddy release, and rebuilds it weekly |
| `.github/workflows/vulncheck.yml` | Scans the published Caddy binary with govulncheck every week |

## Before you start: the NordName side

Caddy needs an API key that can write the `_acme-challenge` TXT record of your domain.
Give it as little power as possible:

1. **Create a dedicated user** in the NordName panel and give it only the **ACME client** role.
   That role can read the zone and add or delete TXT records named `_acme-challenge`, and
   nothing else. Any other change is refused with `customer_role_forbidden`.
2. **Create an API key** for that user.
3. **Restrict the key by IP address** with the IP whitelist, using the public IP address of the
   machine that runs Caddy. Requests from any other address are refused.

If your public IP address changes (common on home connections), renewals fail until you update
the whitelist. Caddy renews about a month before expiry, so you have time, but set up a
certificate-expiry alert in your monitoring to notice it.

## Use the Docker image

The image is the official `caddy` image with the module added and the Alpine packages upgraded
to their latest security fixes; nothing else changes.

| Tag | Content |
| --- | --- |
| `2.11.9` | Exact Caddy version. Recommended: you decide when to update |
| `2.11` | Newest build of that minor version |
| `latest` | Newest Caddy release |

Images are built for `linux/amd64` and `linux/arm64`.

`compose.yaml`:

```yaml
services:
  caddy:
    image: ghcr.io/motzarello/caddy-dns-nordname:2.11.9
    container_name: caddy
    restart: unless-stopped
    env_file: .env
    ports:
      - "80:80"
      - "443:443"
      - "443:443/udp"
    volumes:
      - ./Caddyfile:/etc/caddy/Caddyfile:ro
      - ./data:/data
      - ./config:/config
```

`.env` (keep it private, `chmod 600 .env`):

```sh
NORDNAME_API_TOKEN=your-api-key
```

`Caddyfile`:

```caddyfile
*.example.com {
	tls {
		dns nordname {
			api_token {env.NORDNAME_API_TOKEN}
		}
		propagation_timeout 10m
	}

	@app host app.example.com
	handle @app {
		reverse_proxy app:8080
	}

	handle {
		abort
	}
}
```

The same files are in [`examples/`](examples).

### Test with the staging CA first

Let's Encrypt limits how many certificates you can request. While you test, add the staging CA
to the `tls` block:

```caddyfile
ca https://acme-staging-v02.api.letsencrypt.org/directory
```

When the logs show `certificate obtained successfully`, remove the line and **restart** the
container (`docker restart caddy`). A reload is not enough: Caddy keeps the staging certificate
in memory and keeps serving it.

## Caddyfile options

```caddyfile
dns nordname {
	api_token <key>
	endpoint  <url>
}
```

| Option | Required | Description |
| --- | --- | --- |
| `api_token` | Yes | The API key. Use a placeholder such as `{env.NORDNAME_API_TOKEN}` rather than the key itself |
| `endpoint` | No | API base URL. Default `https://api.nordname.fi/api/v3`. NordName's test environment is `https://api.ote.nordname.fi/api/v3` |

Short form: `dns nordname {env.NORDNAME_API_TOKEN}`.

To use NordName for every site, set it once as a global option:

```caddyfile
{
	acme_dns nordname {env.NORDNAME_API_TOKEN}
}
```

## Build Caddy yourself

With [xcaddy](https://github.com/caddyserver/xcaddy):

```sh
xcaddy build --with github.com/motzarello/caddy-dns-nordname
```

In a Dockerfile:

```dockerfile
FROM caddy:2.11.9-builder AS builder
RUN xcaddy build --with github.com/motzarello/caddy-dns-nordname

FROM caddy:2.11.9
COPY --from=builder /usr/bin/caddy /usr/bin/caddy
```

Check that the module is there:

```sh
caddy list-modules | grep nordname
```

## How it behaves

- **TTL.** NordName accepts TTLs of 3600 seconds or more. Lower values, including the one
  Caddy asks for, are raised to 3600.
- **Propagation.** NordName may take a few minutes to publish a new record. A
  `propagation_timeout` of `10m` leaves enough margin.
- **Clean-up.** The ID of each record created for a challenge is kept, and the record is
  deleted by ID afterwards. Records without an ID are looked up in the zone by name, type and
  value. A record that is already gone is not an error.
- **Retries.** Reads and deletes are retried up to three times on HTTP 429, 5xx and connection
  errors. Record creation is never retried, to avoid duplicate records.

## Troubleshooting

| Symptom | Likely cause |
| --- | --- |
| `HTTP 401` | Wrong or revoked API key, or the environment variable is not passed to the container |
| `HTTP 403` | The request comes from an address that is not on the IP whitelist, or the key belongs to a user without the needed role |
| `customer_role_forbidden` | The ACME client role only allows TXT records named `_acme-challenge` |
| `timed out waiting for record to fully propagate` | Raise `propagation_timeout` |
| The browser still shows a staging certificate | Restart the container after removing the `ca` line; if it persists, delete the `acme-staging-v02.api.letsencrypt.org-directory` folder under `/data/caddy/certificates` and restart again |

For more detail, add `debug` to the global options: the logs then show each step of the ACME challenge.

## How the image is built

The [`image`](.github/workflows/image.yml) workflow runs every day. It reads the latest Caddy
release and, if the matching tag does not exist yet, it:

1. runs the module tests;
2. builds Caddy with the module from this repository;
3. checks that the binary reports the expected Caddy version and contains
   `dns.providers.nordname`;
4. publishes the image for `linux/amd64` and `linux/arm64`, with an SBOM and build provenance.

A change to the module on `main` rebuilds the current Caddy version, so the same tag then points
to a build with the new module code. Every Monday the workflow also rebuilds the current version,
with fresh base images and `apk upgrade`, so security fixes of Alpine reach the image without
waiting for the next Caddy release. The image labels record the source commit
(`org.opencontainers.image.revision`), and the SBOM lists the packages of each build.

The official builder image follows the patch releases of its Go series, so the weekly rebuild
also picks up Go security fixes. The `golang.org/x` modules have a minimum version in `go.mod`,
and Dependabot proposes new versions of them.

The [`vulncheck`](.github/workflows/vulncheck.yml) workflow scans the Caddy binary of the
published image with [govulncheck](https://go.dev/doc/security/vuln/) every week. It reports only
vulnerabilities in functions that the binary actually contains.

## Use the libdns provider in Go

The `nordname` package implements `libdns.RecordGetter`, `libdns.RecordAppender` and
`libdns.RecordDeleter`:

```go
import "github.com/motzarello/caddy-dns-nordname/nordname"

p := &nordname.Provider{APIToken: os.Getenv("NORDNAME_API_TOKEN")}
records, err := p.GetRecords(ctx, "example.com.")
```

## Development

```sh
go test ./...
```

The tests run against a local imitation of the API and need no account. For tests against the
real API, use NordName's test environment with the `endpoint` option.

## Disclaimer

This project is not affiliated with or endorsed by NordName or the Caddy project.
NordName is a trademark of its owner.

## License

[MIT](LICENSE)
