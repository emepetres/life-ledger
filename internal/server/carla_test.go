package server_test

import (
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/emepetres/life-ledger/internal/server"
)

// carlaCanReach is every route open to Carla. It is written out again here, apart
// from the server's own list, so that opening one more to her is always a
// deliberate change in two places.
var carlaCanReach = map[string]bool{
	"GET /static/":             true,
	"GET /health":              true,
	"GET /login":               true,
	"POST /login":              true,
	"POST /logout":             true,
	"GET /{$}":                 true, // only to be sent to /shared
	"GET /shared":              true,
	"POST /preview":            true,
	"POST /add":                true,
	"GET /edit/{kind}/{id}":    true,
	"POST /edit/{kind}/{id}":   true,
	"POST /delete/{kind}/{id}": true,
	"GET /payback/{id}":        true,
}

var pathWildcard = regexp.MustCompile(`\{[^}]*\}`)

// Every route that is not on Carla's list answers her with 404, as if it did not
// exist (ADR-0015).
func TestCarlaReachesOnlyTheRoutesOnHerList(t *testing.T) {
	if got := server.CarlaRoutes(); !maps.Equal(got, carlaCanReach) {
		t.Errorf("the server opens to Carla\n%v\nwant\n%v", got, carlaCanReach)
	}

	ts, _ := newTwoUserServer(t)
	carla := as(t, ts, carlaPassword)
	registered := map[string]bool{}
	refused := 0
	for _, pattern := range server.RoutePatterns() {
		registered[pattern] = true
		if carlaCanReach[pattern] {
			continue
		}
		refused++
		method, path, ok := strings.Cut(pattern, " ")
		if !ok {
			t.Errorf("route %q names no method", pattern)
			continue
		}
		path = pathWildcard.ReplaceAllString(strings.TrimSuffix(path, "{$}"), "1")
		if resp, _ := do(t, carla, method, ts, path, url.Values{}); resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s as Carla: status %d, want 404", pattern, resp.StatusCode)
		}
		// Nor may another method tell her that the path exists.
		other := http.MethodPost
		if method == http.MethodPost {
			other = http.MethodGet
		}
		if resp, _ := do(t, carla, other, ts, path, url.Values{}); !carlaCanReach[other+" "+path] && resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s %s as Carla: status %d, want 404", other, path, resp.StatusCode)
		}
	}
	if refused == 0 {
		t.Error("no route was refused: the test checks nothing")
	}
	for pattern := range carlaCanReach {
		if !registered[pattern] {
			t.Errorf("%q is on Carla's list but is not a route", pattern)
		}
	}
}
