package icons

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTheSetIsWholeAndDrawable(t *testing.T) {
	// A number that only goes up: if a future release drops below it, the
	// packed file was rebuilt from something incomplete.
	load()
	if fail != nil {
		t.Fatalf("the packed set did not open: %v", fail)
	}
	if len(data.Icons) < 7000 {
		t.Fatalf("expected the whole set, got %d icons", len(data.Icons))
	}
	for _, name := range []string{"bed-clock", "mdi:bed-clock", " mdi:bed-clock "} {
		d, ok := Path(name)
		if !ok || !strings.HasPrefix(d, "M") {
			t.Fatalf("%q did not draw: %q", name, d)
		}
	}
	if _, ok := Path("not-an-icon-at-all"); ok {
		t.Fatal("an icon that does not exist was drawn anyway")
	}
}

// Somebody typing a word wants the icon of that word, not the hundred things
// filed beside it.
func TestTheNameItselfComesFirst(t *testing.T) {
	for _, c := range []struct{ query, first string }{
		{"bed", "mdi:bed"},
		{"mdi:bed", "mdi:bed"},
		{"BED", "mdi:bed"},
		{"timer", "mdi:timer"},
		{"bed-clock", "mdi:bed-clock"},
	} {
		got := Search(c.query, 10)
		if len(got) == 0 || got[0] != c.first {
			t.Fatalf("%q: expected %q first, got %v", c.query, c.first, got)
		}
	}
}

func TestSearchKeepsItsPromises(t *testing.T) {
	if got := Search("", 10); got != nil {
		t.Fatalf("an empty query matched %v", got)
	}
	if got := Search("bed", 3); len(got) != 3 {
		t.Fatalf("expected the limit to hold, got %d", len(got))
	}
	// The words an icon answers to beyond its name: "lightbulb" is not in
	// the name of mdi:lamp, but somebody searching for one means the other.
	if got := Search("drink", 50); len(got) < 2 {
		t.Fatalf("expected tags and aliases to count, got %v", got)
	}
}

func TestTheHandlerServesBoth(t *testing.T) {
	h := Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/icons/mdi/bed-clock.svg", nil))
	if rec.Code != 200 {
		t.Fatalf("drawing an icon: got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Fatalf("served as %q", ct)
	}
	if !strings.Contains(rec.Body.String(), `viewBox="0 0 24 24"`) {
		t.Fatalf("not an svg: %q", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/icons/mdi/nothing-like-this.svg", nil))
	if rec.Code != 404 {
		t.Fatalf("an unknown icon answered %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/icons/search?q=bed-clock", nil))
	if !strings.Contains(rec.Body.String(), `"mdi:bed-clock"`) {
		t.Fatalf("search answered %q", rec.Body.String())
	}
}

// The colour lands inside an attribute, so it is escaped rather than trusted.
func TestAColourCannotBreakOutOfTheAttribute(t *testing.T) {
	rec := httptest.NewRecorder()
	h := Handler()
	h.ServeHTTP(rec, httptest.NewRequest("GET", `/icons/mdi/bed-clock.svg?color="><script>x()</script>`, nil))
	if strings.Contains(rec.Body.String(), "<script>") {
		t.Fatalf("the colour was written through: %q", rec.Body.String())
	}
}
