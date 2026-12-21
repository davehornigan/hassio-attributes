// Package icons serves Material Design Icons out of the binary.
//
// The page used to reach api.iconify.design for both the search and every
// image, which meant the editor only worked where that host was reachable —
// a poor bargain for a service whose whole point is running inside somebody's
// house. The set ships with the binary instead: one gzipped file holding
// every icon's path data and the words it answers to.
package icons

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"

	_ "embed"
)

//go:embed data/mdi.json.gz
var packed []byte

type set struct {
	// Icons maps a name to the single path that draws it, in a 24×24 box.
	Icons map[string]string `json:"icons"`
	// Terms maps a name to the other words it answers to: what it used to be
	// called, and the categories it was filed under.
	Terms map[string][]string `json:"terms"`
}

var (
	once  sync.Once
	data  set
	names []string
	fail  error
)

// load unpacks the set once, on the first request rather than at startup: a
// service with the page disabled should not pay for it.
func load() {
	once.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(packed))
		if err != nil {
			fail = err
			return
		}
		defer zr.Close()
		if err := json.NewDecoder(zr).Decode(&data); err != nil {
			fail = err
			return
		}
		names = make([]string, 0, len(data.Icons))
		for name := range data.Icons {
			names = append(names, name)
		}
		sort.Strings(names)
	})
}

// Path returns the path data for one icon. The mdi: prefix is optional, so
// what is stored on an attribute and what a person types both work.
func Path(name string) (string, bool) {
	load()
	if fail != nil {
		return "", false
	}
	d, ok := data.Icons[strings.TrimPrefix(strings.TrimSpace(name), "mdi:")]
	return d, ok
}

// Search finds icons by name first and by their other words second, because
// somebody typing "bed" wants mdi:bed before the things merely filed under
// furniture. Within a tier the shorter name wins: it is the plainer icon.
func Search(query string, limit int) []string {
	load()
	if fail != nil {
		return nil
	}
	q := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(query), "mdi:")))
	if q == "" {
		return nil
	}

	var exact, prefix, inside, byTerm []string
	for _, name := range names {
		switch {
		case name == q:
			exact = append(exact, name)
		case strings.HasPrefix(name, q):
			prefix = append(prefix, name)
		case strings.Contains(name, q):
			inside = append(inside, name)
		default:
			for _, term := range data.Terms[name] {
				if strings.Contains(strings.ToLower(term), q) {
					byTerm = append(byTerm, name)
					break
				}
			}
		}
	}

	byLength := func(s []string) {
		sort.SliceStable(s, func(i, j int) bool { return len(s[i]) < len(s[j]) })
	}
	byLength(prefix)
	byLength(inside)
	byLength(byTerm)

	out := make([]string, 0, limit)
	for _, tier := range [][]string{exact, prefix, inside, byTerm} {
		for _, name := range tier {
			if len(out) == limit {
				return out
			}
			out = append(out, "mdi:"+name)
		}
	}
	return out
}

// Handler serves the search and the images themselves.
func Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/icons/search", search)
	mux.HandleFunc("/icons/mdi/", draw)
	return mux
}

func search(w http.ResponseWriter, r *http.Request) {
	limit := 36
	if n, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && n > 0 && n <= 200 {
		limit = n
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"icons": Search(r.URL.Query().Get("q"), limit),
	})
}

func draw(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/icons/mdi/"), ".svg")
	d, ok := Path(name)
	if !ok {
		http.NotFound(w, r)
		return
	}

	// A colour that reads on either theme, unless the page asks for another.
	// Escaped rather than trusted: it lands inside an attribute.
	colour := r.URL.Query().Get("color")
	if colour == "" {
		colour = "#888888"
	}

	w.Header().Set("Content-Type", "image/svg+xml")
	// The drawing of an icon never changes; only which icon is asked for.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	fmt.Fprintf(w,
		`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" width="24" height="24"><path fill="%s" d="%s"/></svg>`,
		html.EscapeString(colour), html.EscapeString(d))
}
