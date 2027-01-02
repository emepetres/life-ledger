package main

import (
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/emepetres/life-ledger/internal/download"
	"github.com/emepetres/life-ledger/internal/enablebanking"
	"github.com/emepetres/life-ledger/internal/server"
	"github.com/emepetres/life-ledger/internal/store"
)

// The settings of the bank features (ADR-0017), optional together:
//
//   - LIFELEDGER_BANK_APP_ID — the id of the application registered at the provider.
//   - LIFELEDGER_BANK_KEY_PATH — the file with that application's RSA private key, in
//     PEM format.
//   - LIFELEDGER_PUBLIC_URL — the address the app is reached at, such as
//     https://ledger.carnero.net, for the bank to send Javi back to.
const (
	envBankAppID   = "LIFELEDGER_BANK_APP_ID"
	envBankKeyPath = "LIFELEDGER_BANK_KEY_PATH"
	envPublicURL   = "LIFELEDGER_PUBLIC_URL"
)

// bankOptions turns the bank features on if they are configured, with the downloader
// that works over st: stop it before closing st. If not, it logs why and leaves them
// off, with no downloader: they never stop the app from starting.
func bankOptions(getenv func(string) string, st *store.Store) ([]server.Option, *download.Downloader) {
	client, publicURL, err := bankClient(getenv)
	if err != nil {
		log.Printf("bank features off: %v", err)
		return nil, nil
	}
	log.Printf("bank features on")
	downloads := download.New(st, client, time.Now)
	return []server.Option{server.WithBankProvider(client, publicURL), server.WithDownloads(downloads)}, downloads
}

// bankClient builds the provider's client from the environment, and returns it with
// the app's public address. Its errors never quote a setting, in case the key was pasted into one.
func bankClient(getenv func(string) string) (client *enablebanking.Client, publicURL string, err error) {
	var missing []string
	setting := func(name string) string {
		v := strings.TrimSpace(getenv(name))
		if v == "" {
			missing = append(missing, name)
		}
		return v
	}
	appID, keyPath := setting(envBankAppID), setting(envBankKeyPath)
	publicURL = setting(envPublicURL)
	if len(missing) > 0 {
		return nil, "", fmt.Errorf("not set: %s", strings.Join(missing, ", "))
	}

	if u, err := url.Parse(publicURL); err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, "", fmt.Errorf("%s is not an http or https address", envPublicURL)
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		var pe *fs.PathError
		if errors.As(err, &pe) {
			err = pe.Err // without the path
		}
		return nil, "", fmt.Errorf("reading the file in %s: %w", envBankKeyPath, err)
	}
	client, err = enablebanking.New(appID, keyPEM)
	if err != nil {
		return nil, "", fmt.Errorf("the file in %s: %w", envBankKeyPath, err)
	}
	return client, publicURL, nil
}
