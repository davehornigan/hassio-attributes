package mqtt

import (
	"fmt"
	"strings"
)

// Component is a Home Assistant MQTT platform. It is part of the discovery
// topic, which is why changing an attribute's type or its writable flag moves
// the entity to a different topic and leaves the old config behind.
type Component string

const (
	ComponentSensor       Component = "sensor"
	ComponentBinarySensor Component = "binary_sensor"
	ComponentSwitch       Component = "switch"
	ComponentNumber       Component = "number"
	ComponentText         Component = "text"
	ComponentTime         Component = "time"
	ComponentDate         Component = "date"
	ComponentDateTime     Component = "datetime"
)

// allComponents is every topic this service may ever own for one attribute.
// Used to retract the stale ones, see Publisher.retractOthers.
var allComponents = []Component{
	ComponentSensor, ComponentBinarySensor, ComponentSwitch,
	ComponentNumber, ComponentText, ComponentTime, ComponentDate,
	ComponentDateTime,
}

// slug reduces a string to what Home Assistant accepts in a discovery topic
// and an object_id: [a-zA-Z0-9_-].
func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		return "unnamed"
	}
	return out
}

type topics struct {
	discoveryPrefix string
	prefix          string
}

// discovery is <discovery_prefix>/<component>/<node_id>/<object_id>/config.
func (t topics) discovery(c Component, userID, attrName string) string {
	return fmt.Sprintf("%s/%s/%s/%s/config",
		t.discoveryPrefix, c, t.nodeID(userID), slug(attrName))
}

// state carries the whole value envelope and doubles as the attributes topic.
func (t topics) state(userID, attrName string) string {
	return fmt.Sprintf("%s/%s/%s/state", t.prefix, slug(userID), slug(attrName))
}

// command only exists for writable attributes.
func (t topics) command(userID, attrName string) string {
	return fmt.Sprintf("%s/%s/%s/set", t.prefix, slug(userID), slug(attrName))
}

// commandWildcard is the single subscription covering every command topic.
func (t topics) commandWildcard() string {
	return t.prefix + "/+/+/set"
}

// availability is also the last will, so entities go unavailable when this
// service dies instead of showing a stale value.
func (t topics) availability() string {
	return t.prefix + "/status"
}

// haStatus is where Home Assistant publishes its own birth/will. It lives
// under the discovery prefix, so a custom prefix moves it too.
func (t topics) haStatus() string {
	return t.discoveryPrefix + "/status"
}

func (t topics) nodeID(userID string) string {
	return "attrs_" + slug(userID)
}

func uniqueID(userID, attrName string) string {
	return fmt.Sprintf("attr_%s_%s", slug(userID), slug(attrName))
}
