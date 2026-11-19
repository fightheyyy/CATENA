package control

import (
	"context"
	"database/sql/driver"
	"time"

	"github.com/jackc/pgx/v5/stdlib"
)

// Notifications wake durable-state reconciliation. Periodic scans recover missed notifications.
func (s *HTTPServer) workflowEvents(ctx context.Context) {
	store, ok := s.store.(*PostgresStore)
	if !ok {
		<-ctx.Done()
		return
	}
	for ctx.Err() == nil {
		conn, err := store.db.Conn(ctx)
		if err != nil {
			if !waitScheduler(ctx, time.Second, nil) {
				return
			}
			continue
		}
		_, err = conn.ExecContext(ctx, "LISTEN openflywheel_workflow")
		if err == nil {
			err = conn.Raw(func(raw any) error {
				pg := raw.(*stdlib.Conn).Conn()
				for ctx.Err() == nil {
					s.jobs.notify()
					s.advanceFlywheels(ctx)
					wait, cancel := context.WithTimeout(ctx, 5*time.Second)
					_, listenErr := pg.WaitForNotification(wait)
					cancel()
					if listenErr != nil && ctx.Err() != nil {
						return driver.ErrBadConn
					}
					if pg.IsClosed() {
						return driver.ErrBadConn
					}
				}
				return driver.ErrBadConn
			})
		}
		conn.Close()
		if err != nil && !waitScheduler(ctx, time.Second, nil) {
			return
		}
	}
}
