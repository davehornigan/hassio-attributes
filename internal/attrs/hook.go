package attrs

import (
	"context"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
	"github.com/davehornigan/hassio-attributes/ent/hook"
	"github.com/google/uuid"
)

// NormalizeHook stores every clock as plain HH:MM:SS, whichever way the write
// arrived: the GraphQL API, or a command from Home Assistant. A time of day is
// wall-clock time and carries no zone, so an offset a caller sends is dropped,
// not applied. Instants are a different matter: created_at and the rest are
// stored and returned in UTC.
func NormalizeHook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			vm, ok := m.(*ent.AttributeValueMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}
			if value, exists := vm.JSONValue(); exists {
				vt, known := declaredType(ctx, vm)
				normalized, changed := value, false
				if known {
					normalized, changed = NormalizeByType(vt, value)
				} else {
					// No type to go by: guess a clock, as every write did
					// before types were spelled out.
					normalized, changed = NormalizeValue(value)
				}
				if changed {
					vm.SetJSONValue(normalized)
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

// DefaultHook holds an attribute's default to the same standard as a value
// of it: same normalisation, same refusal. A default that does not match the
// type would be published to everybody who has no value of their own, so a
// string in a number attribute would reach more entities than one person's
// bad write ever could.
func DefaultHook() ent.Hook {
	return hook.On(func(next ent.Mutator) ent.Mutator {
		return ent.MutateFunc(func(ctx context.Context, m ent.Mutation) (ent.Value, error) {
			am, ok := m.(*ent.AttributeMutation)
			if !ok {
				return next.Mutate(ctx, m)
			}
			value, exists := am.DefaultValue()
			if !exists || len(value) == 0 {
				return next.Mutate(ctx, m)
			}
			vt, known := attributeType(ctx, am)
			normalized, changed := value, false
			if known {
				normalized, changed = NormalizeByType(vt, value)
			} else {
				normalized, changed = NormalizeValue(value)
			}
			if changed {
				am.SetDefaultValue(normalized)
				value = normalized
			}
			if known {
				if err := Check(vt, value); err != nil {
					return nil, err
				}
			}
			return next.Mutate(ctx, m)
		})
	}, ent.OpCreate|ent.OpUpdate|ent.OpUpdateOne)
}

// attributeType reads the type the default has to match: from the mutation
// on a create, from the stored row on an update, where the type is immutable
// and therefore still the one the row was created with.
func attributeType(ctx context.Context, am *ent.AttributeMutation) (attribute.ValueType, bool) {
	if vt, ok := am.ValueType(); ok {
		return vt, vt != attribute.ValueTypeAuto
	}
	id, exists := am.ID()
	if !exists {
		return "", false
	}
	current, err := am.Client().Attribute.Get(ctx, id)
	if err != nil {
		return "", false
	}
	return current.ValueType, current.ValueType != attribute.ValueTypeAuto
}

// declaredType is the type of the attribute this value belongs to. The type
// lives on the attribute now, so it has to be read through the edge: on a
// create from the id being set, on an update from the row being changed.
// Reports false when the attribute says "auto", which is what every row
// written before types were spelled out carries.
func declaredType(ctx context.Context, vm *ent.AttributeValueMutation) (attribute.ValueType, bool) {
	attrID, ok := vm.AttributeID()
	if !ok {
		id, exists := vm.ID()
		if !exists {
			return "", false
		}
		current, err := vm.Client().AttributeValue.Get(ctx, id)
		if err != nil {
			return "", false
		}
		attrID = current.AttributeID
	}
	if attrID == uuid.Nil {
		return "", false
	}
	a, err := vm.Client().Attribute.Get(ctx, attrID)
	if err != nil {
		return "", false
	}
	return a.ValueType, a.ValueType != attribute.ValueTypeAuto
}
