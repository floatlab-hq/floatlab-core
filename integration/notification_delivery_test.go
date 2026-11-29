package integration_test

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

func runNotificationDelivery(t testT, c *apiClient) {
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(t.TempDir(), "notification-provider")
	run(t, root, []string{"CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64"}, "go", "build", "-o", fixture, "./integration/testdata/notification-provider")
	remote := fmt.Sprintf("/floatlab/system/updates/notification-provider-%d", time.Now().UnixNano())
	uploadUpgradeGuestFile(t, c.vm, fixture, remote)
	t.Cleanup(func() { guestCommand(c.vm, "rm -f "+hostShellQuote(remote)) })
	container, err := guestCommand(c.vm, `docker ps -q --filter label=com.docker.compose.project=floatlab-system --filter label=com.docker.compose.service=floatlab-control`)
	if err != nil {
		t.Fatal(container, err)
	}
	container = strings.TrimSpace(container)
	if container == "" || strings.ContainsAny(container, " \r\n") {
		t.Fatal("management fixture requires one container")
	}
	const inside = "/tmp/floatlab-notification-provider"
	// Fixture setup alone uses Docker. Every product action below uses authenticated HTTP.
	if out, err := guestCommand(c.vm, "set -e; docker cp "+hostShellQuote(remote)+" "+hostShellQuote(container+":"+inside)+"; docker exec -d "+hostShellQuote(container)+" "+inside); err != nil {
		t.Fatal(out, err)
	}
	t.Cleanup(func() {
		guestCommand(c.vm, "docker exec "+hostShellQuote(container)+" wget -qO- http://127.0.0.1:18181/shutdown; docker exec "+hostShellQuote(container)+" rm -f "+inside+"; rm -f "+hostShellQuote(remote))
	})
	waitFor(t, time.Minute, func() error {
		out, err := guestCommand(c.vm, "docker exec "+hostShellQuote(container)+" wget -qO- http://127.0.0.1:18181/health")
		if err != nil || strings.TrimSpace(out) != "ready" {
			return fmt.Errorf("provider fixture not ready: %s %v", out, err)
		}
		return nil
	})
	d := c.object("POST", "/api/v1/notification-destinations", map[string]any{"name": "Acceptance webhook", "provider": "webhook", "config": map[string]string{"url": "http://127.0.0.1:18181/notify"}}, 201)
	id := d["id"].(string)
	t.Cleanup(func() { c.expect("DELETE", "/api/v1/notification-destinations/"+id, nil, 204) })
	if _, exists := d["config"]; exists {
		t.Fatal("destination returned write-only configuration")
	}
	c.expect("GET", "/api/v1/notification-destinations", nil, 200)
	c.object("PUT", "/api/v1/notification-destinations/"+id, map[string]any{"name": "Acceptance webhook renamed", "provider": "webhook", "enabled": true}, 200)
	c.object("POST", "/api/v1/notification-destinations/"+id+"/test", nil, 200)
	notification := c.object("POST", "/api/v1/notifications", map[string]string{"title": "Delivery acceptance", "body": "Appliance-local HTTP provider", "severity": "info"}, 201)
	notificationID := notification["id"].(string)
	t.Cleanup(func() { c.expect("DELETE", "/api/v1/notifications/"+notificationID, nil, 204) })
	waitFor(t, 90*time.Second, func() error {
		deliveries := c.expect("GET", "/api/v1/notification-deliveries", nil, 200).([]any)
		for _, item := range deliveries {
			delivery := item.(map[string]any)
			if delivery["notification_id"] == notificationID && delivery["destination_id"] == id && delivery["state"] == "sent" {
				return nil
			}
		}
		return fmt.Errorf("notification delivery not complete")
	})
	out, err := guestCommand(c.vm, "docker exec "+hostShellQuote(container)+" wget -qO- http://127.0.0.1:18181/requests")
	if err != nil {
		t.Fatal(out, err)
	}
	var captured []map[string]any
	if json.Unmarshal([]byte(out), &captured) != nil {
		t.Fatal("provider capture invalid", out)
	}
	found := false
	for _, record := range captured {
		found = found || record["id"] == notificationID
	}
	if !found {
		t.Fatal("provider did not receive the persisted notification", captured)
	}
	public := c.object("GET", "/api/v1/notification-push/key", nil, 200)
	if public["public_key"] == "" {
		t.Fatal("missing public VAPID key")
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "https://push.invalid/floatlab-acceptance"
	push := c.object("POST", "/api/v1/notification-push/subscriptions", map[string]any{"name": "Acceptance browser", "subscription": map[string]any{"endpoint": endpoint, "expirationTime": nil, "keys": map[string]string{"p256dh": base64.RawURLEncoding.EncodeToString(key.PublicKey().Bytes()), "auth": base64.RawURLEncoding.EncodeToString(make([]byte, 16))}}}, 201)
	pushActive := true
	t.Cleanup(func() {
		if pushActive {
			c.expect("DELETE", "/api/v1/notification-push/subscriptions", map[string]string{"endpoint": endpoint}, 204)
		}
	})
	// No real push service is contacted. Disable before creating any further events.
	c.object("PUT", "/api/v1/notification-destinations/"+push["id"].(string), map[string]any{"name": "Acceptance browser", "provider": "web_push", "enabled": false}, 200)
	c.expect("DELETE", "/api/v1/notification-push/subscriptions", map[string]string{"endpoint": endpoint}, 204)
	pushActive = false
}
