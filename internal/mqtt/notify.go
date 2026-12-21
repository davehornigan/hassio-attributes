package mqtt

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/lib/pq"
	"github.com/sirupsen/logrus"
)

// notifyChannel carries attribute changes from whichever replica handled the
// mutation to the one holding the publisher lock.
//
// Without this, a GraphQL write that landed on a non-leader replica would not
// reach MQTT until the next full reconcile.
const notifyChannel = "hassio_attributes_changed"

type changeEvent struct {
	ID            uuid.UUID `json:"id"`
	UserID        string    `json:"user_id"`
	AttributeName string    `json:"attribute_name"`
	Deleted       bool      `json:"deleted,omitempty"`
	// AttributeID is set when the description changed rather than one
	// person's value: the icon, a bound, the house rule on exposure. Every
	// copy of it is republished, which is as many entities as there are
	// people holding it.
	AttributeID uuid.UUID `json:"attribute_id,omitempty"`
	// Users carries everybody a retraction has to reach when it is more
	// than one. Deleting an attribute takes an entity away from each of
	// them, and a default reaches further than the rows that exist, so the
	// people to tell cannot be worked out once the attribute is gone.
	Users []string `json:"users,omitempty"`
	// UserChanged is set when the person's own row changed: their name, or
	// the switch deciding whether anything of theirs is published at all.
	// Everything of theirs is republished, or retracted.
	UserChanged bool `json:"user_changed,omitempty"`
	// ReconcileAll asks the leader to republish every attribute, used after
	// user names change: only the leader holds the MQTT connection.
	ReconcileAll bool `json:"reconcile_all,omitempty"`
}

// announce publishes a change to every replica. Called on the request path, so
// failures are logged and swallowed: the periodic reconcile is the safety net.
func (p *Publisher) announce(ctx context.Context, ev changeEvent) error {
	if p.raw == nil {
		return nil
	}
	payload, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	_, err = p.raw.ExecContext(ctx, "SELECT pg_notify($1, $2)", notifyChannel, string(payload))
	return err
}

// listen mirrors announced changes into MQTT. Only the leader runs it.
func (p *Publisher) listen(ctx context.Context, dsn string) {
	listener := pq.NewListener(dsn, 10*time.Second, time.Minute,
		func(_ pq.ListenerEventType, err error) {
			if err != nil {
				p.log.WithError(err).Warn("mqtt: change listener error")
			}
		})
	defer listener.Close()

	if err := listener.Listen(notifyChannel); err != nil {
		p.log.WithError(err).Error("mqtt: cannot listen for attribute changes")
		return
	}
	p.log.Info("mqtt: listening for attribute changes")

	for {
		select {
		case <-ctx.Done():
			return
		case n := <-listener.Notify:
			if n == nil { // reconnected; the state may have moved on meanwhile
				if err := p.Reconcile(ctx); err != nil {
					p.log.WithError(err).Warn("mqtt: reconcile after listener reconnect failed")
				}
				continue
			}
			var ev changeEvent
			if err := json.Unmarshal([]byte(n.Extra), &ev); err != nil {
				p.log.WithError(err).Warn("mqtt: bad change notification")
				continue
			}
			p.applyChange(ctx, ev)
		case <-time.After(time.Minute):
			// Cheap liveness check: pq pings and reports through the callback.
			go func() { _ = listener.Ping() }()
		}
	}
}

func (p *Publisher) applyChange(ctx context.Context, ev changeEvent) {
	var err error
	switch {
	case ev.ReconcileAll:
		err = p.Reconcile(ctx)
	case ev.UserChanged:
		err = p.SyncUser(ctx, ev.UserID)
	case ev.Deleted && len(ev.Users) > 0:
		for _, userID := range ev.Users {
			if err = p.retractKey(ctx, userID, ev.AttributeName); err != nil {
				break
			}
		}
	case ev.Deleted && ev.AttributeID != uuid.Nil:
		// The value is gone, but the attribute may have a default that now
		// stands in for it, so this is a resync rather than a retraction.
		err = p.SyncPair(ctx, ev.UserID, ev.AttributeID)
	case ev.Deleted:
		err = p.retractKey(ctx, ev.UserID, ev.AttributeName)
	case ev.AttributeID != uuid.Nil:
		err = p.SyncAttribute(ctx, ev.AttributeID)
	default:
		err = p.PublishByID(ctx, ev.ID)
	}
	if err != nil {
		p.log.WithError(err).WithFields(logrus.Fields{
			"attribute": ev.AttributeName,
			"user":      ev.UserID,
		}).Warn("mqtt: applying a change failed")
	}
}

// RawDB opens the pool used for change notifications.
func RawDB(dsn string) (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, fmt.Errorf("open notify connection: %w", err)
	}
	db.SetMaxOpenConns(2)
	return db, nil
}

// AnnounceReconcile asks whichever replica is the publisher to republish
// everything. Safe to call from any replica, and a no-op without a database
// handle to notify through.
func (p *Publisher) AnnounceReconcile(ctx context.Context) error {
	return p.announce(ctx, changeEvent{ReconcileAll: true})
}
