package server_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emepetres/life-ledger/internal/enablebanking"
)

// fakeAppID is the application id the fake provider knows.
const fakeAppID = "11111111-2222-3333-4444-555555555555"

// fakeKey is the application's key pair, generated once: it is slow to make.
var fakeKey = sync.OnceValue(func() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
})

// fakeProvider stands in for Enable Banking: a local HTTP server that answers only
// requests with a valid token. Set its fields before the requests they affect.
type fakeProvider struct {
	*httptest.Server
	// banks is what it lists, by country.
	banks map[string][]string
	// fail, when set, answers every request in place of the normal one.
	fail http.HandlerFunc
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	f := &fakeProvider{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /aspsps", f.listBanks)
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := checkToken(r); err != nil {
			t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
			http.Error(w, `{"error":"UNAUTHORIZED"}`, http.StatusUnauthorized)
			return
		}
		if f.fail != nil {
			f.fail(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

// client is the real client, pointed to the fake.
func (f *fakeProvider) client(t *testing.T) *enablebanking.Client {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(fakeKey())
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	c, err := enablebanking.New(fakeAppID, keyPEM, enablebanking.WithBaseURL(f.URL))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (f *fakeProvider) listBanks(w http.ResponseWriter, r *http.Request) {
	type aspsp struct {
		Name    string `json:"name"`
		Country string `json:"country"`
	}
	list := []aspsp{}
	country := r.URL.Query().Get("country")
	for _, name := range f.banks[country] {
		list = append(list, aspsp{name, country})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"aspsps": list})
}

// checkToken verifies the request's token as the provider's documentation asks for
// it: signed with RS256 by the application's key, and lasting 24 hours at most.
func checkToken(r *http.Request) error {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return errors.New("no bearer token")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return fmt.Errorf("the token has %d parts, want 3", len(parts))
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return fmt.Errorf("signature: %w", err)
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&fakeKey().PublicKey, crypto.SHA256, sum[:], sig); err != nil {
		return fmt.Errorf("signature: %w", err)
	}

	var header struct{ Typ, Alg, Kid string }
	var claims struct {
		Iss, Aud string
		Iat, Exp int64
	}
	for i, v := range []any{&header, &claims} {
		b, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil {
			return fmt.Errorf("part %d: %w", i, err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			return fmt.Errorf("part %d: %w", i, err)
		}
	}
	if header.Typ != "JWT" || header.Alg != "RS256" || header.Kid != fakeAppID {
		return fmt.Errorf("token header %+v", header)
	}
	if claims.Iss != "enablebanking.com" || claims.Aud != "api.enablebanking.com" {
		return fmt.Errorf("token claims %+v", claims)
	}
	now := time.Now().Unix()
	if claims.Iat > now || claims.Exp <= now || claims.Exp-claims.Iat > 24*60*60 {
		return fmt.Errorf("token valid from %d to %d, and now is %d", claims.Iat, claims.Exp, now)
	}
	return nil
}
