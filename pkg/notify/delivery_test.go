package notify

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

type requestFunc func(*http.Request) (*http.Response, error)

func (f requestFunc) Do(r *http.Request) (*http.Response, error)        { return f(r) }
func (f requestFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func TestProviderRequests(t *testing.T) {
	for _, provider := range Providers {
		if provider == "web_push" {
			continue
		}
		t.Run(provider, func(t *testing.T) {
			d := Destination{Name: "test", Provider: provider, Config: map[string]string{"url": "https://notify.example/hook?key=secret", "token": "secret-token", "user": "user-key", "chat_id": "chat", "topic": "topic", "room_id": "!room:example", "urls": "ntfy://example/topic"}}
			client := &http.Client{Transport: requestFunc(func(r *http.Request) (*http.Response, error) {
				body, _ := io.ReadAll(r.Body)
				if r.Header.Get("Idempotency-Key") != "notification-id" {
					t.Error("missing notification identity")
				}
				if provider == "pushover" {
					if r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || !strings.Contains(string(body), "user=user-key") {
						t.Errorf("bad Pushover payload %s", body)
					}
					return response(200, `{"status":1}`), nil
				}
				var payload map[string]any
				if err := json.Unmarshal(body, &payload); err != nil {
					t.Fatal(err)
				}
				switch provider {
				case "google_chat", "slack":
					if payload["text"] != "Title\nBody" {
						t.Error(payload)
					}
				case "discord":
					if payload["content"] != "Title\nBody" || payload["allowed_mentions"] == nil {
						t.Error(payload)
					}
				case "home_assistant":
					if payload["message"] != "Body" || r.Header.Get("Authorization") != "Bearer secret-token" {
						t.Error(payload)
					}
				case "ntfy":
					if payload["topic"] != "topic" || payload["priority"] != float64(5) {
						t.Error(payload)
					}
				case "telegram":
					if r.URL.Host != "api.telegram.org" || !strings.Contains(r.URL.Path, "/botsecret-token/sendMessage") || payload["chat_id"] != "chat" {
						t.Errorf("bad Telegram request %s", r.URL.Path)
					}
					return response(200, `{"ok":true}`), nil
				case "matrix":
					if r.Method != "PUT" || !strings.Contains(r.URL.Path, "/send/m.room.message/notification-id") || payload["msgtype"] != "m.text" {
						t.Error(payload)
					}
				case "apprise":
					if payload["urls"] != "ntfy://example/topic" || payload["format"] != "text" {
						t.Error(payload)
					}
				case "webhook":
					if payload["id"] != "notification-id" || payload["severity"] != "critical" {
						t.Error(payload)
					}
				}
				return response(200, `{}`), nil
			})}
			if err := (Sender{Client: client}).Send(t.Context(), d, Notification{ID: "notification-id", Title: "Title", Body: "Body", Severity: "critical"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestPushEncryptionAndValidation(t *testing.T) {
	receiver, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	d := Destination{Name: "Browser", Provider: "web_push", Config: map[string]string{"url": "https://push.example/send", "p256dh": base64.RawURLEncoding.EncodeToString(receiver.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(auth)}}
	private, public, err := webpush.GenerateVAPIDKeys()
	if err != nil {
		t.Fatal(err)
	}
	sender := Sender{VAPIDPrivate: private, VAPIDPublic: public, PushClient: &http.Client{Transport: requestFunc(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "private body") || len(body) < 100 {
			t.Fatal("push body was not encrypted")
		}
		if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.Contains(r.Header.Get("Authorization"), "vapid") {
			t.Fatal("missing Web Push authentication/encryption")
		}
		return response(201, ""), nil
	})}}
	if err = sender.Send(t.Context(), d, Notification{ID: "id", Title: "Title", Body: "private body"}); err != nil {
		t.Fatal(err)
	}
	for _, endpoint := range []string{"http://push.example", "https://127.0.0.1/push", "https://169.254.169.254/", "https://[::1]/", "https://user:secret@push.example/"} {
		d.Config["url"] = endpoint
		if ValidateDestination(d) == nil {
			t.Fatalf("accepted unsafe browser endpoint %s", endpoint)
		}
	}
	if publicIP([]byte{169, 254, 169, 254}) {
		t.Fatal("metadata IP was public")
	}
}
func TestTransportErrorRedactionAndResponses(t *testing.T) {
	client := &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("https://example/?secret=top-secret failed")
	})}
	err := (Sender{Client: client}).Send(t.Context(), Destination{Name: "x", Provider: "webhook", Config: map[string]string{"url": "https://example/?secret=top-secret"}}, Notification{})
	if err == nil || strings.Contains(err.Error(), "top-secret") {
		t.Fatal("transport secret exposed", err)
	}
	if checkResponse(response(200, `{"ok":false}`), nil, "telegram") == nil {
		t.Fatal("Telegram rejected delivery accepted")
	}
	if checkResponse(response(200, `{"status":0}`), nil, "pushover") == nil {
		t.Fatal("Pushover rejected delivery accepted")
	}
}
func notificationFixture(t *testing.T) Store {
	t.Helper()
	db, err := rqlite.OpenLocal(filepath.Join(t.TempDir(), "notify.sqlite"), "node")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err = rqlite.Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(t.Context(), db); err != nil {
		t.Fatal(err)
	}
	return Store{DB: db, Key: []byte(strings.Repeat("k", 32))}
}
func TestDurableDeliveryRetrySilenceAndSecrets(t *testing.T) {
	store := notificationFixture(t)
	ctx := t.Context()
	d, err := store.Save(ctx, Destination{Name: "Hook", Provider: "webhook", Enabled: true, Config: map[string]string{"url": "https://notify.example/?secret=hidden", "token": "secret-token"}})
	if err != nil {
		t.Fatal(err)
	}
	if d.Config != nil {
		t.Fatal("write returned secrets")
	}
	rows, _ := store.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT config_cipher FROM notification_destinations`})
	if strings.Contains(rows.Values[0][0].(string), "secret") {
		t.Fatal("plaintext configuration persisted")
	}
	listed, err := store.List(ctx)
	if err != nil || len(listed) != 1 || listed[0].Config != nil {
		t.Fatal(listed, err)
	}
	d.Name = "Updated"
	if _, err = store.Save(ctx, d); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Get(ctx, d.ID)
	if err != nil || loaded.Config["token"] != "secret-token" {
		t.Fatal("credential update lost", err)
	}
	n := Notification{Title: "Title", Body: "Body", Severity: "critical"}
	if err = Create(ctx, store.DB, nil, &n); err != nil {
		t.Fatal(err)
	}
	calls := 0
	sender := Sender{Client: &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) {
		calls++
		if calls == 1 {
			r := response(429, "credential must not be recorded")
			r.Header.Set("Retry-After", "300")
			return r, nil
		}
		return response(204, ""), nil
	})}}
	now := time.Now().UTC()
	if err = store.DeliverPending(ctx, now, sender); err != nil {
		t.Fatal(err)
	}
	check := func(state string, attempts float64) {
		t.Helper()
		r, err := store.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT state,attempts,last_error FROM notification_deliveries WHERE notification_id=?`, Params: []any{n.ID}})
		if err != nil || len(r.Values) != 1 || r.Values[0][0] != state || r.Values[0][1] != attempts {
			t.Fatal(r, err)
		}
		if strings.Contains(fmtString(r.Values[0][2]), "credential") {
			t.Fatal("provider response leaked")
		}
	}
	check("pending", 1)
	if err = store.DeliverPending(ctx, now.Add(time.Minute), sender); err != nil || calls != 1 {
		t.Fatal("retry ignored Retry-After", err, calls)
	}
	// A reconstructed sender/store uses the durable queue, not process memory.
	restarted := Store{DB: store.DB, Key: store.Key}
	if err = restarted.DeliverPending(ctx, now.Add(6*time.Minute), sender); err != nil {
		t.Fatal(err)
	}
	check("sent", 2)
	if err = restarted.DeliverPending(ctx, now.Add(7*time.Minute), sender); err != nil || calls != 2 {
		t.Fatal("sent delivery repeated", err, calls)
	}
	muted := Notification{Title: "Muted", Body: "Body", Severity: "warning"}
	Create(ctx, store.DB, nil, &muted)
	store.DB.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE notifications SET state='silenced',silenced_until=? WHERE id=?`, Params: []any{now.Add(time.Hour).Format(time.RFC3339Nano), muted.ID}}})
	if err = store.DeliverPending(ctx, now.Add(10*time.Minute), sender); err != nil || calls != 2 {
		t.Fatal("muted notification dispatched", err, calls)
	}
	if err = store.DeliverPending(ctx, now.Add(2*time.Hour), sender); err != nil || calls != 3 {
		t.Fatal("mute expiry not dispatched", err, calls)
	}
}
func fmtString(v any) string { s, _ := v.(string); return s }
func TestPushKeysPersistAndRevokedSubscriptionsDisable(t *testing.T) {
	store := notificationFixture(t)
	ctx := context.Background()
	private, public, err := store.PushKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a, b, err := store.PushKeys(ctx)
	if err != nil || a != private || b != public {
		t.Fatal("VAPID key changed", err)
	}
	receiver, _ := ecdh.P256().GenerateKey(rand.Reader)
	d, err := store.Save(ctx, Destination{Name: "Browser", Provider: "web_push", Enabled: true, Config: map[string]string{"url": "https://push.example/send", "p256dh": base64.RawURLEncoding.EncodeToString(receiver.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}})
	if err != nil {
		t.Fatal(err)
	}
	n := Notification{Title: "gone", Body: "body", Severity: "info"}
	Create(ctx, store.DB, nil, &n)
	if err = store.DeliverPending(ctx, time.Now(), Sender{PushClient: &http.Client{Transport: requestFunc(func(*http.Request) (*http.Response, error) { return response(410, "gone"), nil })}}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Get(ctx, d.ID)
	if err != nil || loaded.Enabled {
		t.Fatal("revoked subscription remained enabled", err)
	}
}
