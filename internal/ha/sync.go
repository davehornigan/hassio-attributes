package ha

import (
	"context"
	"fmt"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/user"
	"github.com/sirupsen/logrus"
)

// Syncer keeps the users table in step with the people configured in Home
// Assistant, so a device name never has to be configured by hand.
//
// It only ever adds or updates: a person removed in Home Assistant keeps its
// row here, because attributes still reference that user id.
type Syncer struct {
	db     *ent.Client
	client Client
	log    *logrus.Entry
}

func NewSyncer(db *ent.Client, client Client, log *logrus.Entry) *Syncer {
	return &Syncer{db: db, client: client, log: log}
}

// SyncOnce pulls the current people and upserts them, reporting how many rows
// it touched.
func (s *Syncer) SyncOnce(ctx context.Context) (int, error) {
	persons, err := s.client.FetchPersons(ctx)
	if err != nil {
		return 0, fmt.Errorf("fetch persons: %w", err)
	}

	// UTC: every instant this service stores and hands out is UTC.
	now := time.Now().UTC()
	var touched int
	for _, p := range persons {
		existing, err := s.db.User.Query().Where(user.ExternalID(p.UserID)).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			if _, err := s.db.User.Create().
				SetExternalID(p.UserID).
				SetDisplayName(p.Name).
				SetSlug(p.Slug).
				SetSyncedAt(now).
				Save(ctx); err != nil {
				return touched, fmt.Errorf("create user %s: %w", p.UserID, err)
			}
			touched++
		case err != nil:
			return touched, fmt.Errorf("look up user %s: %w", p.UserID, err)
		default:
			if _, err := existing.Update().
				SetDisplayName(p.Name).
				SetSlug(p.Slug).
				SetSyncedAt(now).
				Save(ctx); err != nil {
				return touched, fmt.Errorf("update user %s: %w", p.UserID, err)
			}
			touched++
		}
	}
	return touched, nil
}

// Run syncs once up front and then on a timer, until ctx ends.
func (s *Syncer) Run(ctx context.Context, interval time.Duration, after func(context.Context)) {
	sync := func() {
		n, err := s.SyncOnce(ctx)
		if err != nil {
			s.log.WithError(err).Warn("ha: user sync failed")
			return
		}
		s.log.WithField("users", n).Info("ha: users synced")
		if after != nil {
			after(ctx)
		}
	}

	sync()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			sync()
		}
	}
}
