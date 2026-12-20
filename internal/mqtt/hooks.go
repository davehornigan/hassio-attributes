package mqtt

import (
	"context"
	"time"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/hook"
	"github.com/google/uuid"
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

// Hook mirrors every attribute mutation into MQTT, whichever way it arrived:
// the GraphQL API, the card, or a command from Home Assistant.
//
// Publishing happens after the mutation has succeeded and off the request
// path: a slow or missing broker must not hold up a GraphQL response, and a
// failed publish is recoverable because Reconcile republishes everything.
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
				p.async(func(bg context.Context) error { return p.RetractAttribute(bg, doomed) })
				return value, nil
			}

			var id uuid.UUID
			switch a := value.(type) {
			case *ent.Attribute:
				id = a.ID
			default:
				got, exists := am.ID()
				if !exists {
					return value, nil
				}
				id = got
			}
			p.async(func(bg context.Context) error { return p.PublishByID(bg, id) })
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
