package attrs

import (
	"context"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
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
				vt, known := declaredType(ctx, am)
				normalized, changed := value, false
				if known {
					normalized, changed = NormalizeByType(vt, value)
				} else {
					// No type to go by: guess a clock, as every write did
					// before types were spelled out.
					normalized, changed = NormalizeValue(value)
				}
				if changed {
					am.SetJSONValue(normalized)
					value = normalized
				}
				// Refuse a value that does not match the declared type,
				// whichever path the write came from.
				if known {
					if err := Check(vt, value); err != nil {
						return nil, err
					}
				}
			}
			return next.Mutate(ctx, m)
		})
	}, ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne)
}

// declaredType is the type the write will leave the row with: the one being
// set, or the one already stored. Reports false when neither is known, which
// is the case for a create that leaves value_type at its default.
func declaredType(ctx context.Context, am *ent.AttributeMutation) (attribute.ValueType, bool) {
	if vt, exists := am.ValueType(); exists {
		return vt, vt != attribute.ValueTypeAuto
	}
	id, ok := am.ID()
	if !ok {
		return "", false
	}
	current, err := am.Client().Attribute.Get(ctx, id)
	if err != nil {
		return "", false
	}
	return current.ValueType, current.ValueType != attribute.ValueTypeAuto
}
