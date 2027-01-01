package server_test

import (
	"io"
	"net/http"
	"regexp"
	"testing"
)

func TestLoginPageShowsTaglineRightUnderHeading(t *testing.T) {
	ts := newGuardedServer(t)
	resp, err := http.Get(ts.URL + "/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	want := regexp.MustCompile(`</h1>\s*<p[^>]*>Trial: one place for every expense\.</p>`)
	if !want.Match(body) {
		t.Errorf("login page has no tagline paragraph right under the main heading:\n%s", body)
	}
}

func TestLoginPageShowsSignInLineRightUnderTagline(t *testing.T) {
	ts := newGuardedServer(t)
	resp, err := http.Get(ts.URL + "/login")
	if err != nil {
		t.Fatalf("GET /login: %v", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}

	want := regexp.MustCompile(`<p[^>]*>Trial: one place for every expense\.</p>\s*<p[^>]*>Trial: sign in to continue\.</p>`)
	if !want.Match(body) {
		t.Errorf("login page has no sign-in paragraph right under the tagline:\n%s", body)
	}
}
