package control

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/caddyserver/certmagic"
	"github.com/floatlab/floatlab-core/internal/credentials"
	"github.com/floatlab/floatlab-core/internal/lab"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/google/uuid"
	"github.com/libdns/cloudflare"
	"github.com/libdns/digitalocean"
	"github.com/libdns/libdns"
	"go.uber.org/zap"
	"golang.org/x/net/publicsuffix"
)

const managementHTTPSPort = "8443"
const setupTXTName = "_floatlab"
const setupTXTTTL = time.Hour

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

type labDNSRequest struct {
	Provider string `json:"provider"`
	Domain   string `json:"domain"`
	Hostname string `json:"hostname"`
	APIToken string `json:"api_token"`
	AgreeTOS bool   `json:"agree_to_lets_encrypt_terms"`
}

type labDNSStatus struct {
	Provider string `json:"provider,omitempty"`
	Domain   string `json:"domain,omitempty"`
	Hostname string `json:"hostname,omitempty"`
	NodeID   string `json:"node_id,omitempty"`
	HTTPSURL string `json:"https_url,omitempty"`
	State    string `json:"state"`
	Message  string `json:"message"`
}

type labDNSSettings struct {
	labDNSStatus
	revision, encryptedToken, verifiedDay string
	publishedAt, checkedAt                int64
	tlsReady                              bool
}

func (settings labDNSSettings) status(labState lab.State, now time.Time) labDNSStatus {
	status := settings.labDNSStatus
	switch {
	case settings.revision == "":
		status.State, status.Message = "unconfigured", "Connect a DNS provider for DNS verification and management HTTPS."
	case !activeLabHost(labState, status.NodeID):
		status.State, status.Message = "attention", "The host configured to manage DNS is no longer active. Save DNS settings on an active host."
	case settings.checkedAt == 0:
		status.State, status.Message = "checking", "Waiting for the first DNS check."
	case now.Sub(time.Unix(settings.checkedAt, 0)) >= 4*labSetupInterval:
		status.State, status.Message = "attention", "The configured host has stopped reporting DNS health."
	case status.Message != "":
		status.State = "attention"
	default:
		status.State, status.Message = "ready", "Public DNS and management HTTPS are ready."
	}
	if settings.tlsReady && activeLabHost(labState, status.NodeID) && now.Sub(time.Unix(settings.checkedAt, 0)) < 4*labSetupInterval {
		status.HTTPSURL = "https://" + net.JoinHostPort(status.Hostname, managementHTTPSPort)
	}
	return status
}

func validDNSName(name string) bool {
	if len(name) > 253 || net.ParseIP(name) != nil {
		return false
	}
	if _, err := publicsuffix.EffectiveTLDPlusOne(name); err != nil {
		return false
	}
	for label := range strings.SplitSeq(name, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (s *Server) handleLabDNS(w http.ResponseWriter, r *http.Request) {
	if s.labSetup == nil {
		writeErrorCode(w, http.StatusServiceUnavailable, "lab_dns_unavailable", "Lab enrollment is unavailable")
		return
	}
	state := s.labSetup.snapshot()
	if r.Method == http.MethodGet {
		settings, err := s.loadLabDNS(r.Context(), true)
		if err != nil {
			writeError(w, http.StatusServiceUnavailable, "Lab DNS settings are unavailable")
			return
		}
		writeJSON(w, http.StatusOK, settings.status(state, time.Now()))
		return
	}
	if state.LabID == "" || !activeLabHost(state, state.NodeID) || !s.labSetup.listening {
		writeError(w, http.StatusServiceUnavailable, "DNS setup requires an active lab host with the management HTTPS listener available")
		return
	}
	var req labDNSRequest
	r.Body = http.MaxBytesReader(w, r.Body, 8*1024)
	if !decodeBody(w, r, &req) {
		return
	}
	req.Domain = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(req.Domain), "."))
	req.Hostname = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(req.Hostname), "."))
	req.APIToken = strings.TrimSpace(req.APIToken)
	if dnsProvider(req.Provider, req.APIToken) == nil || req.APIToken == "" || !req.AgreeTOS {
		writeError(w, http.StatusBadRequest, "Choose a supported provider, supply an API token, and accept the Let's Encrypt terms")
		return
	}
	if !validDNSName(req.Domain) || !validDNSName(req.Hostname) || len(setupTXTName)+1+len(req.Domain) > 253 ||
		len("_acme-challenge.")+len(req.Hostname) > 253 || (req.Hostname != req.Domain && !strings.HasSuffix(req.Hostname, "."+req.Domain)) {
		writeError(w, http.StatusBadRequest, "Enter a valid DNS zone and a management hostname within it")
		return
	}
	token, err := credentials.Encrypt(s.credentialKey(), req.APIToken)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Lab credential encryption is unavailable")
		return
	}
	settings := labDNSSettings{revision: uuid.NewString(), labDNSStatus: labDNSStatus{Provider: req.Provider, Domain: req.Domain, Hostname: req.Hostname, NodeID: state.NodeID}}
	_, err = s.labDatabase().Request(r.Context(), rqlite.Statement{SQL: `INSERT INTO lab_dns(id,revision,provider,domain,hostname,node_id,token)
		VALUES(1,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET revision=excluded.revision,provider=excluded.provider,domain=excluded.domain,
		hostname=excluded.hostname,node_id=excluded.node_id,token=excluded.token,published_at=0,verified_day='',checked_at=0,message='',tls_ready=0`,
		Params: []any{settings.revision, req.Provider, req.Domain, req.Hostname, state.NodeID, token}})
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, "Lab DNS settings could not be saved")
		return
	}
	writeJSON(w, http.StatusAccepted, settings.status(state, time.Now()))
}

func (s *Server) loadLabDNS(ctx context.Context, local bool) (labDNSSettings, error) {
	var settings labDNSSettings
	query := s.labDatabase().QueryStrong
	if local {
		query = s.labDatabase().QueryLocal
	}
	rows, err := query(ctx, rqlite.Statement{SQL: `SELECT revision,provider,domain,hostname,node_id,token,published_at,verified_day,checked_at,message,tls_ready FROM lab_dns WHERE id=1`})
	if err != nil || len(rows.Values) == 0 {
		return settings, err
	}
	row := rows.Values[0]
	settings.revision, settings.Provider, settings.Domain, settings.Hostname, settings.NodeID, settings.encryptedToken = str(row[0]), str(row[1]), str(row[2]), str(row[3]), str(row[4]), str(row[5])
	settings.publishedAt, settings.verifiedDay, settings.checkedAt, settings.Message, settings.tlsReady = int64(number(row[6])), str(row[7]), int64(number(row[8])), str(row[9]), number(row[10]) != 0
	return settings, nil
}

type labDNSProvider interface {
	certmagic.DNSProvider
	libdns.RecordGetter
	libdns.RecordSetter
}

func dnsProvider(provider, token string) labDNSProvider {
	switch provider {
	case "cloudflare":
		return &cloudflare.Provider{APIToken: token}
	case "digitalocean":
		return &digitalocean.Provider{APIToken: token}
	default:
		return nil
	}
}

func publishSetupTXT(ctx context.Context, provider labDNSProvider, domain, prefix, value string) error {
	zone := domain + "."
	records, err := provider.GetRecords(ctx, zone)
	if err != nil {
		return err
	}
	var existing libdns.Record
	for _, record := range records {
		rr := record.RR()
		if !strings.EqualFold(rr.Name, setupTXTName) || (rr.Type != "TXT" && rr.Type != "CNAME") {
			continue
		}
		if rr.Type != "TXT" || existing != nil || !strings.HasPrefix(strings.Trim(rr.Data, `"`), prefix) {
			return errSetupTXTConflict
		}
		existing = record
	}
	var expected libdns.Record = libdns.TXT{Name: setupTXTName, TTL: setupTXTTTL, Text: value}
	if existing == nil {
		_, err = provider.AppendRecords(ctx, zone, []libdns.Record{expected})
		return err
	}
	if rr := existing.RR(); rr.TTL == setupTXTTTL && strings.Trim(rr.Data, `"`) == value {
		return nil
	}
	// DigitalOcean's setter requires the existing record ID.
	if record, ok := existing.(digitalocean.DNS); ok {
		record.Record = expected.RR()
		expected = record
	}
	_, err = provider.SetRecords(ctx, zone, []libdns.Record{expected})
	return err
}

var errSetupTXTConflict = errors.New("verification record already exists")

func setupTXTValue(prefix, revision, day string) string {
	return fmt.Sprintf("%s%x", prefix, sha256.Sum256([]byte(revision+":"+day)))
}

func checkSetupTXT(ctx context.Context, provider labDNSProvider, settings *labDNSSettings, labID string, now time.Time, lookup func(context.Context, string, string) ([]string, error)) string {
	labHash := sha256.Sum256([]byte(labID))
	prefix := fmt.Sprintf("floatlab-%x-", labHash[:12])
	day := now.Format(time.DateOnly)
	want := setupTXTValue(prefix, settings.revision, day)
	if settings.publishedAt == 0 || time.Unix(settings.publishedAt, 0).UTC().Format(time.DateOnly) != day {
		if err := publishSetupTXT(ctx, provider, settings.Domain, prefix, want); err != nil {
			if errors.Is(err, errSetupTXTConflict) {
				return "The verification name already has a conflicting TXT or CNAME record."
			}
			return "Could not publish the verification TXT record. Check the provider token and DNS zone."
		}
		settings.publishedAt = now.Unix()
	}
	previousDay := now.AddDate(0, 0, -1).Format(time.DateOnly)
	previous := setupTXTValue(prefix, settings.revision, previousDay)
	allowPrevious := settings.verifiedDay == previousDay && now.Sub(time.Unix(settings.publishedAt, 0)) < setupTXTTTL
	current, reachable := true, true
	for _, address := range []string{"1.1.1.1:53", "8.8.8.8:53"} {
		values, err := lookup(ctx, address, setupTXTName+"."+settings.Domain+".")
		matched := err == nil && slices.Contains(values, want)
		current = current && matched
		reachable = reachable && (matched || (err == nil && allowPrevious && slices.Contains(values, previous)))
	}
	if current {
		settings.verifiedDay = day
	}
	if !reachable {
		return "Waiting for the verification TXT record at both 1.1.1.1 and 8.8.8.8. Check public DNS propagation and resolver access."
	}
	return ""
}

func lookupSetupTXT(ctx context.Context, address, name string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	resolver := net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	return resolver.LookupTXT(ctx, name)
}

func (s *Server) reconcileLabDNS(ctx context.Context, state lab.State, cert *managementCertificate) (*managementCertificate, labDNSStatus, error) {
	pass, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	settings, err := s.loadLabDNS(pass, false)
	if err != nil {
		return cert, labDNSStatus{State: "attention", Message: "Lab DNS settings are temporarily unavailable."}, err
	}
	owner := settings.NodeID == state.NodeID && settings.revision != ""
	if !owner || cert == nil || cert.revision != settings.revision {
		if cert != nil {
			cert.stop()
			cert = nil
		}
		s.labSetup.cert.Store(nil)
		if owner {
			cert, err = s.manageLabCertificate(ctx, state.LabID, settings)
		}
	}
	if owner {
		err = errors.Join(err, s.checkAndReportLabDNS(pass, state.LabID, &settings, cert))
	}
	return cert, settings.status(state, time.Now()), err
}

func (s *Server) checkAndReportLabDNS(ctx context.Context, labID string, settings *labDNSSettings, cert *managementCertificate) error {
	now := time.Now().UTC()
	settings.checkedAt, settings.tlsReady = now.Unix(), false
	if cert != nil {
		loaded, err := cert.magic.CacheManagedCertificate(ctx, settings.Hostname)
		if err == nil && loaded.Leaf != nil && now.After(loaded.Leaf.NotBefore) && now.Before(loaded.Leaf.NotAfter) {
			s.labSetup.cert.Store(&loaded.Certificate)
			settings.tlsReady = s.labSetup.listening
		}
	}
	token, err := credentials.Decrypt(s.credentialKey(), settings.encryptedToken)
	provider := dnsProvider(settings.Provider, token)
	if err != nil || provider == nil {
		settings.Message = "Could not load DNS provider credentials. Save a new token."
	} else {
		publishCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
		settings.Message = checkSetupTXT(publishCtx, provider, settings, labID, now, lookupSetupTXT)
		cancel()
		if settings.Message == "" && !settings.tlsReady {
			settings.Message = "DNS is verified. Waiting for the Let's Encrypt management certificate."
			if !s.labSetup.listening {
				settings.Message = "DNS is verified. The management HTTPS listener is unavailable."
			}
		}
	}
	_, err = s.labDatabase().Request(ctx, rqlite.Statement{SQL: `UPDATE lab_dns SET published_at=?,verified_day=?,checked_at=?,message=?,tls_ready=? WHERE id=1 AND revision=?`,
		Params: []any{settings.publishedAt, settings.verifiedDay, settings.checkedAt, settings.Message, settings.tlsReady, settings.revision}})
	return err
}

type managementCertificate struct {
	magic    *certmagic.Config
	stop     func()
	revision string
}

func (s *Server) manageLabCertificate(ctx context.Context, labID string, settings labDNSSettings) (*managementCertificate, error) {
	token, err := credentials.Decrypt(s.credentialKey(), settings.encryptedToken)
	provider := dnsProvider(settings.Provider, token)
	if err != nil || provider == nil {
		return nil, errors.New("management certificate DNS credentials unavailable")
	}
	var magic *certmagic.Config
	logger := zap.NewNop() // Provider errors can contain sensitive data.
	cache := certmagic.NewCache(certmagic.CacheOptions{Logger: logger, GetConfigForCert: func(certmagic.Certificate) (*certmagic.Config, error) {
		return magic, nil
	}})
	magic = certmagic.New(cache, certmagic.Config{Storage: &certmagic.FileStorage{Path: filepath.Join(s.labSetup.dataDir, "management-tls", labID)}, Logger: logger})
	magic.Issuers = []certmagic.Issuer{certmagic.NewACMEIssuer(magic, certmagic.ACMEIssuer{
		CA: certmagic.LetsEncryptProductionCA, Agreed: true, Logger: logger,
		DNS01Solver: &certmagic.DNS01Solver{DNSManager: certmagic.DNSManager{DNSProvider: provider, Resolvers: []string{"1.1.1.1:53", "8.8.8.8:53"}}},
	})}
	ctx, cancel := context.WithCancel(ctx)
	stop := func() { cancel(); cache.Stop() }
	if err := magic.ManageAsync(ctx, []string{settings.Hostname}); err != nil {
		stop()
		return nil, errors.New("could not start management certificate maintenance")
	}
	return &managementCertificate{magic: magic, stop: stop, revision: settings.revision}, nil
}

func (s *Server) startManagementHTTPS() func() {
	listener, err := net.Listen("tcp", ":"+managementHTTPSPort)
	if err != nil {
		s.log.Warn("management HTTPS listener unavailable", zap.Error(err))
		return func() {}
	}
	s.labSetup.listening = true
	server := &http.Server{Handler: s.router, ReadTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second, TLSConfig: &tls.Config{
		MinVersion: tls.VersionTLS12,
		GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			cert := s.labSetup.cert.Load()
			if cert == nil || hello.ServerName == "" || time.Now().After(cert.Leaf.NotAfter) || cert.Leaf.VerifyHostname(hello.ServerName) != nil {
				return nil, errors.New("management HTTPS certificate unavailable for this hostname")
			}
			return cert, nil
		},
	}}
	go func() {
		if err := server.ServeTLS(listener, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.log.Warn("management HTTPS listener stopped", zap.Error(err))
		}
	}()
	return func() { _ = server.Close() }
}
