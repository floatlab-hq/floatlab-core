package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	webpush "github.com/SherClockHolmes/webpush-go"
	"github.com/floatlab/floatlab-core/internal/credentials"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/google/uuid"
)

// Destination credentials, including webhook URLs, are encrypted and write-only.
type Destination struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Provider   string            `json:"provider"`
	Enabled    bool              `json:"enabled"`
	Config     map[string]string `json:"config,omitempty"`
	Configured bool              `json:"configured"`
	CreatedAt  string            `json:"created_at"`
	UpdatedAt  string            `json:"updated_at"`
}

type Store struct {
	DB  *rqlite.Client
	Key []byte
}

func Migrate(ctx context.Context, db *rqlite.Client) error {
	return db.Execute(ctx, []rqlite.Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS notification_destinations(id TEXT PRIMARY KEY,name TEXT NOT NULL,provider TEXT NOT NULL,enabled INTEGER NOT NULL,config_cipher TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS notification_deliveries(notification_id TEXT NOT NULL,destination_id TEXT NOT NULL,state TEXT NOT NULL DEFAULT 'pending',attempts INTEGER NOT NULL DEFAULT 0,next_attempt_at TEXT NOT NULL,last_error TEXT NOT NULL DEFAULT '',sent_at TEXT,PRIMARY KEY(notification_id,destination_id))`},
		{SQL: `CREATE INDEX IF NOT EXISTS notification_deliveries_due ON notification_deliveries(state,next_attempt_at)`},
		{SQL: `CREATE TABLE IF NOT EXISTS notification_push_keys(id INTEGER PRIMARY KEY CHECK(id=1),public_key TEXT NOT NULL,config_cipher TEXT NOT NULL)`},
	})
}

func (s Store) encrypt(value any) (string, error) {
	if len(s.Key) != 32 {
		return "", errors.New("notification credential encryption is not configured")
	}
	data, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return credentials.Encrypt(s.Key, string(data))
}
func (s Store) decrypt(value string, target any) error {
	plain, err := credentials.Decrypt(s.Key, value)
	if err != nil {
		return errors.New("notification credentials cannot be decrypted")
	}
	return json.Unmarshal([]byte(plain), target)
}
func (s Store) List(ctx context.Context) ([]Destination, error) {
	rows, err := s.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT id,name,provider,enabled,created_at,updated_at FROM notification_destinations ORDER BY created_at,id`})
	if err != nil {
		return nil, err
	}
	result := make([]Destination, 0, len(rows.Values))
	for _, r := range rows.Values {
		result = append(result, Destination{ID: fmt.Sprint(r[0]), Name: fmt.Sprint(r[1]), Provider: fmt.Sprint(r[2]), Enabled: fmt.Sprint(r[3]) == "1", Configured: true, CreatedAt: fmt.Sprint(r[4]), UpdatedAt: fmt.Sprint(r[5])})
	}
	return result, nil
}
func (s Store) Get(ctx context.Context, id string) (Destination, error) {
	rows, err := s.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT id,name,provider,enabled,config_cipher,created_at,updated_at FROM notification_destinations WHERE id=?`, Params: []any{id}})
	if err != nil {
		return Destination{}, err
	}
	if len(rows.Values) != 1 {
		return Destination{}, errors.New("notification destination not found")
	}
	r := rows.Values[0]
	d := Destination{ID: fmt.Sprint(r[0]), Name: fmt.Sprint(r[1]), Provider: fmt.Sprint(r[2]), Enabled: fmt.Sprint(r[3]) == "1", Configured: true, CreatedAt: fmt.Sprint(r[5]), UpdatedAt: fmt.Sprint(r[6])}
	if err = s.decrypt(fmt.Sprint(r[4]), &d.Config); err != nil {
		return Destination{}, err
	}
	return d, nil
}
func (s Store) Save(ctx context.Context, d Destination) (Destination, error) {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if d.ID == "" {
		d.ID = uuid.NewString()
		d.CreatedAt = now
	} else {
		old, err := s.Get(ctx, d.ID)
		if err != nil {
			return d, err
		}
		d.CreatedAt = old.CreatedAt
		if d.Config == nil {
			if d.Provider != old.Provider {
				return d, errors.New("a provider change requires configuration")
			}
			d.Config = old.Config
		}
	}
	if err := ValidateDestination(d); err != nil {
		return d, err
	}
	cipher, err := s.encrypt(d.Config)
	if err != nil {
		return d, err
	}
	d.UpdatedAt = now
	err = s.DB.Execute(ctx, []rqlite.Statement{{SQL: `INSERT INTO notification_destinations(id,name,provider,enabled,config_cipher,created_at,updated_at) VALUES(?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET name=excluded.name,provider=excluded.provider,enabled=excluded.enabled,config_cipher=excluded.config_cipher,updated_at=excluded.updated_at`, Params: []any{d.ID, d.Name, d.Provider, d.Enabled, cipher, d.CreatedAt, now}}})
	d.Config = nil
	d.Configured = true
	return d, err
}
func (s Store) Delete(ctx context.Context, id string) error {
	return s.DB.Execute(ctx, []rqlite.Statement{{SQL: `DELETE FROM notification_deliveries WHERE destination_id=?`, Params: []any{id}}, {SQL: `DELETE FROM notification_destinations WHERE id=?`, Params: []any{id}}})
}
func (s Store) PushKeys(ctx context.Context) (private, public string, err error) {
	rows, err := s.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT public_key,config_cipher FROM notification_push_keys WHERE id=1`})
	if err != nil {
		return "", "", err
	}
	if len(rows.Values) == 0 {
		private, public, err = webpush.GenerateVAPIDKeys()
		if err != nil {
			return "", "", err
		}
		cipher, e := s.encrypt(private)
		if e != nil {
			return "", "", e
		}
		if e = s.DB.Execute(ctx, []rqlite.Statement{{SQL: `INSERT OR IGNORE INTO notification_push_keys(id,public_key,config_cipher) VALUES(1,?,?)`, Params: []any{public, cipher}}}); e != nil {
			return "", "", e
		}
		rows, err = s.DB.QueryStrong(ctx, rqlite.Statement{SQL: `SELECT public_key,config_cipher FROM notification_push_keys WHERE id=1`})
		if err != nil {
			return "", "", err
		}
	}
	if len(rows.Values) != 1 {
		return "", "", errors.New("notification push keys unavailable")
	}
	public = fmt.Sprint(rows.Values[0][0])
	err = s.decrypt(fmt.Sprint(rows.Values[0][1]), &private)
	return
}
