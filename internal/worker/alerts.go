package worker

import (
	"context"

	"github.com/floatlab/floatlab-core/pkg/compose"
	"github.com/floatlab/floatlab-core/pkg/rqlite"
	"github.com/google/uuid"
)

func SyncStackAlerts(ctx context.Context, db *rqlite.Client, stackID string, alerts []compose.LifecycleAlert) error {
	statements := []rqlite.Statement{{SQL: `UPDATE stack_alert_rules SET active=0 WHERE stack_id=?`, Params: []interface{}{stackID}}}
	for _, alert := range alerts {
		selector := alert.Service
		if alert.Mount != "" {
			selector = alert.Mount
		}
		statements = append(statements, rqlite.Statement{SQL: `INSERT INTO stack_alert_rules(id,stack_id,name,metric,selector,comparator,threshold,duration,severity,message,active) VALUES(?,?,?,?,?,?,?,?,?,?,1) ON CONFLICT(stack_id,name) DO UPDATE SET metric=excluded.metric,selector=excluded.selector,comparator=excluded.comparator,threshold=excluded.threshold,duration=excluded.duration,severity=excluded.severity,message=excluded.message,active=1`, Params: []interface{}{uuid.NewString(), stackID, alert.Name, alert.Metric, selector, alert.Comparator, alert.Threshold, alert.Duration, alert.Severity, alert.Message}})
	}
	return db.Execute(ctx, statements)
}
