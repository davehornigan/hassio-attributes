package graph

import (
	"context"
	"fmt"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
	"github.com/davehornigan/hassio-attributes/ent/user"
)

// Lives outside mutations.resolvers.go on purpose: gqlgen rewrites that file
// on every generate and comments out anything it did not put there.

// setValue holds the row while it is read, changed and written back, so two
// writes landing together cannot lose one another.
func (r *mutationResolver) setValue(ctx context.Context, userID, attributeName string, change func(map[string]interface{}) (map[string]interface{}, error)) (*ent.Attribute, error) {
	tx, err := r.Client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Rollback is a no-op once the transaction is committed.
		_ = tx.Rollback()
	}()

	current, err := tx.Attribute.Query().
		Where(attribute.UserID(userID), attribute.AttributeName(attributeName)).
		ForUpdate().
		Only(ctx)
	if err != nil {
		return nil, err
	}

	next, err := change(current.JSONValue)
	if err != nil {
		return nil, err
	}

	updated, err := tx.Attribute.UpdateOneID(current.ID).SetJSONValue(next).Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return updated, nil
}

// copyValue keeps the neighbouring keys: a write must not drop whatever sits
// beside the value it replaces.
func copyValue(current map[string]interface{}) map[string]interface{} {
	next := make(map[string]interface{}, len(current)+1)
	for k, v := range current {
		next[k] = v
	}
	return next
}

// createForUsers writes the same attribute for every person named, in one
// transaction, and hands back what was created.
//
// All or nothing: a set that stopped halfway leaves some people with the
// attribute and some without, and an automation reading it skips the latter
// without saying anything. Undoing that by hand is worse than never having
// started.
func (r *mutationResolver) createForUsers(ctx context.Context, userIDs []string, build func(c *ent.AttributeClient, userID string) *ent.AttributeCreate) ([]*ent.Attribute, error) {
	people := distinct(userIDs)
	if len(people) == 0 {
		return nil, fmt.Errorf("name at least one person to create the attribute for")
	}

	tx, err := r.Client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	created := make([]*ent.Attribute, 0, len(people))
	for _, userID := range people {
		// Built from the transaction's own client: a builder made from the
		// plain one writes outside the transaction, and nothing would roll
		// back when a later person fails.
		a, err := build(tx.Attribute, userID).Save(ctx)
		if err != nil {
			if ent.IsConstraintError(err) {
				// The unique index on (user_id, attribute_name) is the only
				// one on the table, so this is the attribute already being
				// there. Say whose, because the caller named several people
				// and the driver's message names none of them.
				return nil, fmt.Errorf("%s already has this attribute: %w", r.personName(ctx, userID), err)
			}
			return nil, err
		}
		created = append(created, a)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}

	// The hook announces each write as it happens, which is before this
	// commit: the leader would look the rows up and not find them yet, and
	// the new entities would wait for the next periodic reconcile. Ask again
	// now that they are really there.
	if r.Publisher != nil {
		if err := r.Publisher.AnnounceReconcile(ctx); err != nil {
			return created, fmt.Errorf("created, but announcing it failed: %w", err)
		}
	}
	return created, nil
}

// personName is for error messages: a Home Assistant user id tells the reader
// nothing, and they picked the people by name.
func (r *mutationResolver) personName(ctx context.Context, userID string) string {
	u, err := r.Client.User.Query().Where(user.ExternalID(userID)).Only(ctx)
	if err != nil || u.DisplayName == "" {
		return userID
	}
	return u.DisplayName
}

// distinct keeps the order the caller gave and drops repeats: the same person
// named twice is one attribute, not a constraint error.
func distinct(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}
