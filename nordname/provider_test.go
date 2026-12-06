package nordname

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/libdns/libdns"
)

// fakeAPI is a minimal in-memory imitation of the NordName DNS API.
type fakeAPI struct {
	t      *testing.T
	token  string
	mu     sync.Mutex
	nextID int
	recs   []map[string]any
	calls  []string // "METHOD /path?query"

	// failures makes the next N requests to a path answer with the given status.
	failPath   string
	failStatus int
	failCount  int

	// emptyPostBody makes add_dns_record answer 200 with an empty body.
	emptyPostBody bool
}

func newFakeAPI(t *testing.T) (*fakeAPI, *httptest.Server) {
	f := &fakeAPI{t: t, token: "secret", nextID: 100}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.calls = append(f.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)

	if r.Header.Get("Authorization") != "token "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"status":401,"detail":"Invalid token.","error_code":"authentication_failed"}`))
		return
	}

	if f.failCount > 0 && strings.HasSuffix(r.URL.Path, f.failPath) {
		f.failCount--
		w.WriteHeader(f.failStatus)
		_, _ = w.Write([]byte(`temporary failure`))
		return
	}

	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/get_dns_zone"):
		_ = json.NewEncoder(w).Encode(f.recs)

	case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/add_dns_record"):
		if q.Get("type") == "" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"status":400,"detail":"DNS Record Type is required"}`))
			return
		}
		f.nextID++
		rec := map[string]any{
			"id":      f.nextID,
			"name":    q.Get("name"),
			"type":    q.Get("type"),
			"ttl":     json.Number(q.Get("ttl")),
			"content": q.Get("content"),
		}
		f.recs = append(f.recs, rec)
		if f.emptyPostBody {
			return
		}
		_ = json.NewEncoder(w).Encode(rec)

	case r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/delete_dns_record"):
		id := q.Get("id")
		for i, rec := range f.recs {
			if jsonID(rec["id"]) == id {
				f.recs = append(f.recs[:i], f.recs[i+1:]...)
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":404,"detail":"Not found."}`))

	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func jsonID(v any) string {
	b, _ := json.Marshal(v)
	return strings.Trim(string(b), `"`)
}

func (f *fakeAPI) callCount(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func newProvider(srv *httptest.Server) *Provider {
	return &Provider{APIToken: "secret", Endpoint: srv.URL + "/api/v3/"}
}

func TestGetRecordsParsesAPIFormats(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.recs = []map[string]any{
		{"id": 1, "name": "www", "type": "A", "ttl": 3600, "content": "192.0.2.1"},
		{"id": "2", "name": "_acme-challenge.example.com", "type": "txt", "ttl": 3600, "content": `"token-value"`},
		{"id": 3, "name": "@", "type": "MX", "ttl": 3600, "content": "10 mail.example.com."},
	}

	recs, err := newProvider(srv).GetRecords(context.Background(), "example.com.")
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("got %d records, want 3", len(recs))
	}

	txt, ok := recs[1].(libdns.TXT)
	if !ok {
		t.Fatalf("record 1 is %T, want libdns.TXT", recs[1])
	}
	if txt.Name != "_acme-challenge" {
		t.Errorf("TXT name = %q, want relative name", txt.Name)
	}
	if txt.Text != "token-value" {
		t.Errorf("TXT text = %q, want quotes removed", txt.Text)
	}
	if txt.ProviderData != "2" {
		t.Errorf("TXT ProviderData = %v, want \"2\"", txt.ProviderData)
	}
	if got := recs[0].RR(); got.Name != "www" || got.Type != "A" || got.TTL != time.Hour {
		t.Errorf("A record = %+v", got)
	}
}

func TestAppendRecordsRaisesTTLAndKeepsID(t *testing.T) {
	f, srv := newFakeAPI(t)
	p := newProvider(srv)

	in := []libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: "abc", TTL: 2 * time.Minute}}
	out, err := p.AppendRecords(context.Background(), "example.com.", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 {
		t.Fatalf("got %d records, want 1", len(out))
	}
	txt := out[0].(libdns.TXT)
	if txt.TTL != MinTTL {
		t.Errorf("TTL = %v, want %v", txt.TTL, MinTTL)
	}
	if txt.ProviderData != "101" {
		t.Errorf("ProviderData = %v, want \"101\"", txt.ProviderData)
	}

	call := f.calls[0]
	for _, want := range []string{"POST /api/v3/domain/example.com/add_dns_record?", "type=TXT", "ttl=3600", "name=_acme-challenge", "content=abc"} {
		if !strings.Contains(call, want) {
			t.Errorf("request %q does not contain %q", call, want)
		}
	}
}

func TestAppendRecordsWithEmptyResponse(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.emptyPostBody = true

	out, err := newProvider(srv).AppendRecords(context.Background(), "example.com.",
		[]libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: "abc"}})
	if err != nil {
		t.Fatal(err)
	}
	txt := out[0].(libdns.TXT)
	if txt.Text != "abc" || txt.TTL != MinTTL {
		t.Errorf("record = %+v, want the requested values", txt)
	}
}

func TestAppendIsNotRetried(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.failPath, f.failStatus, f.failCount = "/add_dns_record", http.StatusBadGateway, 5

	_, err := newProvider(srv).AppendRecords(context.Background(), "example.com.",
		[]libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: "abc"}})
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := f.callCount("POST"); n != 1 {
		t.Errorf("POST sent %d times, want 1 (no retries, to avoid duplicates)", n)
	}
}

func TestDeleteByProviderData(t *testing.T) {
	f, srv := newFakeAPI(t)
	p := newProvider(srv)
	ctx := context.Background()

	created, err := p.AppendRecords(ctx, "example.com.", []libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: "abc"}})
	if err != nil {
		t.Fatal(err)
	}
	deleted, err := p.DeleteRecords(ctx, "example.com.", created)
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || len(f.recs) != 0 {
		t.Fatalf("deleted %d, left %d; want 1 and 0", len(deleted), len(f.recs))
	}
	if n := f.callCount("GET"); n != 0 {
		t.Errorf("zone read %d times, want 0 (the ID is known)", n)
	}
}

func TestDeleteByLookup(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.recs = []map[string]any{
		{"id": 7, "name": "_acme-challenge", "type": "TXT", "ttl": 3600, "content": "keep"},
		{"id": 8, "name": "_acme-challenge", "type": "TXT", "ttl": 3600, "content": "remove"},
	}

	deleted, err := newProvider(srv).DeleteRecords(context.Background(), "example.com.",
		[]libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: "remove"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || len(f.recs) != 1 || jsonID(f.recs[0]["id"]) != "7" {
		t.Fatalf("deleted %d, remaining %v", len(deleted), f.recs)
	}
}

func TestDeleteMissingRecordIsIgnored(t *testing.T) {
	_, srv := newFakeAPI(t)

	_, err := newProvider(srv).DeleteRecords(context.Background(), "example.com.",
		[]libdns.Record{libdns.TXT{Name: "_acme-challenge", Text: "x", ProviderData: "999"}})
	if err != nil {
		t.Fatalf("deleting a missing record returned %v, want nil", err)
	}
}

func TestReadsAreRetried(t *testing.T) {
	f, srv := newFakeAPI(t)
	f.failPath, f.failStatus, f.failCount = "/get_dns_zone", http.StatusServiceUnavailable, 1

	if _, err := newProvider(srv).GetRecords(context.Background(), "example.com."); err != nil {
		t.Fatalf("GetRecords after one 503 returned %v, want success on retry", err)
	}
	if n := f.callCount("GET"); n != 2 {
		t.Errorf("GET sent %d times, want 2", n)
	}
}

func TestAPIErrorMessage(t *testing.T) {
	_, srv := newFakeAPI(t)
	p := newProvider(srv)
	p.APIToken = "wrong"

	_, err := p.GetRecords(context.Background(), "example.com.")
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"401", "authentication_failed", "Invalid token."} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not contain %q", err, want)
		}
	}
}

func TestMissingToken(t *testing.T) {
	_, err := (&Provider{}).GetRecords(context.Background(), "example.com.")
	if err == nil || !strings.Contains(err.Error(), "missing API token") {
		t.Fatalf("error = %v, want missing API token", err)
	}
}

func TestRelativeName(t *testing.T) {
	cases := map[string]string{
		"_acme-challenge":              "_acme-challenge",
		"_acme-challenge.example.com":  "_acme-challenge",
		"_acme-challenge.example.com.": "_acme-challenge",
		"example.com":                  "@",
		"":                             "@",
		"@":                            "@",
	}
	for in, want := range cases {
		if got := relativeName(in, "example.com."); got != want {
			t.Errorf("relativeName(%q) = %q, want %q", in, got, want)
		}
	}
}
