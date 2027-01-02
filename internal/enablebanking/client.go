// Package enablebanking is a small client for the Enable Banking API, the provider
// that reads Javi's Bank accounts (ADR-0017). It is the only package that knows
// that API. Its errors are safe to log: they never carry a URL, the key, or the
// provider's own words, which may hold bank data.
package enablebanking

import (
	"bytes"
	"context"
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
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	defaultBaseURL = "https://api.enablebanking.com"
	// tokenIssuer and tokenAudience are fixed by the provider.
	tokenIssuer   = "enablebanking.com"
	tokenAudience = "api.enablebanking.com"
	// tokenLife is short, as each request signs its own. The provider allows 24 hours.
	tokenLife = 10 * time.Minute
	// maxResponse bounds how much of an answer is read.
	maxResponse = 16 << 20
)

// Client calls the API as one registered application.
type Client struct {
	appID   string
	key     *rsa.PrivateKey
	baseURL string
	http    *http.Client
}

// Option customises a Client at construction time.
type Option func(*Client)

// WithBaseURL points the client to another address, for tests.
func WithBaseURL(u string) Option {
	return func(c *Client) { c.baseURL = strings.TrimSuffix(u, "/") }
}

// New builds the client of the application appID, whose RSA private key is keyPEM
// (PKCS #8 or PKCS #1). Its errors say nothing of what the key holds.
func New(appID string, keyPEM []byte, opts ...Option) (*Client, error) {
	key, err := parseKey(keyPEM)
	if err != nil {
		return nil, err
	}
	c := &Client{appID: appID, key: key, baseURL: defaultBaseURL, http: &http.Client{}}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

func parseKey(keyPEM []byte) (*rsa.PrivateKey, error) {
	if len(keyPEM) == 0 {
		return nil, errors.New("the private key is empty")
	}
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("the private key is not in PEM format")
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	if parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if key, ok := parsed.(*rsa.PrivateKey); ok {
			return key, nil
		}
	}
	return nil, errors.New("the private key is not a readable RSA key")
}

// CodeNoAccounts is the Code of the Error that says that the application has no linked
// accounts at the bank.
const CodeNoAccounts = "NO_ACCOUNTS_ADDED"

// Error is an answer of the provider other than success.
type Error struct {
	// Status is the HTTP status.
	Status int
	// Code is the provider's error code, such as "ACCESS_DENIED", if it gave one.
	Code string
}

func (e *Error) Error() string {
	return strings.TrimSpace(fmt.Sprintf("the provider answered %d %s", e.Status, e.Code))
}

// Bank is a bank that can be connected. Name and Country together identify it.
type Bank struct {
	Name string `json:"name"`
	// Country is the two-letter code, such as "ES".
	Country string `json:"country"`
	// MaxConsentSeconds is how long a permission can last at most.
	MaxConsentSeconds int64 `json:"maximum_consent_validity"`
}

// Banks lists the banks of a country whose personal accounts can be read.
func (c *Client) Banks(ctx context.Context, country string) ([]Bank, error) {
	var out struct {
		Banks []Bank `json:"aspsps"`
	}
	query := url.Values{"country": {country}, "psu_type": {"personal"}, "service": {"AIS"}}
	if err := c.call(ctx, http.MethodGet, "/aspsps?"+query.Encode(), nil, &out); err != nil {
		return nil, err
	}
	return out.Banks, nil
}

// Authorization is the permission to ask a bank for.
type Authorization struct {
	// Bank and Country identify the bank.
	Bank    string
	Country string
	// ValidUntil is when the permission ends. It cannot go past the bank's
	// MaxConsentSeconds from now.
	ValidUntil time.Time
	// State comes back with the user, to recognise the return.
	State string
	// ReturnURL is where the bank sends the user back. It must be registered at the
	// provider.
	ReturnURL string
}

// StartAuthorization asks for a permission, and returns the address where the user
// signs in to give it. The user comes back to ReturnURL with the query parameters
// state and code, or state and error.
func (c *Client) StartAuthorization(ctx context.Context, a Authorization) (string, error) {
	in := map[string]any{
		"access":       map[string]string{"valid_until": a.ValidUntil.UTC().Format(time.RFC3339)},
		"aspsp":        map[string]string{"name": a.Bank, "country": a.Country},
		"state":        a.State,
		"redirect_url": a.ReturnURL,
		"psu_type":     "personal",
	}
	var out struct {
		URL string `json:"url"`
	}
	if err := c.call(ctx, http.MethodPost, "/auth", in, &out); err != nil {
		return "", err
	}
	if u, err := url.Parse(out.URL); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", errors.New("the provider gave no address to sign in at")
	}
	return out.URL, nil
}

// Session is a permission that was given.
type Session struct {
	ID         string
	ValidUntil time.Time
	// Accounts may be empty: only the ones linked before in the provider's control
	// panel come.
	Accounts []Account
}

// Account is a bank account that a Session can read.
type Account struct {
	// UID names the account in this session. Empty if it cannot be read.
	UID string
	// IdentificationHash is the same for the account in every session.
	IdentificationHash string
	// IBAN has no spaces. Empty if the bank gives none.
	IBAN string
	// Currency is "XXX" for an account with several.
	Currency string
}

// Authorize exchanges the code that the user came back with for a session. A code
// works only once.
func (c *Client) Authorize(ctx context.Context, code string) (Session, error) {
	var out struct {
		SessionID string `json:"session_id"`
		Access    struct {
			ValidUntil time.Time `json:"valid_until"`
		} `json:"access"`
		Accounts []struct {
			UID                string `json:"uid"`
			IdentificationHash string `json:"identification_hash"`
			Currency           string `json:"currency"`
			AccountID          struct {
				IBAN string `json:"iban"`
			} `json:"account_id"`
		} `json:"accounts"`
	}
	if err := c.call(ctx, http.MethodPost, "/sessions", map[string]string{"code": code}, &out); err != nil {
		return Session{}, err
	}
	if out.SessionID == "" || out.Access.ValidUntil.IsZero() {
		return Session{}, errors.New("the provider's session is incomplete")
	}
	session := Session{ID: out.SessionID, ValidUntil: out.Access.ValidUntil}
	for _, a := range out.Accounts {
		if a.IdentificationHash == "" {
			return Session{}, errors.New("the provider gave an account without its identification")
		}
		session.Accounts = append(session.Accounts, Account{
			UID:                a.UID,
			IdentificationHash: a.IdentificationHash,
			IBAN:               strings.ReplaceAll(a.AccountID.IBAN, " ", ""),
			Currency:           a.Currency,
		})
	}
	return session, nil
}

// call sends a request to target, a path with its query, and reads the answer into
// out. in is the body, in JSON, if it is not nil.
func (c *Client) call(ctx context.Context, method, target string, in, out any) error {
	var reqBody io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return errors.New("building the request to the provider")
		}
		reqBody = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+target, reqBody)
	if err != nil {
		return errors.New("building the request to the provider")
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	token, err := c.token(time.Now())
	if err != nil {
		return fmt.Errorf("signing the request to the provider: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("calling the provider: %w", withoutURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return fmt.Errorf("reading the provider's answer: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return &Error{Status: resp.StatusCode, Code: errorCode(body)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		// The cause is left out: it may quote the answer.
		return errors.New("the provider's answer is unreadable")
	}
	return nil
}

// withoutURL drops the URL that http.Client puts in its errors.
func withoutURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

var codePattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// errorCode is the code in an error answer, or "" if it has nothing that looks like
// one.
func errorCode(body []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || !codePattern.MatchString(e.Error) {
		return ""
	}
	return e.Error
}

// token is the JWT that authenticates one request, signed with RS256.
func (c *Client) token(now time.Time) (string, error) {
	header, err := json.Marshal(map[string]string{"typ": "JWT", "alg": "RS256", "kid": c.appID})
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(map[string]any{
		"iss": tokenIssuer,
		"aud": tokenAudience,
		"iat": now.Unix(),
		"exp": now.Add(tokenLife).Unix(),
	})
	if err != nil {
		return "", err
	}
	enc := base64.RawURLEncoding
	signed := enc.EncodeToString(header) + "." + enc.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signed + "." + enc.EncodeToString(sig), nil
}
