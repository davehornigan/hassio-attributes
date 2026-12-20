package graph

import (
	"context"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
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
