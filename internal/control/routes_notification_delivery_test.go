package control

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/floatlab/floatlab-core/api/openapi"
	"github.com/floatlab/floatlab-core/pkg/notify"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

func TestNotificationDestinationAPIKeepsSecretsOutOfOperations(t *testing.T) {
	s, db := peerWorkloadServer(t, "node-a")
	s.cfg.NotificationKey = []byte(strings.Repeat("x", 32))
	token := signedToken(t, "test-secret", []string{"admin"})
	call := func(method, path, body, key string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body.String())
		}
		return w
	}
	const body = `{"name":"Ops","provider":"webhook","config":{"url":"http://home-assistant.local/hook?secret=hidden","token":"private-token"}}`
	call("POST", "/notification-destinations", `{"name":"Oversized","provider":"webhook","config":{"token":"`+strings.Repeat("x", 33<<10)+`"}}`, "oversized-config", 413)
	first := call("POST", "/notification-destinations", body, "create-hook", 201)
	if err := openapi.ValidateJSONResponse("POST", "/api/v1/notification-destinations", 201, first.Body.Bytes()); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(first.Body.String(), "private-token") || strings.Contains(first.Body.String(), "hidden") {
		t.Fatal("destination response leaked credentials")
	}
	var d notify.Destination
	if err := json.Unmarshal(first.Body.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	again := call("POST", "/notification-destinations", body, "create-hook", 201)
	if first.Body.String() != again.Body.String() {
		t.Fatal("create was not idempotent")
	}
	call("PUT", "/notification-destinations/"+d.ID, `{"name":"Ops renamed","provider":"webhook","enabled":false}`, "disable-hook", 200)
	got, err := s.notificationStore().Get(t.Context(), d.ID)
	if err != nil || got.Config["token"] != "private-token" || got.Enabled {
		t.Fatal(got, err)
	}
	rows, err := db.Query(t.Context(), rqlite.Statement{SQL: `SELECT payload,response FROM operations LEFT JOIN idempotency_keys ON operations.id=idempotency_keys.operation_id`})
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(rows.Values)
	if strings.Contains(string(encoded), "private-token") || strings.Contains(string(encoded), "hidden") {
		t.Fatal("operation audit or idempotency record retained plaintext secrets")
	}
	listing := call("GET", "/notification-destinations", "", "", 200)
	if strings.Contains(listing.Body.String(), "config\"") {
		t.Fatal("listing returned credentials")
	}
	call("DELETE", "/notification-destinations/"+d.ID, "", "delete-hook", 204)
}
func TestBrowserPushSubscriptionAcceptsBrowserJSONAndUnsubscribes(t *testing.T) {
	s, _ := peerWorkloadServer(t, "node-a")
	s.cfg.NotificationKey = []byte(strings.Repeat("x", 32))
	token := signedToken(t, "test-secret", []string{"admin"})
	receiver, _ := ecdh.P256().GenerateKey(rand.Reader)
	subscription := map[string]any{"endpoint": "https://fcm.googleapis.com/fcm/send/example", "expirationTime": nil, "keys": map[string]string{"p256dh": base64.RawURLEncoding.EncodeToString(receiver.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}}
	body, _ := json.Marshal(map[string]any{"name": "Laptop", "subscription": subscription})
	call := func(method, path string, body []byte, want int) {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(string(body)))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", time.Now().Format("150405.000000000"))
		w := httptest.NewRecorder()
		s.Handler().ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d %s", method, path, w.Code, w.Body.String())
		}
		if method == "POST" && strings.Contains(w.Body.String(), "fcm.googleapis") {
			t.Fatal("subscription returned endpoint credentials")
		}
	}
	call("GET", "/notification-push/key", nil, 200)
	call("POST", "/notification-push/subscriptions", body, 201)
	call("POST", "/notification-push/subscriptions", body, 201)
	destinations, err := s.notificationStore().List(t.Context())
	if err != nil || len(destinations) != 1 {
		t.Fatal("duplicate subscription", destinations, err)
	}
	call("DELETE", "/notification-push/subscriptions", []byte(`{"endpoint":"https://fcm.googleapis.com/fcm/send/example"}`), 204)
	destinations, _ = s.notificationStore().List(t.Context())
	if len(destinations) != 0 {
		t.Fatal("subscription remained")
	}
}
