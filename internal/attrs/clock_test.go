package attrs

import "testing"

func TestNormalizeClock(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		// An offset is converted: this is the whole point.
		{"21:00:00+03:00", "18:00:00", true},
		{"21:00+03:00", "18:00:00", true},
		{"00:30:00+03:00", "21:30:00", true}, // wraps to the previous day
		{"21:00:00-05:00", "02:00:00", true},
		// No offset means UTC already.
		{"21:00:00", "21:00:00", true},
		{"21:00", "21:00:00", true},
		{"21:00:00Z", "21:00:00", true},
		{" 08:00:00 ", "08:00:00", true},
		// A full timestamp is accepted too, and only its clock is kept.
		{"2026-12-20T21:00:00+03:00", "18:00:00", true},
		// Not a time: left to the caller.
		{"", "", false},
		{"tomorrow", "", false},
		{"25:00:00", "", false},
	} {
		got, ok := NormalizeClock(tc.in)
		if ok != tc.ok || (ok && got != tc.want) {
			t.Errorf("NormalizeClock(%q) = (%q, %v), want (%q, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestNormalizeValueLeavesTheRestAlone(t *testing.T) {
	in := map[string]interface{}{"time": "21:00:00+03:00", "onlyFridays": true}
	out, changed := NormalizeValue(in)
	if !changed {
		t.Fatal("want the clock converted")
	}
	if out["time"] != "18:00:00" {
		t.Errorf("clock not converted: %v", out["time"])
	}
	if out["onlyFridays"] != true {
		t.Errorf("neighbour lost: %v", out)
	}
	// The caller's map is not modified in place.
	if in["time"] != "21:00:00+03:00" {
		t.Errorf("input was mutated: %v", in)
	}
}

func TestNormalizeValueSkipsWhatHasNoClock(t *testing.T) {
	in := map[string]interface{}{"value": 42}
	out, changed := NormalizeValue(in)
	if changed {
		t.Errorf("nothing to convert, got %v", out)
	}
}
