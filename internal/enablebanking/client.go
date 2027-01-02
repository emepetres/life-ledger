// Package enablebanking is a small client for the Enable Banking API, the provider
// that reads Javi's Bank accounts (ADR-0017). It is the only package that knows
// that API. Its errors are safe to log: they never carry a URL, the key, or the
// provider's own words, which may hold bank data.
package enablebanking

import (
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
}

// Banks lists the banks of a country whose personal accounts can be read.
func (c *Client) Banks(ctx context.Context, country string) ([]Bank, error) {
	var out struct {
		Banks []Bank `json:"aspsps"`
	}
	query := url.Values{"country": {country}, "psu_type": {"personal"}, "service": {"AIS"}}
	if err := c.get(ctx, "/aspsps", query, &out); err != nil {
		return nil, err
	}
	return out.Banks, nil
}

// get reads path into out.
func (c *Client) get(ctx context.Context, path string, query url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path+"?"+query.Encode(), nil)
	if err != nil {
		return errors.New("building the request to the provider")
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
