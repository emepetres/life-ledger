package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emepetres/life-ledger/internal/server"
	"github.com/emepetres/life-ledger/internal/store"
)

// startWith builds the app as main does from the bank settings in env, and returns
// it with what it logged.
func startWith(t *testing.T, env map[string]string) (*httptest.Server, string) {
	t.Helper()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	st, err := store.Open(filepath.Join(t.TempDir(), "expenses.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	opts, downloads := bankOptions(func(name string) string { return env[name] }, st)
	if downloads != nil {
		t.Cleanup(downloads.Stop)
	}
	h, err := server.New(st, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	return ts, logged.String()
}

func wantPage(t *testing.T, ts *httptest.Server, path string) string {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET %s: status %d, want 200", path, resp.StatusCode)
	}
	return string(body)
}

func pemOf(t *testing.T, blockType string, der []byte, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der}))
}

// With the bank settings missing, incomplete or wrong, the app says why in its log
// and starts with the bank features off.
func TestStartsWithTheBankFeaturesOff(t *testing.T) {
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	good := pemOf(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(rsaKey), nil)
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	ec := pemOf(t, "PRIVATE KEY", ecDER, err)

	dir := t.TempDir()
	file := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const id, url = "an-app-id", "https://ledger.example"
	goodPath := file("good.pem", good)

	for name, tc := range map[string]struct {
		id, key, url string
		wantLog      []string
	}{
		"nothing set":        {"", "", "", []string{"LIFELEDGER_BANK_APP_ID", "LIFELEDGER_BANK_KEY_PATH", "LIFELEDGER_PUBLIC_URL"}},
		"no application id":  {"", goodPath, url, []string{"LIFELEDGER_BANK_APP_ID"}},
		"no key path":        {id, "", url, []string{"LIFELEDGER_BANK_KEY_PATH"}},
		"no public address":  {id, goodPath, "", []string{"LIFELEDGER_PUBLIC_URL"}},
		"bad public address": {id, goodPath, "ledger.example", []string{"LIFELEDGER_PUBLIC_URL"}},
		"missing key":        {id, filepath.Join(dir, "none.pem"), url, []string{"LIFELEDGER_BANK_KEY_PATH", "no such file"}},
		"key is a directory": {id, dir, url, []string{"LIFELEDGER_BANK_KEY_PATH"}},
		"empty key":          {id, file("empty.pem", ""), url, []string{"empty"}},
		"not a key":          {id, file("text.pem", "SECRET-TEXT"), url, []string{"PEM"}},
		"truncated key":      {id, file("cut.pem", good[:400]), url, []string{"PEM"}},
		"broken key":         {id, file("broken.pem", pemOf(t, "PRIVATE KEY", []byte("SECRET-TEXT"), nil)), url, []string{"RSA"}},
		"another algorithm":  {id, file("ec.pem", ec), url, []string{"RSA"}},
		// The key itself pasted where its path goes.
		"key instead of path": {id, good, url, []string{"LIFELEDGER_BANK_KEY_PATH"}},
	} {
		t.Run(name, func(t *testing.T) {
			ts, logged := startWith(t, map[string]string{
				"LIFELEDGER_BANK_APP_ID":   tc.id,
				"LIFELEDGER_BANK_KEY_PATH": tc.key,
				"LIFELEDGER_PUBLIC_URL":    tc.url,
			})
			for _, want := range append(tc.wantLog, "bank features off") {
				if !strings.Contains(logged, want) {
					t.Errorf("the log should say %q; got: %s", want, logged)
				}
			}
			// Any line of the key's body gives it away.
			for _, secret := range []string{strings.Split(good, "\n")[1], strings.Split(ec, "\n")[1], "SECRET-TEXT"} {
				if strings.Contains(logged, secret) {
					t.Errorf("the log has the key: %s", logged)
				}
			}
			wantPage(t, ts, "/")
			wantPage(t, ts, "/shared")
			if body := wantPage(t, ts, "/settings"); !strings.Contains(body, "Connecting banks is off") {
				t.Errorf("Settings should say that connecting is off; got:\n%s", body)
			}
		})
	}
}

// Both PEM forms of an RSA key turn the bank features on. No page that calls the
// provider is opened: this client points to the real one.
func TestStartsWithTheBankFeaturesOn(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	for name, keyPEM := range map[string]string{
		"PKCS #8": pemOf(t, "PRIVATE KEY", pkcs8, err),
		"PKCS #1": pemOf(t, "RSA PRIVATE KEY", x509.MarshalPKCS1PrivateKey(key), nil),
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "key.pem")
			if err := os.WriteFile(path, []byte(keyPEM), 0o600); err != nil {
				t.Fatal(err)
			}
			ts, logged := startWith(t, map[string]string{
				"LIFELEDGER_BANK_APP_ID":   "an-app-id",
				"LIFELEDGER_BANK_KEY_PATH": path,
				"LIFELEDGER_PUBLIC_URL":    "https://ledger.example/",
			})
			if !strings.Contains(logged, "bank features on") {
				t.Errorf("the log should say that the bank features are on; got: %s", logged)
			}
			wantPage(t, ts, "/")
		})
	}
}
