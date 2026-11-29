package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/floatlab/floatlab-core/pkg/rqlite"
)

// DeliverPending reconciles every persisted producer, including transactional alert inserts.
// Delivery is at least once: receivers should deduplicate Idempotency-Key / notification ID.
func (s Store) DeliverPending(ctx context.Context, now time.Time, sender Sender) error {
	stamp := now.UTC().Format(time.RFC3339Nano)
	if err := s.DB.Execute(ctx, []rqlite.Statement{{SQL: `INSERT OR IGNORE INTO notification_deliveries(notification_id,destination_id,next_attempt_at)
 SELECT n.id,d.id,? FROM notifications n CROSS JOIN notification_destinations d
 WHERE d.enabled=1 AND julianday(n.created_at)>=julianday(d.created_at)
 AND (n.state!='silenced' OR julianday(n.silenced_until)<=julianday(?))
 AND NOT EXISTS(SELECT 1 FROM notification_deliveries q WHERE q.notification_id=n.id AND q.destination_id=d.id)
 ORDER BY n.created_at LIMIT 100`, Params: []any{stamp, stamp}}}); err != nil {
		return err
	}
	rows, err := s.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT q.notification_id,q.destination_id,q.attempts FROM notification_deliveries q JOIN notification_destinations d ON d.id=q.destination_id JOIN notifications n ON n.id=q.notification_id
 WHERE d.enabled=1 AND q.state IN ('pending','sending') AND julianday(q.next_attempt_at)<=julianday(?)
 AND (n.state!='silenced' OR julianday(n.silenced_until)<=julianday(?)) ORDER BY q.next_attempt_at LIMIT 20`, Params: []any{stamp, stamp}})
	if err != nil {
		return err
	}
	for _, row := range rows.Values {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		notificationID, destinationID := fmt.Sprint(row[0]), fmt.Sprint(row[1])
		attempts := int(row[2].(float64))
		lease := now.Add(2 * time.Minute).UTC().Format(time.RFC3339Nano)
		claimed, err := s.DB.Request(ctx, rqlite.Statement{SQL: `UPDATE notification_deliveries SET state='sending',attempts=attempts+1,next_attempt_at=? WHERE notification_id=? AND destination_id=? AND attempts=? AND state IN ('pending','sending') AND julianday(next_attempt_at)<=julianday(?)`, Params: []any{lease, notificationID, destinationID, attempts, stamp}})
		if err != nil {
			return err
		}
		if claimed.RowsAffected != 1 {
			continue
		}
		destination, deliveryErr := s.Get(ctx, destinationID)
		if deliveryErr == nil {
			n, err := s.notification(ctx, notificationID)
			deliveryErr = err
			if err == nil {
				providerSender := sender
				if destination.Provider == "web_push" {
					providerSender.VAPIDPrivate, providerSender.VAPIDPublic, deliveryErr = s.PushKeys(ctx)
				}
				if deliveryErr == nil {
					attemptCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
					deliveryErr = providerSender.Send(attemptCtx, destination, n)
					cancel()
				}
			}
		}
		state, lastError, sent, next := "sent", "", any(stamp), lease
		var requestErr *DeliveryError
		if deliveryErr != nil {
			state, lastError, sent = "failed", "notification configuration unavailable", nil
			if errors.As(deliveryErr, &requestErr) {
				lastError = requestErr.Error()
				if requestErr.Retryable() && attempts < 7 {
					state = "pending"
					delay := 30 * time.Second * time.Duration(1<<attempts)
					if requestErr.RetryAfter > delay {
						delay = requestErr.RetryAfter
					}
					next = now.Add(delay).UTC().Format(time.RFC3339Nano)
				}
				if destination.Provider == "web_push" && (requestErr.Status == 404 || requestErr.Status == 410) {
					if err = s.DB.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE notification_destinations SET enabled=0 WHERE id=?`, Params: []any{destinationID}}}); err != nil {
						return err
					}
				}
			}
		}
		if err = s.DB.Execute(ctx, []rqlite.Statement{{SQL: `UPDATE notification_deliveries SET state=?,last_error=?,sent_at=?,next_attempt_at=? WHERE notification_id=? AND destination_id=? AND state='sending' AND attempts=?`, Params: []any{state, lastError, sent, next, notificationID, destinationID, attempts + 1}}}); err != nil {
			return err
		}
	}
	return nil
}
func (s Store) notification(ctx context.Context, id string) (Notification, error) {
	rows, err := s.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT id,COALESCE(alert_id,''),COALESCE(stack_id,''),COALESCE(node_id,''),kind,severity,title,body,state,created_at FROM notifications WHERE id=?`, Params: []any{id}})
	if err != nil {
		return Notification{}, err
	}
	if len(rows.Values) != 1 {
		return Notification{}, errors.New("notification no longer exists")
	}
	r := rows.Values[0]
	created, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(r[9]))
	return Notification{ID: fmt.Sprint(r[0]), AlertID: fmt.Sprint(r[1]), StackID: fmt.Sprint(r[2]), NodeID: fmt.Sprint(r[3]), Kind: fmt.Sprint(r[4]), Severity: fmt.Sprint(r[5]), Title: fmt.Sprint(r[6]), Body: fmt.Sprint(r[7]), State: fmt.Sprint(r[8]), CreatedAt: created}, nil
}
