package mqtt

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attributevalue"
	"github.com/davehornigan/hassio-attributes/ent/hook"
)

// skipKey marks a context whose mutation already came from MQTT, so writing a
// value received from Home Assistant does not bounce straight back out.
type skipKey struct{}

// WithoutPublish marks ctx so the hook stays quiet for mutations made on it.
func WithoutPublish(ctx context.Context) context.Context {
	return context.WithValue(ctx, skipKey{}, true)
}

func skipped(ctx context.Context) bool {
	v, _ := ctx.Value(skipKey{}).(bool)
	return v
}

// ValueHook announces every change to one person's copy of an attribute,
// whichever way it arrived: the GraphQL API, the page, or a command from Home
// Assistant.
//
// It does not publish directly. Only one replica holds the publisher lock, and
// a mutation can land on any of them, so the change goes out over Postgres
// NOTIFY and the leader turns it into MQTT. Announcing happens after the
// mutation succeeded and off the request path; a lost notification is picked
// up by the periodic reconcile.
func (p *Publisher) ValueHook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			vm, ok := m.(*ent.AttributeValueMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}

			// A delete has to be read before it happens: afterwards there is
			// nothing left to build the topics from, and the name now lives
			// in a second row the deleted one pointed at.
			var doomedUser, doomedName string
			var doomedAttr uuid.UUID
			if vm.Op().Is(ent.OpDelete | ent.OpDeleteOne) {
				if id, exists := vm.ID(); exists {
					if v, err := p.db.AttributeValue.Query().
						Where(attributevalue.ID(id)).WithAttribute().Only(ctx); err == nil {
						if h, err := hold(v); err == nil {
							doomedUser, doomedName = h.userID(), h.name()
							// Carried along so the attribute can be asked
							// whether it has a default to stand in for the
							// value being deleted.
							doomedAttr = h.a.ID
						}
					}
				}
			}

			value, err := next.Mutate(ctx, m)
			if err != nil || skipped(ctx) {
				return value, err
			}

			if doomedName != "" {
				p.async(func(bg context.Context) error {
					return p.announce(bg, changeEvent{
						UserID:        doomedUser,
						AttributeName: doomedName,
						AttributeID:   doomedAttr,
						Deleted:       true,
					})
				})
				return value, nil
			}

			var ev changeEvent
			switch v := value.(type) {
			case *ent.AttributeValue:
				ev = changeEvent{ID: v.ID, UserID: v.UserID}
			default:
				got, exists := vm.ID()
				if !exists {
					return value, nil
				}
				ev = changeEvent{ID: got}
			}
			p.async(func(bg context.Context) error { return p.announce(bg, ev) })
			return value, nil
		})
	}, ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne|ent.OpDelete|ent.OpDeleteOne)
}

// AttributeHook announces a change to the description itself. One icon edit
// now reaches every person holding the attribute, which is the whole reason
// the description stopped being copied per person.
//
// A delete asks for a full reconcile instead of naming entities: the values
// go with it by cascade, and reading them back after the fact is not
// possible. The reconcile retracts whatever is left without a row.
func (p *Publisher) AttributeHook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			am, ok := m.(*ent.AttributeMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}

			// Read the copies before a delete removes them, so each entity
			// can be retracted by name rather than guessed at afterwards.
			var doomed [][2]string
			if am.Op().Is(ent.OpDelete | ent.OpDeleteOne) {
				if id, exists := am.ID(); exists {
					if values, err := p.db.AttributeValue.Query().
						Where(attributevalue.AttributeID(id)).WithAttribute().All(ctx); err == nil {
						for _, v := range values {
							if h, err := hold(v); err == nil {
								doomed = append(doomed, [2]string{h.userID(), h.name()})
							}
						}
					}
				}
			}

			value, err := next.Mutate(ctx, m)
			if err != nil || skipped(ctx) {
				return value, err
			}

			if len(doomed) > 0 {
				p.async(func(bg context.Context) error {
					for _, pair := range doomed {
						if err := p.announce(bg, changeEvent{
							UserID:        pair[0],
							AttributeName: pair[1],
							Deleted:       true,
						}); err != nil {
							return err
						}
					}
					return nil
				})
				return value, nil
			}

			id, exists := am.ID()
			if !exists {
				if a, ok := value.(*ent.Attribute); ok {
					id = a.ID
				} else {
					return value, nil
				}
			}
			p.async(func(bg context.Context) error {
				return p.announce(bg, changeEvent{AttributeID: id})
			})
			return value, nil
		})
	}, ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne|ent.OpDelete|ent.OpDeleteOne)
}

// UserHook announces a change to the person themselves. The switch deciding
// whether anything of theirs is published lives here, and turning it off has
// to reach Home Assistant: entities left behind would keep their last state
// and look live forever.
//
// A rename matters too — the device name in Home Assistant comes from it —
// so any change to the row republishes everything of theirs rather than
// guessing which fields were interesting.
func (p *Publisher) UserHook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			um, ok := m.(*ent.UserMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}

			value, err := next.Mutate(ctx, m)
			if err != nil || skipped(ctx) {
				return value, err
			}

			userID := ""
			switch u := value.(type) {
			case *ent.User:
				userID = u.ExternalID
			default:
				if id, exists := um.ExternalID(); exists {
					userID = id
				}
			}
			if userID == "" {
				return value, nil
			}
			p.async(func(bg context.Context) error {
				return p.announce(bg, changeEvent{UserID: userID, UserChanged: true})
			})
			return value, nil
		})
	}, ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne)
}

func (p *Publisher) async(fn func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := fn(ctx); err != nil {
			p.log.WithError(err).Warn("mqtt: publish after mutation failed")
		}
	}()
}
