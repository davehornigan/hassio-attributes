package attrs

import (
	"context"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/hook"
)

// NormalizeHook stores every clock in UTC, whichever way the write arrived:
// the GraphQL API, or a command from Home Assistant. A caller may send
// "21:00:00+03:00"; what lands in the row is 18:00:00, because this service
// keeps instants in UTC and leaves the question of which zone to show them in
// to whoever displays them.
func NormalizeHook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			am, ok := m.(*ent.AttributeMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}
			if value, exists := am.JSONValue(); exists {
				if normalized, changed := NormalizeValue(value); changed {
					am.SetJSONValue(normalized)
				}
			}
			return next.Mutate(ctx, m)
		})
	}, ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne)
}
