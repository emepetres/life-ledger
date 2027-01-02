package main

import (
	"bytes"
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
	"time"
)

// Replaced only by the demo: the fake server, its clock, and no waiting.
var (
	apiURL = "https://api.enablebanking.com"
	now    = time.Now
	sleep  = time.Sleep
)

type client struct {
	appID string
	key   *rsa.PrivateKey
	http  http.Client
}

// apiError is an answer other than 200. Only Code is safe to publish: the
// message may quote the bank.
type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("HTTP %d %s: %s", e.Status, e.Code, e.Message)
}

func isRateLimit(err error) bool {
	var e *apiError
	return errors.As(err, &e) && (e.Status == http.StatusTooManyRequests || e.Code == "ASPSP_RATE_LIMIT_EXCEEDED")
}

var codeShape = regexp.MustCompile(`^[A-Z_]{3,60}$`)

// publicCode reduces an error to something that can be pasted in the issue.
func publicCode(err error) string {
	var e *apiError
	if errors.As(err, &e) {
		if codeShape.MatchString(e.Code) {
			return e.Code
		}
		return fmt.Sprintf("HTTP_%d", e.Status)
	}
	return "NETWORK_OR_DISK"
}

func parseKey(data []byte) (*rsa.PrivateKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("the key file is not in PEM format")
	}
	if k, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return k, nil
	}
	k, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("reading the private key: %w", err)
	}
	rsaKey, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("the private key is not RSA")
	}
	return rsaKey, nil
}

// token signs a JWT valid for one hour (the API allows 24 at most).
func (c *client) token() (string, error) {
	part := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	iat := now().Unix()
	signed := part(map[string]string{"typ": "JWT", "alg": "RS256", "kid": c.appID}) + "." +
		part(map[string]any{"iss": "enablebanking.com", "aud": "api.enablebanking.com", "iat": iat, "exp": iat + 3600})
	sum := sha256.Sum256([]byte(signed))
	sig, err := rsa.SignPKCS1v15(rand.Reader, c.key, crypto.SHA256, sum[:])
	if err != nil {
		return "", err
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// call makes one request and returns the raw body.
func (c *client) call(method, path string, query url.Values, body any, psu map[string]string) ([]byte, error) {
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		payload = bytes.NewReader(b)
	}
	u := apiURL + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequest(method, u, payload)
	if err != nil {
		return nil, err
	}
	tok, err := c.token()
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range psu {
		req.Header.Set(k, v)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		var e struct{ Message, Error string }
		_ = json.Unmarshal(raw, &e)
		return nil, &apiError{res.StatusCode, e.Error, e.Message}
	}
	return raw, nil
}

// get retries twice when the network or the bank fails for a moment. It never
// retries a rate limit, nor any other refusal.
func (c *client) get(path string, query url.Values, psu map[string]string) ([]byte, error) {
	for try := 1; ; try++ {
		raw, err := c.call("GET", path, query, nil, psu)
		var e *apiError
		passing := err != nil && (!errors.As(err, &e) || e.Status >= 500 || e.Status == http.StatusRequestTimeout)
		if !passing || isRateLimit(err) || try == 3 {
			return raw, err
		}
		say("    %v: trying again in %d s", err, 5*try)
		sleep(time.Duration(5*try) * time.Second)
	}
}
