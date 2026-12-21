// Package legacy moves the rows written before attributes were split from the
// people holding them.
//
// Until this change one table carried both: every person had their own full
// copy of an attribute's description, so "sick_leave" existed four times over
// with four icons that happened to agree. The split gives the description one
// row and leaves each person only what they really differ on — the value, and
// the two flags.
//
// The move runs once, on start, and is skipped from then on. It is written to
// be safe to run twice rather than to be run twice.
package legacy

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/davehornigan/hassio-attributes/ent"
	"github.com/davehornigan/hassio-attributes/ent/attribute"
	"github.com/sirupsen/logrus"
)

const legacyTable = "attributes_legacy"

// row is one line of the old table: a description and a value in one.
type row struct {
	userID        string
	attributeName string
	jsonValue     map[string]interface{}
	valueType     string
	exposed       *bool
	writable      *bool
	unit          string
	deviceClass   string
	stateClass    string
	icon          string
	displayName   string
	entitySlug    string
	valueMin      *float64
	valueMax      *float64
	valueStep     *float64
}

// PrepareSchema gets the old table out of the way before ent creates the new
// one, and must run before the schema migration.
//
// The two cannot share a name: the old table's attribute_name is NOT NULL and
// the new one's name is NOT NULL and unique, so letting ent migrate in place
// would either fail on the existing rows or leave a table that refuses every
// insert. Renaming keeps the rows readable while the new tables are built
// empty beside them.
func PrepareSchema(ctx context.Context, db *sql.DB, log *logrus.Entry) error {
	isOld, err := hasColumn(ctx, db, "attributes", "attribute_name")
	if err != nil {
		return err
	}
	if !isOld {
		return nil
	}
	already, err := tableExists(ctx, db, legacyTable)
	if err != nil {
		return err
	}
	if already {
		// Renamed by an earlier start whose move did not finish. Drop the
		// half-migrated table rather than guess which of the two is real.
		return fmt.Errorf("both attributes and %s exist; sort them out by hand", legacyTable)
	}
	if _, err := db.ExecContext(ctx, "ALTER TABLE attributes RENAME TO "+legacyTable); err != nil {
		return fmt.Errorf("set the old attributes table aside: %w", err)
	}
	log.Info("legacy: old attributes table set aside as " + legacyTable)
	return nil
}

// Split fills the new tables from the old one. It does nothing when there is
// no old table, or when the new ones already hold something: a second run
// must not produce a second set.
func Split(ctx context.Context, db *sql.DB, client *ent.Client, log *logrus.Entry) error {
	exists, err := tableExists(ctx, db, legacyTable)
	if err != nil || !exists {
		return err
	}
	done, err := client.Attribute.Query().Exist(ctx)
	if err != nil {
		return err
	}
	if done {
		return nil
	}

	rows, err := readAll(ctx, db)
	if err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}

	byName := map[string][]row{}
	order := []string{}
	for _, r := range rows {
		if _, seen := byName[r.attributeName]; !seen {
			order = append(order, r.attributeName)
		}
		byName[r.attributeName] = append(byName[r.attributeName], r)
	}

	tx, err := client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var values int
	for _, name := range order {
		group := byName[name]
		// The house rule is what most of the people holding it said. Where
		// they disagreed, the odd one out keeps its own answer as an
		// override — which is how one hidden sleep_time among three stays
		// hidden without hiding the other two.
		houseExposed := majorityFlag(group, func(r row) *bool { return r.exposed })
		houseWritable := majorityFlag(group, func(r row) *bool { return r.writable })

		create := tx.Attribute.Create().
			SetName(name).
			SetValueType(attribute.ValueType(first(group, func(r row) string { return r.valueType }))).
			SetUnit(first(group, func(r row) string { return r.unit })).
			SetIcon(first(group, func(r row) string { return r.icon })).
			SetDisplayName(first(group, func(r row) string { return r.displayName })).
			SetEntitySlug(first(group, func(r row) string { return r.entitySlug }))
		// The two classes are vocabularies now, and the empty string is not
		// a word in either: an attribute that never had one gets none,
		// rather than a value the column would refuse.
		if v := first(group, func(r row) string { return r.deviceClass }); v != "" {
			create = create.SetDeviceClass(attribute.DeviceClass(v))
		}
		if v := first(group, func(r row) string { return r.stateClass }); v != "" {
			create = create.SetStateClass(attribute.StateClass(v))
		}
		if houseExposed != nil {
			create = create.SetExposed(*houseExposed)
		}
		if houseWritable != nil {
			create = create.SetWritable(*houseWritable)
		}
		if v := firstFloat(group, func(r row) *float64 { return r.valueMin }); v != nil {
			create = create.SetValueMin(*v)
		}
		if v := firstFloat(group, func(r row) *float64 { return r.valueMax }); v != nil {
			create = create.SetValueMax(*v)
		}
		if v := firstFloat(group, func(r row) *float64 { return r.valueStep }); v != nil {
			create = create.SetValueStep(*v)
		}

		a, err := create.Save(ctx)
		if err != nil {
			return fmt.Errorf("create attribute %q: %w", name, err)
		}

		for _, r := range group {
			value := tx.AttributeValue.Create().
				SetUserID(r.userID).
				SetAttributeID(a.ID).
				SetJSONValue(r.jsonValue)
			if differs(r.exposed, houseExposed) {
				value = value.SetExposed(*r.exposed)
			}
			if differs(r.writable, houseWritable) {
				value = value.SetWritable(*r.writable)
			}
			if _, err := value.Save(ctx); err != nil {
				return fmt.Errorf("create %s's %q: %w", r.userID, name, err)
			}
			values++
		}
	}

	published, err := decideExistingPeople(ctx, tx)
	if err != nil {
		return err
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	log.WithFields(logrus.Fields{
		"attributes":       len(order),
		"values":           values,
		"people_published": published,
	}).Info("legacy: split attributes from the values people hold")
	return nil
}

// decideExistingPeople answers the per-person publishing switch for everybody
// who was already here, and reports how many were switched on.
//
// The switch is off by default, which is right for somebody Home Assistant
// syncs tomorrow and wrong for everybody whose entities exist today: left
// off, the migration would retract every dashboard's worth of them. So the
// people already in the table keep what they had — except the administrator,
// who is an account rather than a member of the household and whose
// attributes nobody put on a dashboard.
func decideExistingPeople(ctx context.Context, tx *ent.Tx) (int, error) {
	people, err := tx.User.Query().All(ctx)
	if err != nil {
		return 0, err
	}
	published := 0
	for _, u := range people {
		publish := !isAdministrator(u)
		if err := tx.User.UpdateOneID(u.ID).SetExposed(publish).Exec(ctx); err != nil {
			return 0, err
		}
		if publish {
			published++
		}
	}
	return published, nil
}

func isAdministrator(u *ent.User) bool {
	return strings.EqualFold(u.Slug, "admin") || strings.EqualFold(u.DisplayName, "admin")
}

func readAll(ctx context.Context, db *sql.DB) ([]row, error) {
	// Ordered by creation so "the first one that said anything" is the oldest
	// answer, which is the one the entities in Home Assistant were built from.
	q := `SELECT user_id, attribute_name, json_value, value_type,
	             exposed, writable, unit, device_class, state_class, icon,
	             display_name, entity_slug, value_min, value_max, value_step
	      FROM ` + legacyTable + ` ORDER BY created_at`
	rs, err := db.QueryContext(ctx, q)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", legacyTable, err)
	}
	defer rs.Close()

	var out []row
	for rs.Next() {
		var r row
		var raw []byte
		// The optional text columns are nullable, and a plain string cannot
		// take a NULL: an attribute that never had an icon would stop the
		// whole move.
		var unit, deviceClass, stateClass, icon, displayName, entitySlug sql.NullString
		if err := rs.Scan(&r.userID, &r.attributeName, &raw, &r.valueType,
			&r.exposed, &r.writable, &unit, &deviceClass, &stateClass,
			&icon, &displayName, &entitySlug,
			&r.valueMin, &r.valueMax, &r.valueStep); err != nil {
			return nil, fmt.Errorf("scan %s: %w", legacyTable, err)
		}
		r.unit, r.deviceClass, r.stateClass = unit.String, deviceClass.String, stateClass.String
		r.icon, r.displayName, r.entitySlug = icon.String, displayName.String, entitySlug.String
		if err := json.Unmarshal(raw, &r.jsonValue); err != nil {
			return nil, fmt.Errorf("decode %s's %q: %w", r.userID, r.attributeName, err)
		}
		out = append(out, r)
	}
	return out, rs.Err()
}

// majorityFlag is the answer most of the group gave, ignoring the ones that
// said nothing. Nil when nobody said anything, which stays "nobody said".
func majorityFlag(group []row, pick func(row) *bool) *bool {
	var yes, no int
	for _, r := range group {
		switch {
		case pick(r) == nil:
		case *pick(r):
			yes++
		default:
			no++
		}
	}
	if yes == 0 && no == 0 {
		return nil
	}
	// A tie goes to the first one that said something: the oldest row is the
	// one Home Assistant's entities were created from.
	if yes == no {
		for _, r := range group {
			if v := pick(r); v != nil {
				return v
			}
		}
	}
	out := yes > no
	return &out
}

func differs(mine, house *bool) bool {
	if mine == nil {
		return false
	}
	if house == nil {
		return true
	}
	return *mine != *house
}

func first(group []row, pick func(row) string) string {
	for _, r := range group {
		if v := pick(r); v != "" {
			return v
		}
	}
	return ""
}

func firstFloat(group []row, pick func(row) *float64) *float64 {
	for _, r := range group {
		if v := pick(r); v != nil {
			return v
		}
	}
	return nil
}

func tableExists(ctx context.Context, db *sql.DB, name string) (bool, error) {
	var found bool
	err := db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.tables
		                WHERE table_schema = current_schema() AND table_name = $1)`,
		name).Scan(&found)
	return found, err
}

func hasColumn(ctx context.Context, db *sql.DB, table, column string) (bool, error) {
	var found bool
	err := db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM information_schema.columns
		                WHERE table_schema = current_schema()
		                  AND table_name = $1 AND column_name = $2)`,
		table, column).Scan(&found)
	return found, err
}
