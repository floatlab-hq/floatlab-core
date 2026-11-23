package control

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/api/openapi"
	"github.com/floatlab/floatlab-core/internal/credentials"
	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/pkg/config"
	"github.com/floatlab/floatlab-core/pkg/notify"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/libdns/digitalocean"
	"github.com/libdns/libdns"
	"go.uber.org/zap"
)

func TestLabSetupAlertsAndDNSSettings(t *testing.T) {
	ctx := context.Background()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "lab.sqlite"), "first")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := rqlite.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err := config.Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	s := NewServer(&Config{JWTSecret: "test-secret", CredentialKey: make([]byte, 32)}, db, config.NewStore(db), nil, nil, notify.NewBroker(), nil, zap.NewNop())
	jwt := signedToken(t, "test-secret", []string{"admin"})
	const dnsPath = "/api/v1/lab/dns"
	call := func(method, path, body string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+jwt)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		if path == dnsPath && want < 300 {
			if err := openapi.ValidateJSONResponse(method, path, want, w.Body.Bytes()); err != nil {
				t.Fatal(err)
			}
		}
		return w.Body.Bytes()
	}
	call(http.MethodGet, dnsPath, "", http.StatusServiceUnavailable)
	call(http.MethodPut, dnsPath, "", http.StatusServiceUnavailable)
	state := lab.State{LabID: "lab", NodeID: "first", Members: []lab.Member{{NodeID: "first", Status: "active"}}}
	s.SetLabSetup(func() lab.State { return state }, t.TempDir())
	s.labSetup.listening = true
	call(http.MethodPut, dnsPath, `{"provider":"cloudflare","domain":"example.com","hostname":"unrelated.example.org","api_token":"top-secret","agree_to_lets_encrypt_terms":true}`, http.StatusBadRequest)
	call(http.MethodPut, dnsPath, `{"provider":"cloudflare","domain":"example.com","hostname":"lab.example.com","api_token":"top-secret"}`, http.StatusBadRequest)
	call(http.MethodPut, dnsPath, `{"provider":"cloudflare","domain":"EXAMPLE.COM.","hostname":"lab.example.com","api_token":"top-secret","agree_to_lets_encrypt_terms":true}`, http.StatusAccepted)
	if response := string(call(http.MethodGet, dnsPath, "", http.StatusOK)); strings.Contains(response, "token") || strings.Contains(response, "top-secret") || !strings.Contains(response, `"domain":"example.com"`) {
		t.Fatalf("unexpected DNS response: %s", response)
	}
	settings, err := s.loadLabDNS(ctx, true)
	if err != nil || settings.encryptedToken == "top-secret" || settings.NodeID != "first" {
		t.Fatalf("invalid stored settings or plaintext token: %v", err)
	}
	if decoded, err := credentials.Decrypt(s.credentialKey(), settings.encryptedToken); err != nil || decoded != "top-secret" {
		t.Fatal("stored token did not decrypt")
	}
	now := time.Now().UTC()
	check := func(dns labDNSStatus, expected ...string) {
		t.Helper()
		now = now.Add(time.Second)
		if err := s.evaluateLabSetup(ctx, state, dns, now); err != nil {
			t.Fatal(err)
		}
		var alerts []struct {
			RuleID   string `json:"rule_id"`
			Severity string `json:"severity"`
			Kind     string `json:"kind"`
		}
		body := call(http.MethodGet, "/api/v1/alerts?state=active&kind=setup", "", http.StatusOK)
		if err := json.Unmarshal(body, &alerts); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, alert := range alerts {
			if alert.Severity != "info" || alert.Kind != "setup" {
				t.Fatalf("unexpected setup alert: %+v", alert)
			}
			ids = append(ids, alert.RuleID)
		}
		slices.Sort(ids)
		if !slices.Equal(ids, expected) {
			t.Fatalf("setup alerts %v, want %v", ids, expected)
		}
	}
	check(settings.status(state, now), "setup.dns", "setup.second_host", "setup.third_host")
	state.Members = append(state.Members, lab.Member{NodeID: "second", Status: "active"}, lab.Member{NodeID: "third", Status: "joining"})
	check(labDNSStatus{State: "ready"}, "setup.third_host")
	state.Members[2].Status = "active"
	check(labDNSStatus{State: "ready"})
	state.Members[2].Status = "removed"
	check(labDNSStatus{State: "ready"}, "setup.third_host")
}

type setupDNSStub struct {
	labDNSProvider
	records []libdns.Record
	zone    string
	writes  int
}

func (p *setupDNSStub) GetRecords(_ context.Context, zone string) ([]libdns.Record, error) {
	p.zone = zone
	return p.records, nil
}

func (p *setupDNSStub) AppendRecords(_ context.Context, _ string, records []libdns.Record) ([]libdns.Record, error) {
	p.writes++
	p.records = []libdns.Record{digitalocean.DNS{ID: "1234", Record: records[0].RR()}}
	return p.records, nil
}

func (p *setupDNSStub) SetRecords(_ context.Context, _ string, records []libdns.Record) ([]libdns.Record, error) {
	if record, ok := records[0].(digitalocean.DNS); !ok || record.ID != "1234" {
		return nil, errors.New("missing DigitalOcean record ID")
	}
	p.writes++
	p.records = records
	return records, nil
}

func TestSetupTXTVerificationAndDailyRotation(t *testing.T) {
	provider := &setupDNSStub{}
	settings := labDNSSettings{revision: "settings", labDNSStatus: labDNSStatus{Domain: "example.com"}}
	now := time.Date(2026, 11, 23, 1, 0, 0, 0, time.UTC)
	var stale string
	var queries []string
	lookup := func(_ context.Context, resolver, name string) ([]string, error) {
		t.Helper()
		if name != "_floatlab.example.com." {
			t.Fatalf("queried %q", name)
		}
		queries = append(queries, resolver)
		if resolver == "8.8.8.8:53" && stale != "" {
			return []string{stale}, nil
		}
		return []string{strings.Trim(provider.records[0].RR().Data, `"`)}, nil
	}
	check := func(at time.Time, healthy bool) {
		t.Helper()
		queries = nil
		if message := checkSetupTXT(context.Background(), provider, &settings, "lab", at, lookup); (message == "") != healthy {
			t.Fatalf("check at %v yielded %q, healthy = %v", at, message, healthy)
		}
		if !slices.Equal(queries, []string{"1.1.1.1:53", "8.8.8.8:53"}) {
			t.Fatalf("resolver queries = %v", queries)
		}
	}
	check(now, true)
	first := provider.records[0].RR()
	if provider.zone != "example.com." || first.Name != "_floatlab" || first.Type != "TXT" || first.TTL != 3600*time.Second {
		t.Fatalf("unexpected record in %q: %+v", provider.zone, first)
	}
	check(now.Add(time.Minute), true)
	stale = strings.Trim(first.Data, `"`)
	next := now.AddDate(0, 0, 1)
	check(next, true)
	if first.Data == provider.records[0].RR().Data || provider.writes != 2 || settings.verifiedDay != now.Format(time.DateOnly) {
		t.Fatal("daily rotation did not publish exactly once and wait for both current answers")
	}
	check(next.Add(time.Hour), false)
	stale = ""
	check(next.Add(time.Hour+time.Minute), true)
	if settings.verifiedDay != next.Format(time.DateOnly) {
		t.Fatal("both resolvers were not recorded as verified")
	}
	provider.records = []libdns.Record{libdns.TXT{Name: "_floatlab", Text: "belongs-to-another-lab"}}
	if err := publishSetupTXT(context.Background(), provider, "example.com", "floatlab-owned-", "floatlab-owned-check"); !errors.Is(err, errSetupTXTConflict) || provider.writes != 2 {
		t.Fatalf("foreign TXT record was not protected: %v", err)
	}
}
