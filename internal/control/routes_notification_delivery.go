package control

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/floatlab/floatlab-core/pkg/notify"
	"github.com/go-chi/chi/v5"
)

const privateNotificationPayloadKey contextKey = "private-notification-payload"

func registerNotificationDeliveryRoutes(r chi.Router, s *Server) {
	r.Group(func(r chi.Router) {
		r.Use(s.requireAdminJWT)
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), privateNotificationPayloadKey, true)))
			})
		})
		r.Use(s.idempotency)
		r.Get("/notification-destinations", s.handleNotificationDestinations)
		r.Post("/notification-destinations", s.handleNotificationDestinations)
		r.Put("/notification-destinations/{id}", s.handleNotificationDestinations)
		r.Delete("/notification-destinations/{id}", s.handleNotificationDestinations)
		r.Post("/notification-destinations/{id}/test", s.handleTestNotificationDestination)
		r.Get("/notification-deliveries", s.handleNotificationDeliveries)
		r.Get("/notification-push/key", s.handleNotificationPushKey)
		r.Post("/notification-push/subscriptions", s.handleNotificationPushSubscription)
		r.Delete("/notification-push/subscriptions", s.handleNotificationPushSubscription)
	})
}
func (s *Server) notificationStore() notify.Store {
	if len(s.cfg.NotificationKey) == 32 {
		return notify.Store{DB: s.db, Key: append([]byte(nil), s.cfg.NotificationKey...)}
	}
	return notify.Store{DB: s.db, Key: s.credentialKey()}
}
func notificationBody(w http.ResponseWriter, r *http.Request, value any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeError(w, 400, "invalid notification configuration JSON")
		return false
	}
	return true
}
func (s *Server) handleNotificationDestinations(w http.ResponseWriter, r *http.Request) {
	store := s.notificationStore()
	id := chi.URLParam(r, "id")
	if r.Method == http.MethodGet {
		destinations, err := store.List(r.Context())
		if err != nil {
			writeError(w, 503, "notification destinations unavailable")
			return
		}
		writeJSON(w, 200, destinations)
		return
	}
	if len(store.Key) != 32 {
		writeError(w, 503, "notification credential encryption is not configured")
		return
	}
	var d notify.Destination
	if id != "" {
		var err error
		d, err = store.Get(r.Context(), id)
		if err != nil {
			writeError(w, 404, "notification destination not found or credentials unavailable")
			return
		}
	}
	if r.Method == http.MethodDelete {
		if err := store.Delete(r.Context(), id); err != nil {
			writeError(w, 503, "notification destination deletion failed")
			return
		}
		w.WriteHeader(204)
		return
	}
	var input struct {
		Name     string            `json:"name"`
		Provider string            `json:"provider"`
		Enabled  *bool             `json:"enabled"`
		Config   map[string]string `json:"config"`
	}
	if !notificationBody(w, r, &input) {
		return
	}
	if id == "" {
		d.Enabled = true
	}
	if input.Name != "" {
		d.Name = input.Name
	}
	if input.Provider != "" {
		d.Provider = input.Provider
	}
	if input.Enabled != nil {
		d.Enabled = *input.Enabled
	}
	d.Config = input.Config
	// Subscriptions must pass the separate browser endpoint and its key validation.
	if d.Provider == "web_push" && (id == "" || input.Config != nil) {
		writeError(w, 400, "use browser push subscription registration")
		return
	}
	saved, err := store.Save(r.Context(), d)
	if err != nil {
		writeError(w, 400, err.Error())
		return
	}
	status := 200
	if id == "" {
		status = 201
	}
	writeJSON(w, status, saved)
}
func (s *Server) handleTestNotificationDestination(w http.ResponseWriter, r *http.Request) {
	store := s.notificationStore()
	d, err := store.Get(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeError(w, 404, "notification destination not found or credentials unavailable")
		return
	}
	sender := notify.Sender{}
	if d.Provider == "web_push" {
		sender.VAPIDPrivate, sender.VAPIDPublic, err = store.PushKeys(r.Context())
		if err != nil {
			writeError(w, 503, "browser push keys unavailable")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	err = sender.Send(ctx, d, notify.Notification{ID: "test-" + time.Now().UTC().Format("20060102150405.000000000"), NodeID: s.cfg.LocalNodeID, Kind: "test", Severity: "info", Title: "FloatLab test notification", Body: "Notification delivery is working.", State: "unread", CreatedAt: time.Now().UTC()})
	if err != nil {
		writeError(w, 502, "test notification failed; check destination credentials and connectivity")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "sent"})
}
func (s *Server) handleNotificationDeliveries(w http.ResponseWriter, r *http.Request) {
	s.writeObjects(w, r, `SELECT q.notification_id,q.destination_id,d.name AS destination_name,q.state,q.attempts,q.next_attempt_at,q.last_error,q.sent_at FROM notification_deliveries q JOIN notification_destinations d ON d.id=q.destination_id ORDER BY q.next_attempt_at DESC LIMIT 100`)
}
func (s *Server) handleNotificationPushKey(w http.ResponseWriter, r *http.Request) {
	_, public, err := s.notificationStore().PushKeys(r.Context())
	if err != nil {
		writeError(w, 503, "browser push keys unavailable")
		return
	}
	writeJSON(w, 200, map[string]string{"public_key": public})
}
func (s *Server) handleNotificationPushSubscription(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name         string `json:"name"`
		Subscription struct {
			webpush.Subscription
			ExpirationTime *float64 `json:"expirationTime"`
		} `json:"subscription"`
		Endpoint string `json:"endpoint"`
	}
	if !notificationBody(w, r, &input) {
		return
	}
	endpoint := input.Subscription.Endpoint
	if r.Method == http.MethodDelete {
		endpoint = input.Endpoint
	}
	if endpoint == "" {
		writeError(w, 400, "push endpoint is required")
		return
	}
	store := s.notificationStore()
	destinations, err := store.List(r.Context())
	if err != nil {
		writeError(w, 503, "notification destinations unavailable")
		return
	}
	existing := ""
	for _, candidate := range destinations {
		if candidate.Provider != "web_push" {
			continue
		}
		d, err := store.Get(r.Context(), candidate.ID)
		if err != nil {
			writeError(w, 503, "browser subscription credentials unavailable")
			return
		}
		if d.Config["url"] == endpoint {
			existing = d.ID
			break
		}
	}
	if r.Method == http.MethodDelete {
		if existing == "" {
			writeError(w, 404, "browser subscription not found")
			return
		}
		if err := store.Delete(r.Context(), existing); err != nil {
			writeError(w, 503, "browser subscription deletion failed")
			return
		}
		w.WriteHeader(204)
		return
	}
	if strings.TrimSpace(input.Name) == "" {
		input.Name = "Web browser"
	}
	d := notify.Destination{ID: existing, Name: input.Name, Provider: "web_push", Enabled: true, Config: map[string]string{"url": endpoint, "auth": input.Subscription.Keys.Auth, "p256dh": input.Subscription.Keys.P256dh}}
	if err := notify.ValidateDestination(d); err != nil {
		writeError(w, 400, err.Error())
		return
	}
	if _, _, err = store.PushKeys(r.Context()); err != nil {
		writeError(w, 503, "browser push keys unavailable")
		return
	}
	saved, err := store.Save(r.Context(), d)
	if err != nil {
		writeError(w, 503, "browser subscription persistence failed")
		return
	}
	writeJSON(w, 201, saved)
}

func (s *Server) runNotificationDelivery(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if len(s.notificationStore().Key) == 32 {
			if err := s.notificationStore().DeliverPending(ctx, time.Now(), notify.Sender{}); err != nil && !errors.Is(err, context.Canceled) {
				s.log.Warn("notification delivery reconciliation failed")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
