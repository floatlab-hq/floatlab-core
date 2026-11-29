package notify

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
)

var Providers = []string{"webhook", "google_chat", "home_assistant", "web_push", "discord", "ntfy", "telegram", "slack", "pushover", "matrix", "apprise"}

func ValidateDestination(d Destination) error {
	if strings.TrimSpace(d.Name) == "" || len(d.Name) > 100 {
		return errors.New("destination name must contain 1-100 bytes")
	}
	found := false
	for _, p := range Providers {
		if d.Provider == p {
			found = true
		}
	}
	if !found {
		return errors.New("unsupported notification provider")
	}
	c := d.Config
	required := []string{}
	switch d.Provider {
	case "telegram":
		required = []string{"token", "chat_id"}
	case "pushover":
		required = []string{"token", "user"}
	case "home_assistant":
		required = []string{"url", "token"}
	case "ntfy":
		required = []string{"url", "topic"}
	case "matrix":
		required = []string{"url", "token", "room_id"}
	case "web_push":
		required = []string{"url", "p256dh", "auth"}
	default:
		required = []string{"url"}
	}
	for _, key := range required {
		if strings.TrimSpace(c[key]) == "" {
			return fmt.Errorf("%s requires config.%s", d.Provider, key)
		}
	}
	for key, value := range c {
		if len(value) > 8192 || strings.ContainsAny(key+value, "\x00\r\n") {
			return errors.New("destination configuration contains invalid or oversized fields")
		}
	}
	if c["url"] != "" {
		if err := validateURL(c["url"], d.Provider == "web_push"); err != nil {
			return err
		}
	}
	if d.Provider == "web_push" {
		p, err := base64.RawURLEncoding.DecodeString(c["p256dh"])
		if err != nil {
			return errors.New("invalid push public key")
		}
		if _, err = ecdh.P256().NewPublicKey(p); err != nil {
			return errors.New("invalid push public key")
		}
		a, err := base64.RawURLEncoding.DecodeString(c["auth"])
		if err != nil || len(a) != 16 {
			return errors.New("invalid push authentication key")
		}
	}
	return nil
}
func validateURL(raw string, public bool) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return errors.New("a valid HTTP(S) URL without userinfo or fragment is required")
	}
	if public {
		host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
		ip := net.ParseIP(host)
		if u.Scheme != "https" || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || (ip != nil && !publicIP(ip)) {
			return errors.New("browser push requires a public HTTPS endpoint")
		}
	}
	return nil
}
func publicIP(ip net.IP) bool {
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() {
		return false
	}
	address, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	address = address.Unmap()
	// Shared and special-purpose ranges can contain provider metadata services.
	for _, blocked := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "2001:db8::/32"} {
		if netip.MustParsePrefix(blocked).Contains(address) {
			return false
		}
	}
	return true
}
func HTTPClient(public bool) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 10 * time.Second
	if public {
		transport.Proxy = nil
		transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, err
			}
			addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, errors.New("push endpoint DNS lookup failed")
			}
			if len(addresses) == 0 {
				return nil, errors.New("push endpoint has no public address")
			}
			for _, a := range addresses {
				if !publicIP(a.IP) {
					return nil, errors.New("push endpoint resolved to a non-public address")
				}
			}
			var last error
			for _, a := range addresses {
				connection, e := (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, net.JoinHostPort(a.IP.String(), port))
				if e == nil {
					return connection, nil
				}
				last = e
			}
			return nil, last
		}
	}
	return &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type DeliveryError struct {
	Status     int
	RetryAfter time.Duration
}

func (e *DeliveryError) Error() string {
	if e.Status == 0 {
		return "notification request failed"
	}
	return fmt.Sprintf("notification provider returned HTTP %d", e.Status)
}
func (e *DeliveryError) Retryable() bool {
	return e.Status == 0 || e.Status == 408 || e.Status == 429 || e.Status >= 500
}

type Sender struct {
	Client       *http.Client
	PushClient   *http.Client
	VAPIDPrivate string
	VAPIDPublic  string
}

func clipped(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
func (s Sender) Send(ctx context.Context, d Destination, n Notification) error {
	if err := ValidateDestination(d); err != nil {
		return err
	}
	c := d.Config
	text := clipped(n.Title, 200) + "\n" + clipped(n.Body, 2800)
	address, method := c["url"], http.MethodPost
	var payload any
	switch d.Provider {
	case "google_chat", "slack":
		payload = map[string]string{"text": text}
	case "discord":
		payload = map[string]any{"content": clipped(text, 1900), "allowed_mentions": map[string]any{"parse": []string{}}}
	case "home_assistant":
		payload = map[string]string{"title": clipped(n.Title, 200), "message": clipped(n.Body, 2800)}
	case "ntfy":
		payload = map[string]any{"topic": c["topic"], "title": clipped(n.Title, 200), "message": clipped(n.Body, 2800), "priority": map[string]int{"critical": 5, "warning": 4, "info": 3}[n.Severity]}
	case "telegram":
		address = "https://api.telegram.org/bot" + url.PathEscape(c["token"]) + "/sendMessage"
		payload = map[string]string{"chat_id": c["chat_id"], "text": text}
	case "matrix":
		base, _ := url.Parse(address)
		address = base.JoinPath("_matrix", "client", "v3", "rooms", url.PathEscape(c["room_id"]), "send", "m.room.message", url.PathEscape(n.ID)).String()
		method = http.MethodPut
		payload = map[string]string{"msgtype": "m.text", "body": text}
	case "apprise":
		payload = map[string]string{"title": clipped(n.Title, 200), "body": clipped(n.Body, 2800), "format": "text"}
		if c["urls"] != "" {
			payload.(map[string]string)["urls"] = c["urls"]
		}
		if c["tag"] != "" {
			payload.(map[string]string)["tag"] = c["tag"]
		}
	case "web_push":
		message := map[string]any{"id": n.ID, "title": clipped(n.Title, 128), "body": clipped(n.Body, 400), "severity": n.Severity, "kind": clipped(n.Kind, 64), "stack_id": clipped(n.StackID, 64), "node_id": clipped(n.NodeID, 64), "created_at": n.CreatedAt, "url": "/"}
		b, err := json.Marshal(message)
		if err != nil {
			return err
		}
		client := s.PushClient
		if client == nil {
			client = HTTPClient(true)
		}
		response, err := webpush.SendNotificationWithContext(ctx, b, &webpush.Subscription{Endpoint: c["url"], Keys: webpush.Keys{Auth: c["auth"], P256dh: c["p256dh"]}}, &webpush.Options{HTTPClient: client, VAPIDPrivateKey: s.VAPIDPrivate, VAPIDPublicKey: s.VAPIDPublic, Subscriber: "https://floatlab.local", TTL: 3600})
		return checkResponse(response, err, d.Provider)
	default:
		payload = n
	}
	var body []byte
	contentType := "application/json"
	if d.Provider == "pushover" {
		address = "https://api.pushover.net/1/messages.json"
		contentType = "application/x-www-form-urlencoded"
		body = []byte(url.Values{"token": {c["token"]}, "user": {c["user"]}, "title": {clipped(n.Title, 200)}, "message": {clipped(n.Body, 1000)}}.Encode())
	} else {
		var err error
		body, err = json.Marshal(payload)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid notification request")
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("User-Agent", "FloatLab notifications")
	req.Header.Set("Idempotency-Key", n.ID)
	if c["token"] != "" && d.Provider != "telegram" && d.Provider != "pushover" {
		req.Header.Set("Authorization", "Bearer "+c["token"])
	} else if c["user"] != "" && d.Provider != "pushover" {
		req.SetBasicAuth(c["user"], c["password"])
	}
	client := s.Client
	if client == nil {
		client = HTTPClient(false)
	}
	response, err := client.Do(req)
	return checkResponse(response, err, d.Provider)
}
func checkResponse(response *http.Response, err error, provider string) error {
	if err != nil {
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		return &DeliveryError{}
	}
	defer response.Body.Close()
	body, readErr := io.ReadAll(io.LimitReader(response.Body, 64<<10))
	if readErr != nil {
		return &DeliveryError{}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		delay := time.Duration(0)
		if seconds, e := time.ParseDuration(response.Header.Get("Retry-After") + "s"); e == nil {
			delay = seconds
		} else if date, e := http.ParseTime(response.Header.Get("Retry-After")); e == nil {
			delay = time.Until(date)
		}
		if delay > 24*time.Hour {
			delay = 24 * time.Hour
		}
		return &DeliveryError{Status: response.StatusCode, RetryAfter: delay}
	}
	if provider == "telegram" {
		var result struct {
			OK bool `json:"ok"`
		}
		if json.Unmarshal(body, &result) != nil || !result.OK {
			return &DeliveryError{Status: 400}
		}
	}
	if provider == "pushover" {
		var result struct {
			Status int `json:"status"`
		}
		if json.Unmarshal(body, &result) != nil || result.Status != 1 {
			return &DeliveryError{Status: 400}
		}
	}
	return nil
}
