package legacy

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/internal/attrs"
	"github.com/sirupsen/logrus"
)

// bindFollowers names the move below, so it is recorded as done and never
// runs twice. Changing the string would run it again.
const bindFollowers = "bind_people_following_defaults"

// BindPeopleFollowingDefaults gives people the attributes they were being
// published by default alone.
//
// An attribute with a default used to reach everybody, whether or not
// anybody had decided they should have it. Now having an attribute is a row,
// and the default only stands in for a value inside one — which is the
// distinction that was missing: a default is an answer to "what does it
// hold", never to "whose is it".
//
// Without this, the change would take entities out of Home Assistant that
// nobody asked to lose, and the dashboards and automations pointing at them
// would quietly stop working. So everybody who had one keeps it, holding no
// value of their own, which is exactly what they were doing before.
//
// Runs once and records that it has. Running it a second time would undo
// somebody taking an attribute away by hand.
func BindPeopleFollowingDefaults(ctx context.Context, db *sql.DB, client *ent.Client, log *logrus.Entry) error {
	done, err := alreadyApplied(ctx, db, bindFollowers)
	if err != nil || done {
		return err
	}

	definitions, err := client.Attribute.Query().All(ctx)
	if err != nil {
		return err
	}
	people, err := client.User.Query().All(ctx)
	if err != nil {
		return err
	}
	values, err := client.AttributeValue.Query().All(ctx)
	if err != nil {
		return err
	}
	held := make(map[string]bool, len(values))
	for _, v := range values {
		held[v.UserID+"\x00"+v.AttributeID.String()] = true
	}

	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var bound int
	for _, a := range definitions {
		if len(a.DefaultValue) == 0 {
			continue
		}
		for _, u := range people {
			// Only what Home Assistant actually had. A person who is not
			// published, or an attribute that is not, had no entity to keep,
			// and giving it to them now would invent one.
			if !attrs.PublishedTo(u, nil, a) {
				continue
			}
			if held[u.ExternalID+"\x00"+a.ID.String()] {
				continue
			}
			if _, err := tx.AttributeValue.Create().
				SetUserID(u.ExternalID).
				SetAttributeID(a.ID).
				Save(ctx); err != nil {
				return fmt.Errorf("give %s to %s: %w", a.Name, u.ExternalID, err)
			}
			bound++
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if err := markApplied(ctx, db, bindFollowers); err != nil {
		return err
	}
	log.WithField("bound", bound).
		Info("legacy: people following a default now hold the attribute itself")
	return nil
}

// migrationsTable records the moves that have run, so one that must not
// happen twice can say so. ent creates the tables it knows about; this one
// is not among them.
const migrationsTable = "applied_migrations"

func alreadyApplied(ctx context.Context, db *sql.DB, name string) (bool, error) {
	if _, err := db.ExecContext(ctx, fmt.Sprintf(
		`CREATE TABLE IF NOT EXISTS %s (
			name TEXT PRIMARY KEY,
			applied_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`, migrationsTable)); err != nil {
		return false, fmt.Errorf("create %s: %w", migrationsTable, err)
	}
	var found bool
	err := db.QueryRowContext(ctx,
		fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s WHERE name = $1)`, migrationsTable),
		name).Scan(&found)
	if err != nil {
		return false, fmt.Errorf("read %s: %w", migrationsTable, err)
	}
	return found, nil
}

func markApplied(ctx context.Context, db *sql.DB, name string) error {
	_, err := db.ExecContext(ctx, fmt.Sprintf(
		`INSERT INTO %s (name) VALUES ($1) ON CONFLICT (name) DO NOTHING`, migrationsTable), name)
	if err != nil {
		return fmt.Errorf("record %s: %w", name, err)
	}
	return nil
}
