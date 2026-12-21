package schema

import (
	"strings"
	"testing"
)

// The name is a topic segment, part of an entity id, and the word somebody
// types in an automation. What survives the database has to read the same in
// all three.
func TestWhatAnAttributeMayBeCalled(t *testing.T) {
	for _, c := range []struct {
		name string
		ok   bool
	}{
		{"sleep_time", true},
		{"canary", true},
		{"co2_level", true},
		{"pm25", true},
		{"_leading", true},
		{strings.Repeat("a", nameLimit), true},

		{"Sleep Time", false},
		{"sleepTime", false},
		{"SLEEP_TIME", false},
		{"sleep-time", false},
		{"sleep.time", false},
		{"время", false},
		{"", false},
	} {
		err := validName(c.name)
		if c.ok && err != nil {
			t.Errorf("%q should be allowed: %v", c.name, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%q should be refused", c.name)
		}
	}
}

// The message is read by somebody typing into a form, so it says what the
// name may be rather than that a validator failed.
func TestTheRefusalSaysWhatIsAllowed(t *testing.T) {
	err := validName("Sleep Time")
	if err == nil {
		t.Fatal("expected a refusal")
	}
	for _, want := range []string{`"Sleep Time"`, "lowercase", "digits", "underscores", "sleep_time"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message leaves out %q: %s", want, err)
		}
	}
}
