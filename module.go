// Package nordname is a Caddy DNS provider module for NordName.
//
// It registers the module dns.providers.nordname, used to solve the ACME
// DNS-01 challenge for domains whose DNS is hosted at NordName.
//
// Caddyfile, inside a tls block or as the acme_dns global option:
//
//	dns nordname {
//		api_token {env.NORDNAME_API_TOKEN}
//		endpoint  https://api.nordname.fi/api/v3   # optional
//	}
//
// or, shorter: dns nordname {env.NORDNAME_API_TOKEN}
package nordname

import (
	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"

	"github.com/motzarello/caddy-dns-nordname/nordname"
)

// Provider wraps the libdns provider for Caddy.
type Provider struct{ *nordname.Provider }

func init() {
	caddy.RegisterModule(Provider{})
}

// CaddyModule returns the Caddy module information.
func (Provider) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "dns.providers.nordname",
		New: func() caddy.Module { return &Provider{new(nordname.Provider)} },
	}
}

// Provision replaces placeholders such as {env.NORDNAME_API_TOKEN}.
func (p *Provider) Provision(ctx caddy.Context) error {
	repl := caddy.NewReplacer()
	p.Provider.APIToken = repl.ReplaceAll(p.Provider.APIToken, "")
	p.Provider.Endpoint = repl.ReplaceAll(p.Provider.Endpoint, "")
	return nil
}

// UnmarshalCaddyfile reads the Caddyfile configuration.
func (p *Provider) UnmarshalCaddyfile(d *caddyfile.Dispenser) error {
	d.Next() // consume the provider name
	if d.NextArg() {
		p.Provider.APIToken = d.Val()
		if d.NextArg() {
			return d.ArgErr()
		}
	}
	for nesting := d.Nesting(); d.NextBlock(nesting); {
		switch d.Val() {
		case "api_token":
			if !d.NextArg() {
				return d.ArgErr()
			}
			p.Provider.APIToken = d.Val()
		case "endpoint":
			if !d.NextArg() {
				return d.ArgErr()
			}
			p.Provider.Endpoint = d.Val()
		default:
			return d.Errf("unrecognized subdirective '%s'", d.Val())
		}
		if d.NextArg() {
			return d.ArgErr()
		}
	}
	if p.Provider.APIToken == "" {
		return d.Err("missing api_token")
	}
	return nil
}

// Interface guards
var (
	_ caddyfile.Unmarshaler = (*Provider)(nil)
	_ caddy.Provisioner     = (*Provider)(nil)
)
