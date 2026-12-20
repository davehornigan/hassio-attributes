package mqtt

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
)

// advisoryLockKey identifies the "I am the MQTT publisher" lock. Any constant
// works as long as nothing else in this database picks the same one.
const advisoryLockKey int64 = 0x6861747472 // "hattr"

const (
	leaderRetryInterval = 10 * time.Second
	leaderPingInterval  = 5 * time.Second
)

// RunAsLeader keeps exactly one instance publishing, however many replicas are
// running.
//
// Leadership is a session-scoped advisory lock: whoever holds it runs the
// publisher, and the rest wait. If the holder dies the connection drops, the
// lock goes with it, and the next replica takes over — no coordination service
// and no single-replica requirement in the deployment.
//
// This matters because of the last will: with several instances connected, one
// of them exiting would mark every entity unavailable while the others are
// still alive, and a command from Home Assistant would be written as many
// times as there are replicas.
func RunAsLeader(ctx context.Context, dsn string, log *logrus.Entry, run func(context.Context) error) error {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return fmt.Errorf("open leader connection: %w", err)
	}
	defer db.Close()
	// The lock lives on one session, so the pool must not hand it around.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)

	for {
		if ctx.Err() != nil {
			return nil
		}
		held, conn, err := acquire(ctx, db)
		if err != nil {
			log.WithError(err).Warn("mqtt: leader election failed, retrying")
		}
		if !held {
			if err := sleep(ctx, leaderRetryInterval); err != nil {
				return nil
			}
			continue
		}

		log.Info("mqtt: elected as publisher")
		if err := serve(ctx, conn, log, run); err != nil {
			log.WithError(err).Warn("mqtt: publisher stopped")
		}
		release(conn, log)

		if err := sleep(ctx, leaderRetryInterval); err != nil {
			return nil
		}
	}
}

func acquire(ctx context.Context, db *sql.DB) (bool, *sql.Conn, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return false, nil, err
	}
	var locked bool
	if err := conn.QueryRowContext(ctx,
		"SELECT pg_try_advisory_lock($1)", advisoryLockKey).Scan(&locked); err != nil {
		_ = conn.Close()
		return false, nil, err
	}
	if !locked {
		_ = conn.Close()
		return false, nil, nil
	}
	return true, conn, nil
}

// serve runs the publisher until the context ends or the lock connection dies.
// Losing the connection means the lock is gone on the server side even though
// this process has not noticed, so publishing has to stop immediately.
func serve(ctx context.Context, conn *sql.Conn, log *logrus.Entry, run func(context.Context) error) error {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	go func() {
		ticker := time.NewTicker(leaderPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-ticker.C:
				if err := conn.PingContext(runCtx); err != nil {
					log.WithError(err).Warn("mqtt: lost the leader lock, stepping down")
					cancel()
					return
				}
			}
		}
	}()

	return run(runCtx)
}

func release(conn *sql.Conn, log *logrus.Entry) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := conn.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", advisoryLockKey); err != nil {
		log.WithError(err).Debug("mqtt: advisory unlock failed, closing the connection instead")
	}
	_ = conn.Close()
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
