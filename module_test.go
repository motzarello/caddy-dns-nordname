package nordname

import (
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"

	"github.com/motzarello/caddy-dns-nordname/nordname"
)

func newModule() *Provider { return &Provider{new(nordname.Provider)} }

func TestModuleID(t *testing.T) {
	if id := (Provider{}).CaddyModule().ID; id != "dns.providers.nordname" {
		t.Fatalf("module ID = %q", id)
	}
}

func TestUnmarshalCaddyfile(t *testing.T) {
	cases := []struct {
		name     string
		input    string
		token    string
		endpoint string
		wantErr  bool
	}{
		{name: "inline token", input: `nordname tok123`, token: "tok123"},
		{
			name: "block",
			input: `nordname {
				api_token tok123
				endpoint https://api.ote.nordname.fi/api/v3
			}`,
			token:    "tok123",
			endpoint: "https://api.ote.nordname.fi/api/v3",
		},
		{name: "env placeholder kept until provisioning", input: `nordname {env.NORDNAME_API_TOKEN}`, token: "{env.NORDNAME_API_TOKEN}"},
		{name: "missing token", input: `nordname`, wantErr: true},
		{name: "too many arguments", input: `nordname a b`, wantErr: true},
		{name: "unknown subdirective", input: "nordname {\n\tfoo bar\n}", wantErr: true},
		{name: "api_token without value", input: "nordname {\n\tapi_token\n}", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newModule()
			err := p.UnmarshalCaddyfile(caddyfile.NewTestDispenser(tc.input))
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if p.Provider.APIToken != tc.token {
				t.Errorf("api_token = %q, want %q", p.Provider.APIToken, tc.token)
			}
			if p.Provider.Endpoint != tc.endpoint {
				t.Errorf("endpoint = %q, want %q", p.Provider.Endpoint, tc.endpoint)
			}
		})
	}
}

func TestProvisionReplacesPlaceholders(t *testing.T) {
	t.Setenv("NORDNAME_TEST_TOKEN", "from-env")

	p := newModule()
	p.Provider.APIToken = "{env.NORDNAME_TEST_TOKEN}"
	if err := p.Provision(caddy.Context{}); err != nil {
		t.Fatal(err)
	}
	if p.Provider.APIToken != "from-env" {
		t.Fatalf("api_token = %q, want the environment value", p.Provider.APIToken)
	}
}
