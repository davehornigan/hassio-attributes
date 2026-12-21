package graph

import (
	"context"
	"fmt"
	"sync"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
	"github.com/davehornigan/hassio-attributes/ent/attributevalue"
	"github.com/davehornigan/hassio-attributes/ent/user"
	"github.com/davehornigan/hassio-attributes/internal/attrs"
	"github.com/davehornigan/hassio-attributes/internal/helpers"
	"github.com/google/uuid"
)

// Lives outside mutations.resolvers.go on purpose: gqlgen rewrites that file
// on every generate and comments out anything it did not put there.

// setValue holds the row while it is read, changed and written back, so two
// writes landing together cannot lose one another.
//
// The pair (person, attribute name) is still how every Home Assistant script
// addresses a value, even though the name now lives in a second table.
func (r *mutationResolver) setValue(ctx context.Context, userID, attributeName string, change func(map[string]interface{}) (map[string]interface{}, error)) (*ent.AttributeValue, error) {
	tx, err := r.Client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		// Rollback is a no-op once the transaction is committed.
		_ = tx.Rollback()
	}()

	current, err := tx.AttributeValue.Query().
		Where(
			attributevalue.UserID(userID),
			attributevalue.HasAttributeWith(attribute.Name(attributeName)),
		).
		WithAttribute().
		ForUpdate().
		Only(ctx)
	if ent.IsNotFound(err) {
		return nil, r.noValue(ctx, tx, userID, attributeName)
	}
	if err != nil {
		return nil, err
	}

	// Their own value if they have written one, otherwise the attribute's
	// default: a write starts from what the entity currently shows, so
	// adding five to a default of ten reads as eleven... as fifteen.
	next, err := change(attrs.Stored(current, current.Edges.Attribute))
	if err != nil {
		return nil, err
	}

	updated, err := tx.AttributeValue.UpdateOneID(current.ID).SetJSONValue(next).Save(ctx)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	// Carried over from the row that was read: the update returns a value
	// with no edges, and loading one afterwards would go through the
	// transaction that has just been committed.
	updated.Edges.Attribute = current.Edges.Attribute
	return updated, nil
}

// noValue is what happens when the person has no row for this attribute.
//
// An attribute reaches only the people it was given to, so a write for
// anybody else is a mistake rather than a way of giving it to them: an
// entity nobody asked for would appear in Home Assistant, named after a
// person who was never meant to have it. Told apart from a misspelt
// attribute name, because the two read very differently to whoever is
// debugging a script.
func (r *mutationResolver) noValue(ctx context.Context, tx *ent.Tx, userID, attributeName string) error {
	_, err := tx.Attribute.Query().Where(attribute.Name(attributeName)).Only(ctx)
	if ent.IsNotFound(err) {
		return fmt.Errorf("no attribute called %q", attributeName)
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%s was not given %q; assignAttribute does that", r.personName(ctx, userID), attributeName)
}

// canFollowTheDefault refuses to take a value away when there is nothing to
// fall back to. The entity would stay in Home Assistant with nothing to
// show, which reads as a broken sensor rather than as a choice somebody made.
func (r *mutationResolver) canFollowTheDefault(ctx context.Context, id uuid.UUID) error {
	a, err := r.Client.Attribute.Query().
		Where(attribute.HasValuesWith(attributevalue.ID(id))).
		Only(ctx)
	if err != nil {
		return err
	}
	if len(a.DefaultValue) == 0 {
		return fmt.Errorf("%s has no default to fall back to", a.Name)
	}
	return nil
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

// asNumber reads a stored number whichever Go type it came back as. A value
// written as a whole number comes out of the column as float64, out of a
// fresh create as int64, and out of a legacy row as either.
func asNumber(v interface{}) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case int64:
		return float64(n), nil
	case int:
		return float64(n), nil
	}
	return 0, fmt.Errorf("not a number: %v", v)
}

// createForUsers gives one attribute to several people in one transaction,
// and hands back what was created.
//
// All or nothing: a set that stopped halfway leaves some people with the
// attribute and some without, and an automation reading it skips the latter
// without saying anything. Undoing that by hand is worse than never having
// started.
func (r *mutationResolver) createForUsers(ctx context.Context, a *ent.Attribute, userIDs []string, build func(c *ent.AttributeValueClient, userID string) *ent.AttributeValueCreate) ([]*ent.AttributeValue, error) {
	people := distinct(userIDs)
	if len(people) == 0 {
		return nil, fmt.Errorf("name at least one person to give %q to", a.Name)
	}

	tx, err := r.Client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tx.Rollback()
	}()

	created := make([]*ent.AttributeValue, 0, len(people))
	for _, userID := range people {
		// Built from the transaction's own client: a builder made from the
		// plain one writes outside the transaction, and nothing would roll
		// back when a later person fails.
		v, err := build(tx.AttributeValue, userID).Save(ctx)
		if err != nil {
			if ent.IsConstraintError(err) {
				// The unique index on (user_id, attribute_id) is the only one
				// on the table, so this is the person already having it. Say
				// who, because the caller named several people and the
				// driver's message names none of them.
				return nil, fmt.Errorf("%s already has %q: %w", r.personName(ctx, userID), a.Name, err)
			}
			return nil, err
		}
		// The create returns the row without its edges, and everything that
		// reads one expects the attribute alongside.
		v.Edges.Attribute = a
		created = append(created, v)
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
// named twice is one value, not a constraint error.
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

// attributeCache holds the descriptions read while answering one request.
//
// The loaded edge cannot be used for this: entgql selects only the columns
// the caller asked for, so a query saying `attribute { name }` hands back an
// Attribute whose other fields are zero. Reading exposed off one of those
// said "not published" about an attribute that is, and nothing in the answer
// showed it had guessed.
type attributeCache struct {
	mu     sync.Mutex
	byID   map[uuid.UUID]*ent.Attribute
	people map[string]*ent.User
}

type attributeCacheKey struct{}

// WithAttributeCache gives a request somewhere to keep the attributes its
// rows point at, so a page listing everybody's values reads each description
// once rather than once per person.
func WithAttributeCache(ctx context.Context) context.Context {
	return context.WithValue(ctx, attributeCacheKey{}, &attributeCache{
		byID:   map[uuid.UUID]*ent.Attribute{},
		people: map[string]*ent.User{},
	})
}

// personOf reads the person a value belongs to, for the switch deciding
// whether anything of theirs is published at all. Missing is an answer in
// itself: somebody with no row in users has not been synced, and undecided
// means not published.
func (r *attributeValueResolver) personOf(ctx context.Context, v *ent.AttributeValue) (*ent.User, error) {
	cache, _ := ctx.Value(attributeCacheKey{}).(*attributeCache)
	if cache != nil {
		cache.mu.Lock()
		hit, ok := cache.people[v.UserID]
		cache.mu.Unlock()
		if ok {
			return hit, nil
		}
	}
	u, err := r.Client.User.Query().Where(user.ExternalID(v.UserID)).Only(ctx)
	if ent.IsNotFound(err) {
		u = nil
	} else if err != nil {
		return nil, err
	}
	if cache != nil {
		cache.mu.Lock()
		cache.people[v.UserID] = u
		cache.mu.Unlock()
	}
	return u, nil
}

// attributeOf reads the description a value belongs to, whole.
func (r *attributeValueResolver) attributeOf(ctx context.Context, v *ent.AttributeValue) (*ent.Attribute, error) {
	cache, _ := ctx.Value(attributeCacheKey{}).(*attributeCache)
	if cache != nil {
		cache.mu.Lock()
		hit, ok := cache.byID[v.AttributeID]
		cache.mu.Unlock()
		if ok {
			return hit, nil
		}
	}
	a, err := r.Client.Attribute.Get(ctx, v.AttributeID)
	if err != nil {
		return nil, err
	}
	if cache != nil {
		cache.mu.Lock()
		cache.byID[v.AttributeID] = a
		cache.mu.Unlock()
	}
	return a, nil
}

// findAttribute reads the attribute an assignment is about, by id or by name.
// Exactly one of the two: naming it twice invites them to disagree, and there
// would be no honest way to pick a winner.
func (r *mutationResolver) findAttribute(ctx context.Context, id *string, name *string) (*ent.Attribute, error) {
	switch {
	case id != nil && name != nil:
		return nil, fmt.Errorf("give either attributeID or attributeName, not both")
	case id != nil:
		uid, err := helpers.UUIDFromString(*id)
		if err != nil {
			return nil, err
		}
		return r.Client.Attribute.Get(ctx, *uid)
	case name != nil:
		a, err := r.Client.Attribute.Query().Where(attribute.Name(*name)).Only(ctx)
		if ent.IsNotFound(err) {
			return nil, fmt.Errorf("no attribute called %q; create it first", *name)
		}
		return a, err
	}
	return nil, fmt.Errorf("give attributeID or attributeName")
}

// valueTypeOf is the type a new attribute will have: the one the input names,
// or the column's default when it names none.
func valueTypeOf(input ent.CreateAttributeInput) attribute.ValueType {
	if input.ValueType != nil {
		return *input.ValueType
	}
	return attribute.DefaultValueType
}
