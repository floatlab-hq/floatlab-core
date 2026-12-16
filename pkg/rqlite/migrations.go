package rqlite

import "context"

// Migrate ensures all required tables exist.
// Safe to call on every startup (uses CREATE TABLE IF NOT EXISTS).
func Migrate(ctx context.Context, c *Client) error {
	stmts := []Statement{
		{SQL: `CREATE TABLE IF NOT EXISTS overlay_lab (singleton INTEGER PRIMARY KEY CHECK(singleton=1), prefix TEXT NOT NULL UNIQUE)`},
		{SQL: `CREATE TABLE IF NOT EXISTS overlay_allocations (prefix TEXT PRIMARY KEY, issued_to TEXT NOT NULL, stack_id TEXT UNIQUE, ready_node TEXT NOT NULL DEFAULT '', generation INTEGER NOT NULL DEFAULT 0)`},
		{SQL: `CREATE TABLE IF NOT EXISTS overlay_cache (singleton INTEGER PRIMARY KEY CHECK(singleton=1), snapshot TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS lab_dns (
			id INTEGER PRIMARY KEY CHECK(id=1), revision TEXT NOT NULL,
			provider TEXT NOT NULL, domain TEXT NOT NULL, hostname TEXT NOT NULL,
			node_id TEXT NOT NULL, token TEXT NOT NULL, published_at INTEGER NOT NULL DEFAULT 0,
			verified_day TEXT NOT NULL DEFAULT '', checked_at INTEGER NOT NULL DEFAULT 0,
			message TEXT NOT NULL DEFAULT '', tls_ready INTEGER NOT NULL DEFAULT 0
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_checks (id TEXT PRIMARY KEY, producer TEXT NOT NULL, state_json TEXT NOT NULL DEFAULT '{}', version INTEGER NOT NULL DEFAULT 0)`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_observations (id TEXT PRIMARY KEY, check_id TEXT NOT NULL, recorded_at TEXT NOT NULL, result_json TEXT NOT NULL)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_monitoring_observations_check ON monitoring_observations(check_id,recorded_at)`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_executions (id TEXT PRIMARY KEY, state TEXT NOT NULL, active INTEGER NOT NULL, record_json TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_recovery_points (stack_id TEXT NOT NULL, dataset TEXT NOT NULL, source_id TEXT NOT NULL, destination_id TEXT NOT NULL, generation INTEGER NOT NULL, snapshot TEXT NOT NULL, guid TEXT NOT NULL, snapshot_time INTEGER NOT NULL, PRIMARY KEY(stack_id,dataset,source_id,destination_id,generation))`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_attempts (id TEXT PRIMARY KEY, execution_id TEXT NOT NULL, record_json TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_deliveries (id TEXT PRIMARY KEY, notification_id TEXT NOT NULL, state TEXT NOT NULL, record_json TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS monitoring_interventions (id TEXT PRIMARY KEY, incident_id TEXT NOT NULL, state TEXT NOT NULL, record_json TEXT NOT NULL)`},
		{SQL: `CREATE TABLE IF NOT EXISTS users (
			username      TEXT PRIMARY KEY,
			password_hash TEXT NOT NULL,
			roles         TEXT NOT NULL DEFAULT '["admin"]',
			created_at    DATETIME NOT NULL,
			updated_at    DATETIME NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS user_credentials (
            username TEXT PRIMARY KEY,
            totp_secret TEXT NOT NULL DEFAULT '',
            last_totp_step INTEGER NOT NULL DEFAULT -1
        )`},
		{SQL: `CREATE TABLE IF NOT EXISTS user_recovery_codes (
            username TEXT NOT NULL,
            code_hash TEXT NOT NULL,
            PRIMARY KEY(username, code_hash)
        )`},
		{SQL: `CREATE TABLE IF NOT EXISTS tasks (
			id          TEXT PRIMARY KEY,
			type        TEXT NOT NULL,
			stack_id    TEXT,
			payload     TEXT NOT NULL,
			state       TEXT NOT NULL DEFAULT 'pending',
			attempts    INTEGER NOT NULL DEFAULT 0,
			created_at  DATETIME NOT NULL,
			updated_at  DATETIME NOT NULL,
			started_at  DATETIME,
			locked_by   TEXT,
			error       TEXT
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS alerts (
			id             TEXT PRIMARY KEY,
			rule_id        TEXT NOT NULL,
			stack_id       TEXT,
			node_id        TEXT,
			severity       TEXT NOT NULL,
			kind           TEXT NOT NULL,
			state          TEXT NOT NULL DEFAULT 'active',
			message        TEXT NOT NULL,
			silenced_until DATETIME,
			resolved_at    DATETIME,
			created_at     DATETIME NOT NULL,
			labels         TEXT NOT NULL DEFAULT '{}',
			updated_at     TEXT,
			resolution_reason TEXT
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS ip_reservations (
			id           TEXT PRIMARY KEY,
			stack_id     TEXT NOT NULL,
			service      TEXT NOT NULL,
			address      TEXT NOT NULL UNIQUE,
			prefix_pool  TEXT NOT NULL,
			allocated_at DATETIME NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS notifications (
			id          TEXT PRIMARY KEY,
			alert_id    TEXT,
			stack_id    TEXT,
			node_id     TEXT,
			kind        TEXT NOT NULL,
			severity    TEXT NOT NULL,
			title       TEXT NOT NULL,
			body        TEXT NOT NULL,
			state       TEXT NOT NULL DEFAULT 'unread',
			created_at  DATETIME NOT NULL,
			resolved_at DATETIME,
			silenced_until DATETIME
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS operations (
			id          TEXT PRIMARY KEY,
			stack_id    TEXT,
			action      TEXT NOT NULL,
			actor       TEXT NOT NULL,
			state       TEXT NOT NULL DEFAULT 'pending',
			checkpoint  TEXT NOT NULL DEFAULT 'accepted',
			payload     TEXT NOT NULL DEFAULT '{}',
			error       TEXT,
			created_at  DATETIME NOT NULL,
			updated_at  DATETIME NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS idempotency_keys (
			actor        TEXT NOT NULL,
			key          TEXT NOT NULL,
			method       TEXT NOT NULL,
			path         TEXT NOT NULL,
			request_hash TEXT NOT NULL,
			operation_id TEXT NOT NULL,
			status       INTEGER NOT NULL DEFAULT 0,
			response     TEXT,
			created_at   DATETIME NOT NULL,
			PRIMARY KEY (actor, key)
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS stack_runtime (
			stack_id       TEXT PRIMARY KEY,
			stack_ip       TEXT,
			network_pool   TEXT,
			active_node_id TEXT,
			deleted_at     DATETIME,
			updated_at     DATETIME NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS network_pools (
			id         TEXT PRIMARY KEY,
			name       TEXT NOT NULL UNIQUE,
			cidr       TEXT NOT NULL,
			start_ip   TEXT NOT NULL,
			end_ip     TEXT NOT NULL,
			is_default INTEGER NOT NULL DEFAULT 0 CHECK(is_default IN (0,1)),
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS network_pool_nodes (pool_id TEXT NOT NULL, node_id TEXT NOT NULL, PRIMARY KEY(pool_id,node_id))`},
		{SQL: `CREATE TABLE IF NOT EXISTS network_pool_scope (pool_id TEXT PRIMARY KEY, resolved INTEGER NOT NULL DEFAULT 0)`},
		{SQL: `CREATE UNIQUE INDEX IF NOT EXISTS idx_network_pools_default ON network_pools(is_default) WHERE is_default=1`},
		{SQL: `CREATE TABLE IF NOT EXISTS network_allocations (
			id         TEXT PRIMARY KEY,
			pool_id    TEXT NOT NULL,
			stack_id   TEXT NOT NULL UNIQUE,
			address    TEXT NOT NULL,
			state      TEXT NOT NULL CHECK(state IN ('pending','active')),
			created_at DATETIME NOT NULL,
			updated_at DATETIME NOT NULL,
			UNIQUE(pool_id,address)
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS lifecycle_events (
			id            TEXT PRIMARY KEY,
			occurred_at   DATETIME NOT NULL,
			stack_id      TEXT,
			type          TEXT NOT NULL,
			outcome       TEXT NOT NULL,
			actor         TEXT NOT NULL,
			operation_id  TEXT,
			containers    TEXT NOT NULL DEFAULT '[]',
			details       TEXT NOT NULL DEFAULT '{}',
			error         TEXT
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS stack_alert_rules (
			id          TEXT PRIMARY KEY,
			stack_id    TEXT NOT NULL,
			name        TEXT NOT NULL,
			metric      TEXT NOT NULL,
			selector    TEXT,
			comparator  TEXT NOT NULL,
			threshold   REAL NOT NULL,
			duration    TEXT NOT NULL,
			severity    TEXT NOT NULL,
			message     TEXT NOT NULL,
			active      INTEGER NOT NULL DEFAULT 1,
			UNIQUE(stack_id,name)
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS alert_status (
			rule_id       TEXT PRIMARY KEY,
			state         TEXT NOT NULL CHECK(state IN ('pending','firing','resolved')),
			observed      REAL,
			observed_at   DATETIME NOT NULL,
			updated_at    DATETIME NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS stack_snapshots (
			id            TEXT PRIMARY KEY,
			stack_id      TEXT NOT NULL,
			operation_id  TEXT,
			zfs_name      TEXT NOT NULL,
			kind          TEXT NOT NULL,
			created_at    DATETIME NOT NULL,
			UNIQUE(stack_id,zfs_name)
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS recovery_points (
			id             TEXT PRIMARY KEY,
			stack_id       TEXT NOT NULL,
			snapshot_id    TEXT NOT NULL,
			dataset_path   TEXT NOT NULL,
			compose_yaml   TEXT NOT NULL,
			created_at     DATETIME NOT NULL,
			deleted_at     DATETIME
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS scheduler_state (
			stack_id    TEXT NOT NULL,
			tier        TEXT NOT NULL,
			last_run_at DATETIME,
			PRIMARY KEY(stack_id,tier)
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS failed_workload_upgrades (
			stack_id TEXT NOT NULL,
			candidate TEXT NOT NULL,
			PRIMARY KEY(stack_id,candidate)
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS workload_upgrade_settings (
			id INTEGER PRIMARY KEY CHECK(id=1),
			window TEXT NOT NULL
		)`},
		{SQL: `CREATE TABLE IF NOT EXISTS dns_outbox (
			id          TEXT PRIMARY KEY,
			stack_id    TEXT NOT NULL,
			type        TEXT NOT NULL,
			payload     TEXT NOT NULL,
			created_at  DATETIME NOT NULL,
			acknowledged_at DATETIME
		)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_tasks_state ON tasks(state)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_alerts_state ON alerts(state)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_notifications_state ON notifications(state)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_operations_state ON operations(state)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_operations_stack ON operations(stack_id, created_at)`},
		{SQL: `CREATE UNIQUE INDEX IF NOT EXISTS idx_operations_active_stack ON operations(stack_id) WHERE stack_id IS NOT NULL AND stack_id != '' AND state IN ('pending','running')`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_events_stack_cursor ON lifecycle_events(stack_id, occurred_at, id)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_events_cleanup ON lifecycle_events(occurred_at)`},
		{SQL: `CREATE INDEX IF NOT EXISTS idx_snapshots_stack ON stack_snapshots(stack_id, created_at)`},
		{SQL: `CREATE UNIQUE INDEX IF NOT EXISTS idx_recovery_stack_snapshot ON recovery_points(stack_id,snapshot_id)`},
	}
	if err := c.Execute(ctx, stmts); err != nil {
		return err
	}
	return AddColumns(ctx, c, "tasks", []string{"started_at DATETIME"})
}
