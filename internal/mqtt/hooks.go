package mqtt

import (
	"context"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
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

// Hook announces every attribute mutation, whichever way it arrived: the
// GraphQL API, the card, or a command from Home Assistant.
//
// It does not publish directly. Only one replica holds the publisher lock, and
// a mutation can land on any of them, so the change goes out over Postgres
// NOTIFY and the leader turns it into MQTT. Announcing happens after the
// mutation succeeded and off the request path; a lost notification is picked
// up by the periodic reconcile.
func (p *Publisher) Hook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			am, ok := m.(*ent.AttributeMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}

			// A delete has to be read before it happens: afterwards there is
			// nothing left to build the topics from.
			var doomed *ent.Attribute
			if am.Op().Is(ent.OpDelete | ent.OpDeleteOne) {
				if id, exists := am.ID(); exists {
					doomed, _ = p.db.Attribute.Get(ctx, id)
				}
			}

			value, err := next.Mutate(ctx, m)
			if err != nil || skipped(ctx) {
				return value, err
			}

			if doomed != nil {
				p.async(func(bg context.Context) error {
					return p.announce(bg, changeEvent{
						ID:            doomed.ID,
						UserID:        doomed.UserID,
						AttributeName: doomed.AttributeName,
						Deleted:       true,
					})
				})
				return value, nil
			}

			var ev changeEvent
			switch a := value.(type) {
			case *ent.Attribute:
				ev = changeEvent{ID: a.ID, UserID: a.UserID, AttributeName: a.AttributeName}
			default:
				got, exists := am.ID()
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

func (p *Publisher) async(fn func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := fn(ctx); err != nil {
			p.log.WithError(err).Warn("mqtt: publish after mutation failed")
		}
	}()
}
