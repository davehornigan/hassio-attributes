package attrs

import (
	"context"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/hook"
)

// NormalizeHook stores every clock as plain HH:MM:SS, whichever way the write
// arrived: the GraphQL API, or a command from Home Assistant. A time of day is
// wall-clock time and carries no zone, so an offset a caller sends is dropped,
// not applied. Instants are a different matter: created_at and the rest are
// stored and returned in UTC.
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
