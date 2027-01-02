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
	// validity is the longest permission of each bank, in seconds; 180 days if it is
	// not here.
	validity map[string]int64
	// fail, when set, answers every request in place of the normal one.
	fail http.HandlerFunc

	mu sync.Mutex
	// auths are the sign-ins it was asked to start.
	auths []fakeAuth
	// codes are the ones it accepts, once each, with the accounts they give.
	codes map[string][]fakeAccount
	// sessions counts the codes exchanged, to name each session.
	sessions int
}

// fakeAuth is the request to start a sign-in, as the provider documents it.
type fakeAuth struct {
	Access struct {
		ValidUntil time.Time `json:"valid_until"`
	} `json:"access"`
	ASPSP struct {
		Name    string `json:"name"`
		Country string `json:"country"`
	} `json:"aspsp"`
	State       string `json:"state"`
	RedirectURL string `json:"redirect_url"`
	PSUType     string `json:"psu_type"`
}

// fakeAccount is a Bank account that the fake gives after signing in.
type fakeAccount struct {
	hash, iban, holder, currency string
}

// fakeDefaultValidity is 180 days.
const fakeDefaultValidity = 180 * 24 * 60 * 60

func (f *fakeProvider) validityOf(bank string) int64 {
	if v, ok := f.validity[bank]; ok {
		return v
	}
	return fakeDefaultValidity
}

// startAuth answers POST /auth with the address of the bank's sign-in page.
func (f *fakeProvider) startAuth(w http.ResponseWriter, r *http.Request) {
	var a fakeAuth
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil || a.State == "" || a.PSUType != "personal" {
		fakeError(w, http.StatusUnprocessableEntity, "WRONG_REQUEST_PARAMETERS")
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auths = append(f.auths, a)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"url": f.URL + "/signin", "authorization_id": "an-id"})
}

// lastAuth is the last sign-in it was asked to start.
func (f *fakeProvider) lastAuth(t *testing.T) fakeAuth {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.auths) == 0 {
		t.Fatal("the provider was not asked to start a sign-in")
	}
	return f.auths[len(f.auths)-1]
}

// allow makes the fake accept code once, and give accounts for it.
func (f *fakeProvider) allow(code string, accounts ...fakeAccount) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.codes == nil {
		f.codes = map[string][]fakeAccount{}
	}
	f.codes[code] = accounts
}

// authorize answers POST /sessions: it exchanges a code for a session.
func (f *fakeProvider) authorize(w http.ResponseWriter, r *http.Request) {
	var in struct{ Code string }
	_ = json.NewDecoder(r.Body).Decode(&in)
	f.mu.Lock()
	defer f.mu.Unlock()
	accounts, ok := f.codes[in.Code]
	if !ok {
		fakeError(w, http.StatusUnprocessableEntity, "WRONG_AUTHORIZATION_CODE")
		return
	}
	delete(f.codes, in.Code)
	f.sessions++
	list := []map[string]any{}
	for _, a := range accounts {
		acc := map[string]any{
			"uid": fmt.Sprintf("uid-%d-%s", f.sessions, a.hash), "identification_hash": a.hash,
			"name": a.holder, "currency": a.currency, "cash_account_type": "CACC",
		}
		if a.iban != "" {
			acc["account_id"] = map[string]string{"iban": a.iban}
		}
		list = append(list, acc)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"session_id": fmt.Sprintf("session-%d", f.sessions),
		"accounts":   list,
		"access":     map[string]any{"valid_until": f.auths[len(f.auths)-1].Access.ValidUntil},
	})
}

func fakeError(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	f := &fakeProvider{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /aspsps", f.listBanks)
	mux.HandleFunc("POST /auth", f.startAuth)
	mux.HandleFunc("POST /sessions", f.authorize)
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
		Name     string `json:"name"`
		Country  string `json:"country"`
		Validity int64  `json:"maximum_consent_validity"`
	}
	list := []aspsp{}
	country := r.URL.Query().Get("country")
	for _, name := range f.banks[country] {
		list = append(list, aspsp{name, country, f.validityOf(name)})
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
