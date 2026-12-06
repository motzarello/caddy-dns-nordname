// Package nordname implements a libdns provider for the NordName DNS API (v3).
//
// It is meant to be used with an API key belonging to a NordName user that has
// only the "ACME client" role: that role can read the zone and add or delete
// TXT records named _acme-challenge, and nothing else.
package nordname

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/libdns/libdns"
)

// DefaultEndpoint is the production NordName API.
// The test environment (OTE) is https://api.ote.nordname.fi/api/v3.
const DefaultEndpoint = "https://api.nordname.fi/api/v3"

// MinTTL is the lowest TTL NordName accepts. Lower values are raised to it.
const MinTTL = 3600 * time.Second

// Provider talks to the NordName API.
type Provider struct {
	// APIToken is the API key, sent as "Authorization: token <APIToken>".
	APIToken string `json:"api_token,omitempty"`

	// Endpoint is the API base URL. Empty means DefaultEndpoint.
	Endpoint string `json:"endpoint,omitempty"`

	// HTTPClient is optional; a client with a 30s timeout is used if nil.
	HTTPClient *http.Client `json:"-"`

	mu sync.Mutex
}

// apiRecord is a DNS record as returned by the NordName API.
type apiRecord struct {
	ID      json.RawMessage `json:"id"`
	Name    string          `json:"name"`
	Type    string          `json:"type"`
	TTL     float64         `json:"ttl"`
	Content string          `json:"content"`
}

// id returns the record ID as a string, whether the API sent it as a string or a number.
func (r apiRecord) id() string {
	var s string
	if err := json.Unmarshal(r.ID, &s); err == nil {
		return s
	}
	return strings.TrimSpace(string(r.ID))
}

func (r apiRecord) toLibdns(zone string) (libdns.Record, error) {
	rr := libdns.RR{
		Name: relativeName(r.Name, zone),
		Type: strings.ToUpper(r.Type),
		TTL:  time.Duration(r.TTL) * time.Second,
		Data: r.Content,
	}
	if rr.Type == "TXT" {
		rr.Data = unquoteTXT(rr.Data)
	}
	rec, err := rr.Parse()
	if err != nil {
		return nil, err
	}
	if txt, ok := rec.(libdns.TXT); ok {
		txt.ProviderData = r.id()
		return txt, nil
	}
	return rec, nil
}

// GetRecords returns all records of the zone.
func (p *Provider) GetRecords(ctx context.Context, zone string) ([]libdns.Record, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	apiRecs, err := p.getZone(ctx, zone)
	if err != nil {
		return nil, err
	}
	out := make([]libdns.Record, 0, len(apiRecs))
	for _, ar := range apiRecs {
		rec, err := ar.toLibdns(zone)
		if err != nil {
			continue // skip records this package cannot represent
		}
		out = append(out, rec)
	}
	return out, nil
}

// AppendRecords creates the given records and returns them as created,
// with the NordName record ID stored in ProviderData for TXT records.
func (p *Provider) AppendRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	created := make([]libdns.Record, 0, len(recs))
	for _, rec := range recs {
		rr := rec.RR()
		ttl := rr.TTL
		if ttl < MinTTL {
			ttl = MinTTL
		}
		params := url.Values{}
		params.Set("type", rr.Type)
		params.Set("name", normalizeName(rr.Name))
		params.Set("content", rr.Data)
		params.Set("ttl", strconv.Itoa(int(ttl/time.Second)))

		var ar apiRecord
		if err := p.do(ctx, http.MethodPost, zonePath(zone, "add_dns_record"), params, &ar); err != nil {
			return created, fmt.Errorf("nordname: adding %s record %q: %w", rr.Type, rr.Name, err)
		}

		// If the API returned the record, use it; otherwise describe what we asked for.
		if ar.Type == "" {
			ar = apiRecord{Name: rr.Name, Type: rr.Type, TTL: float64(ttl / time.Second), Content: rr.Data}
		}
		out, err := ar.toLibdns(zone)
		if err != nil {
			return created, err
		}
		created = append(created, out)
	}
	return created, nil
}

// DeleteRecords deletes the given records. TXT records created by AppendRecords
// carry their ID and are deleted directly; any other record is looked up in the zone.
func (p *Provider) DeleteRecords(ctx context.Context, zone string, recs []libdns.Record) ([]libdns.Record, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	var zoneRecs []apiRecord // fetched lazily
	deleted := make([]libdns.Record, 0, len(recs))

	for _, rec := range recs {
		if txt, ok := rec.(libdns.TXT); ok {
			if id, ok := txt.ProviderData.(string); ok && id != "" {
				if err := p.deleteByID(ctx, zone, id); err != nil {
					return deleted, err
				}
				deleted = append(deleted, txt)
				continue
			}
		}

		if zoneRecs == nil {
			var err error
			if zoneRecs, err = p.getZone(ctx, zone); err != nil {
				return deleted, err
			}
		}
		want := rec.RR()
		for _, ar := range zoneRecs {
			if !matches(ar, want, zone) {
				continue
			}
			if err := p.deleteByID(ctx, zone, ar.id()); err != nil {
				return deleted, err
			}
			if out, err := ar.toLibdns(zone); err == nil {
				deleted = append(deleted, out)
			}
		}
	}
	return deleted, nil
}

// matches follows the libdns rules: the name must match; type, TTL and value
// match only if they are set in the input.
func matches(ar apiRecord, want libdns.RR, zone string) bool {
	if relativeName(ar.Name, zone) != normalizeName(want.Name) {
		return false
	}
	if want.Type != "" && !strings.EqualFold(ar.Type, want.Type) {
		return false
	}
	if want.TTL != 0 && time.Duration(ar.TTL)*time.Second != want.TTL {
		return false
	}
	if want.Data != "" {
		got := ar.Content
		if strings.EqualFold(ar.Type, "TXT") {
			got = unquoteTXT(got)
		}
		if got != want.Data {
			return false
		}
	}
	return true
}

func (p *Provider) getZone(ctx context.Context, zone string) ([]apiRecord, error) {
	var recs []apiRecord
	if err := p.do(ctx, http.MethodGet, zonePath(zone, "get_dns_zone"), nil, &recs); err != nil {
		return nil, fmt.Errorf("nordname: reading zone %q: %w", zone, err)
	}
	return recs, nil
}

func (p *Provider) deleteByID(ctx context.Context, zone, id string) error {
	params := url.Values{}
	params.Set("id", id)
	err := p.do(ctx, http.MethodDelete, zonePath(zone, "delete_dns_record"), params, nil)
	var se *statusError
	if errors.As(err, &se) && se.code == http.StatusNotFound {
		return nil // already deleted: libdns asks to ignore missing records
	}
	if err != nil {
		return fmt.Errorf("nordname: deleting record %s: %w", id, err)
	}
	return nil
}

// apiError is the error body of the NordName API.
type apiError struct {
	Status    int             `json:"status"`
	Detail    json.RawMessage `json:"detail"`
	ErrorCode string          `json:"error_code"`
}

// do sends a request with the parameters in the query string, as the API expects,
// retrying a few times on 429 and 5xx responses and on connection errors.
func (p *Provider) do(ctx context.Context, method, path string, params url.Values, out any) error {
	if p.APIToken == "" {
		return errors.New("missing API token")
	}
	endpoint := strings.TrimRight(p.Endpoint, "/")
	if endpoint == "" {
		endpoint = DefaultEndpoint
	}
	u := endpoint + path
	if len(params) > 0 {
		u += "?" + params.Encode()
	}
	client := p.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}

	// POST creates records: repeating it after an error could create duplicates,
	// so only reads and deletes are retried.
	attempts := 3
	if method == http.MethodPost {
		attempts = 1
	}

	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Duration(attempt) * time.Second):
			}
		}

		req, err := http.NewRequestWithContext(ctx, method, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "token "+p.APIToken)
		req.Header.Set("Accept", "application/json")

		resp, err := client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}

		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = &statusError{code: resp.StatusCode, msg: strings.TrimSpace(string(body))}
			continue
		}
		if resp.StatusCode >= 400 {
			var ae apiError
			if json.Unmarshal(body, &ae) == nil && (len(ae.Detail) > 0 || ae.ErrorCode != "") {
				msg := strings.Trim(string(ae.Detail), `"`)
				if ae.ErrorCode != "" {
					msg = ae.ErrorCode + ": " + msg
				}
				return &statusError{code: resp.StatusCode, msg: msg}
			}
			return &statusError{code: resp.StatusCode, msg: strings.TrimSpace(string(body))}
		}

		if out != nil && len(body) > 0 {
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("decoding response: %w", err)
			}
		}
		return nil
	}
	return lastErr
}

// statusError is an HTTP error answered by the API.
type statusError struct {
	code int
	msg  string
}

func (e *statusError) Error() string { return fmt.Sprintf("HTTP %d %s", e.code, e.msg) }

// relativeName makes an API record name relative to the zone, in case the API
// returns fully qualified names.
func relativeName(name, zone string) string {
	z := strings.TrimSuffix(zone, ".")
	n := strings.TrimSuffix(name, ".")
	if z != "" && (n == z || strings.HasSuffix(n, "."+z)) {
		return normalizeName(libdns.RelativeName(n, z))
	}
	return normalizeName(name)
}

// zonePath builds /domain/{zone}/{action}; the zone loses its trailing dot.
func zonePath(zone, action string) string {
	return "/domain/" + url.PathEscape(strings.TrimSuffix(zone, ".")) + "/" + action
}

// normalizeName returns a relative name, with "@" for the zone apex.
func normalizeName(name string) string {
	name = strings.TrimSuffix(name, ".")
	if name == "" {
		return "@"
	}
	return name
}

// unquoteTXT removes the surrounding quotes some APIs add to TXT content.
func unquoteTXT(s string) string {
	if len(s) >= 2 && strings.HasPrefix(s, `"`) && strings.HasSuffix(s, `"`) {
		return s[1 : len(s)-1]
	}
	return s
}

// Interface guards
var (
	_ libdns.RecordGetter   = (*Provider)(nil)
	_ libdns.RecordAppender = (*Provider)(nil)
	_ libdns.RecordDeleter  = (*Provider)(nil)
)
