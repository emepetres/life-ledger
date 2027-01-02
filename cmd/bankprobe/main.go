// PROTOTYPE for issue #214, never to be merged.
//
// Command bankprobe finds out what Javi's banks really return through Enable
// Banking: how much history, and which fields identify a movement. It touches
// neither the app nor its database. Steps for Javi are in README.md.
package main

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

const usage = `bankprobe: what do Javi's banks return through Enable Banking? (prototype, #214)

  setup -key FILE.pem [-redirect URL]   save the credentials and check them
  connect [-bank NAME]                  sign in at a bank and download all its history at once
  fetch [-bank NAME] [-history]         download the last 90 days again, or all the history
  compare [-names]                      print the report, which is safe to publish
  demo [-keep]                          run all of it against a fake bank with made-up data

Every command except demo accepts -dir FOLDER (default: bankprobe-data in your home folder).
`

var stdin = bufio.NewReader(os.Stdin)

func say(format string, args ...any) { fmt.Printf(format+"\n", args...) }

// ask is replaced by the demo, which has nobody to type.
var ask = func(prompt string) (string, error) {
	fmt.Print(prompt)
	line, err := stdin.ReadString('\n')
	if err != nil && line == "" {
		return "", errors.New("nothing was typed")
	}
	return strings.TrimSpace(line), nil
}

func main() {
	if len(os.Args) < 2 {
		fmt.Print(usage)
		os.Exit(2)
	}
	home, _ := os.UserHomeDir()
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	fs.StringVar(&dataDir, "dir", filepath.Join(home, "bankprobe-data"), "folder for the key, the sessions and the downloads")
	key := fs.String("key", "", "private key file of the application")
	app := fs.String("app", "", "application ID, if it is not in the name of the key file")
	redirect := fs.String("redirect", "https://localhost/bankprobe", "redirect URL registered in the application")
	bank := fs.String("bank", "", "name of the bank, as listed by connect")
	history := fs.Bool("history", false, "ask for all the history, not for the last 90 days")
	names := fs.Bool("names", false, "show the names of the banks in the report")
	keep := fs.Bool("keep", false, "keep the made-up downloads of the demo")
	_ = fs.Parse(os.Args[2:])

	var err error
	switch os.Args[1] {
	case "setup":
		err = setup(*key, *app, *redirect)
	case "connect":
		err = connect(*bank)
	case "fetch":
		err = fetch(*bank, *history)
	case "compare":
		err = compare(*names)
	case "demo":
		err = demo(*keep)
	default:
		fmt.Print(usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

var uuid = regexp.MustCompile(`[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}`)

func setup(keyFile, appID, redirect string) error {
	if appID == "" {
		appID = uuid.FindString(filepath.Base(keyFile))
	}
	if keyFile == "" || appID == "" {
		return errors.New("give -key FILE.pem, and -app ID if the file is not named after the application ID")
	}
	pemData, err := os.ReadFile(keyFile)
	if err != nil {
		return err
	}
	if _, err := parseKey(pemData); err != nil {
		return err
	}
	if err := prepareDir(); err != nil {
		return err
	}
	if err := save(filepath.Join(dataDir, "key.pem"), pemData); err != nil {
		return err
	}
	if err := saveJSON(filepath.Join(dataDir, "config.json"), config{appID, redirect}); err != nil {
		return err
	}
	say("Credentials saved in %s", dataDir)
	c, cfg, err := open()
	if err != nil {
		return err
	}
	if err := checkApp(c, cfg); err != nil {
		return err
	}
	say("Ready. You can delete the original key file, %s", keyFile)
	return nil
}

func open() (*client, config, error) {
	var cfg config
	if err := prepareDir(); err != nil {
		return nil, cfg, err
	}
	if err := loadJSON(filepath.Join(dataDir, "config.json"), &cfg); err != nil {
		return nil, cfg, fmt.Errorf("run setup first: %w", err)
	}
	pemData, err := os.ReadFile(filepath.Join(dataDir, "key.pem"))
	if err != nil {
		return nil, cfg, err
	}
	key, err := parseKey(pemData)
	if err != nil {
		return nil, cfg, err
	}
	c := &client{appID: cfg.AppID, key: key}
	c.http.Timeout = 3 * time.Minute // some banks are slow to return a long history
	return c, cfg, nil
}

// checkApp finds configuration mistakes before the sign-in, since the history
// may be open only for an hour after it.
func checkApp(c *client, cfg config) error {
	raw, err := c.get("/application", nil, nil)
	if err != nil {
		return fmt.Errorf("Enable Banking refused the credentials: %w", err)
	}
	var app struct {
		Active       bool     `json:"active"`
		Environment  string   `json:"environment"`
		RedirectURLs []string `json:"redirect_urls"`
	}
	if err := json.Unmarshal(raw, &app); err != nil {
		return err
	}
	say("Enable Banking accepts the key. Environment: %s, active: %v", app.Environment, app.Active)
	if !app.Active {
		return errors.New("the application is not active: link your accounts to it in the control panel")
	}
	for _, u := range app.RedirectURLs {
		if u == cfg.RedirectURL {
			return nil
		}
	}
	return fmt.Errorf("the redirect URL %s is not registered in the application: register it, or run setup again with -redirect", cfg.RedirectURL)
}

type aspsp struct {
	Name            string   `json:"name"`
	Country         string   `json:"country"`
	MaxConsent      int64    `json:"maximum_consent_validity"`
	Beta            bool     `json:"beta"`
	RequiredHeaders []string `json:"required_psu_headers"`
}

type session struct {
	ID       string    `json:"session_id"`
	Accounts []account `json:"accounts"`
}

type account struct {
	UID  string `json:"uid"`
	Hash string `json:"identification_hash"`
	Type string `json:"cash_account_type"`
}

func connect(bankName string) error {
	c, cfg, err := open()
	if err != nil {
		return err
	}
	if err := checkApp(c, cfg); err != nil {
		return err
	}
	bank, rawBank, err := chooseBank(c, bankName)
	if err != nil {
		return err
	}
	psu, err := psuHeaders(bank)
	if err != nil {
		return err
	}

	// A minute less than the maximum, in case the clocks differ.
	validity := time.Duration(bank.MaxConsent)*time.Second - time.Minute
	if bank.MaxConsent <= 0 {
		validity = 90 * 24 * time.Hour
	}
	nonce := make([]byte, 16)
	_, _ = rand.Read(nonce)
	state := hex.EncodeToString(nonce)
	raw, err := c.call("POST", "/auth", nil, map[string]any{
		"access":       map[string]any{"valid_until": now().Add(validity).UTC().Format(time.RFC3339)},
		"aspsp":        map[string]string{"name": bank.Name, "country": bank.Country},
		"state":        state,
		"redirect_url": cfg.RedirectURL,
		"psu_type":     "personal",
	}, nil)
	if err != nil {
		return err
	}
	var auth struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(raw, &auth); err != nil {
		return err
	}
	say("\nOpen this link in your browser and sign in at the bank:\n\n%s\n", auth.URL)
	say("At the end the browser opens an address starting with %s", cfg.RedirectURL)
	say("The page will not load, and that is expected. Copy the whole address from the address bar.")
	code, err := askCode(state)
	if err != nil {
		return err
	}
	raw, err = c.call("POST", "/sessions", nil, map[string]string{"code": code}, nil)
	if err != nil {
		return fmt.Errorf("creating the session: %w", err)
	}
	signedIn := now()
	r := run{Command: "connect", Bank: bank.Name, At: signedIn, SignedInAt: signedIn, Strategy: "longest", PSUPresent: len(psu) > 0}
	dir, err := newRun(r)
	if err != nil {
		return err
	}
	r.SessionRun = filepath.Base(dir)
	if err := errors.Join(save(filepath.Join(dir, "session.json"), raw), save(filepath.Join(dir, "bank.json"), rawBank)); err != nil {
		return err
	}
	var s session
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	if len(s.Accounts) == 0 {
		return errors.New("the bank returned no accounts: link them to the application in the control panel, then connect again")
	}
	say("\nSigned in: %d account(s). Downloading all the history now.", len(s.Accounts))
	err = download(c, dir, r, s.Accounts, psu)
	if err != nil {
		return fmt.Errorf("%w\nWhat arrived is saved. The history may close an hour after signing in, so if it is not complete run this before then, unless the error is a rate limit:\n  bankprobe fetch -history -bank %q", err, bank.Name)
	}
	if err := secondTry(c, dir, r, s.Accounts, psu); err != nil {
		say("The second try failed, but the first download is complete and safe: %v", err)
	}
	say("\nDone, saved in %s\nKeep that folder: it may be the only copy of early 2026.", dir)
	return nil
}

// secondTry asks again from 2026-01-01 for the accounts whose history starts
// later: without a date, Enable Banking guesses where to start.
func secondTry(c *client, dir string, r run, accounts []account, psu map[string]string) error {
	const wanted = "2026-01-01"
	late := map[string]bool{}
	for _, d := range loadRun(dir) {
		if first, _ := span(d.txs); first > wanted || first == "" {
			late[d.Hash] = true
		}
	}
	var again []account
	for _, a := range accounts {
		if late[a.Hash] && a.UID != "" {
			again = append(again, a)
		}
	}
	if len(again) == 0 {
		return nil
	}
	say("\n%d account(s) start after %s: asking once more, from that date.", len(again), wanted)
	r.Command, r.DateFrom, r.At = "connect-from", wanted, now()
	dir, err := newRun(r)
	if err != nil {
		return err
	}
	return download(c, dir, r, again, psu)
}

func chooseBank(c *client, name string) (aspsp, []byte, error) {
	var none aspsp
	raw, err := c.get("/aspsps", url.Values{"country": {"ES"}, "psu_type": {"personal"}, "service": {"AIS"}}, nil)
	if err != nil {
		return none, nil, err
	}
	var list struct {
		Banks []json.RawMessage `json:"aspsps"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return none, nil, err
	}
	banks := make([]aspsp, len(list.Banks))
	for i, b := range list.Banks {
		if err := json.Unmarshal(b, &banks[i]); err != nil {
			return none, nil, err
		}
		if strings.EqualFold(banks[i].Name, name) {
			return banks[i], b, nil
		}
	}
	if name != "" {
		say("There is no Spanish bank called %q. These are the ones available:", name)
	}
	for i, b := range banks {
		beta := ""
		if b.Beta {
			beta = ", beta"
		}
		say("%4d  %s (consent up to %d days%s)", i+1, b.Name, b.MaxConsent/86400, beta)
	}
	answer, err := ask("Number of the bank: ")
	if err != nil {
		return none, nil, err
	}
	n, err := strconv.Atoi(answer)
	if err != nil || n < 1 || n > len(banks) {
		return none, nil, fmt.Errorf("%q is not a number of the list", answer)
	}
	return banks[n-1], list.Banks[n-1], nil
}

// psuHeaders tells the bank that the user is present, which lifts the limit of
// about 4 downloads a day. The address is not saved.
func psuHeaders(bank aspsp) (map[string]string, error) {
	say("\nYour public IP address tells the bank that you are present, so that its daily limit does not cut the history short.")
	ip, err := ask("Public IP address (Enter to go without it): ")
	if err != nil || ip == "" {
		return nil, err
	}
	if net.ParseIP(ip) == nil {
		return nil, fmt.Errorf("%q is not an IP address", ip)
	}
	h := map[string]string{
		"Psu-Ip-Address":      ip,
		"Psu-User-Agent":      "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:140.0) Gecko/20100101 Firefox/140.0",
		"Psu-Accept":          "application/json",
		"Psu-Accept-Language": "es-ES",
		"Psu-Accept-Charset":  "utf-8",
		"Psu-Accept-Encoding": "gzip",
	}
	for _, need := range bank.RequiredHeaders {
		found := false
		for have := range h {
			found = found || strings.EqualFold(have, need)
		}
		if !found {
			say("This bank also wants %s, which this tool cannot give: going without any of them.", need)
			return nil, nil
		}
	}
	return h, nil
}

func askCode(state string) (string, error) {
	for range 5 {
		text, err := ask("\nPaste the address here: ")
		if err != nil {
			return "", err
		}
		u, err := url.Parse(text)
		if err != nil {
			say("That is not a web address.")
			continue
		}
		q := u.Query()
		switch {
		case q.Get("state") != state:
			say("The state of that address does not match this sign-in, so it is refused. Is it from an earlier try?")
		case q.Get("error") != "":
			return "", fmt.Errorf("the bank did not authorise it: %s %s", q.Get("error"), q.Get("error_description"))
		case q.Get("code") == "":
			say("That address has no code.")
		default:
			return q.Get("code"), nil
		}
	}
	return "", errors.New("no valid address after 5 tries")
}

func fetch(bankName string, history bool) error {
	c, _, err := open()
	if err != nil {
		return err
	}
	// The newest sign-in of each bank: a new one can cancel the earlier ones.
	latest := map[string]string{}
	done := map[string]bool{}
	for _, dir := range runDirs() {
		if _, err := os.Stat(filepath.Join(dir, "session.json")); err == nil {
			var r run
			if err := loadJSON(filepath.Join(dir, "run.json"), &r); err != nil {
				return err
			}
			latest[r.Bank] = dir
		}
		for _, d := range loadRun(dir) {
			done[d.Hash] = done[d.Hash] || d.Complete && d.Strategy == "longest"
		}
	}
	var banks []string
	for b := range latest {
		if bankName == "" || strings.EqualFold(b, bankName) {
			banks = append(banks, b)
		}
	}
	if len(banks) == 0 {
		return errors.New("no saved session for that: run connect first")
	}
	sort.Strings(banks)
	var failed error
	for _, b := range banks {
		var r run
		var s session
		if err := errors.Join(loadJSON(filepath.Join(latest[b], "run.json"), &r), loadJSON(filepath.Join(latest[b], "session.json"), &s)); err != nil {
			return err
		}
		r.Command, r.At, r.PSUPresent = "fetch", now(), false
		if history {
			r.Command, r.Strategy, r.DateFrom = "fetch-history", "longest", ""
		} else {
			r.Strategy, r.DateFrom = "default", now().UTC().AddDate(0, 0, -90).Format(time.DateOnly)
		}
		say("%s, signed in %s ago:", b, now().Sub(r.SignedInAt).Round(time.Minute))
		// First the accounts that never got their whole history, in case the
		// bank stops us.
		sort.SliceStable(s.Accounts, func(i, j int) bool { return !done[s.Accounts[i].Hash] && done[s.Accounts[j].Hash] })
		dir, err := newRun(r)
		if err != nil {
			return err
		}
		if err := download(c, dir, r, s.Accounts, nil); err != nil {
			say("  %v", err)
			failed = errors.Join(failed, fmt.Errorf("%s was not downloaded completely", b))
		} else {
			say("  saved in %s", dir)
		}
	}
	return failed
}

// download saves the movements of every account. An account that fails does not
// stop the others, except for a rate limit, which stops the whole bank.
func download(c *client, dir string, r run, accounts []account, psu map[string]string) error {
	var failed error
	for i, a := range accounts {
		folder := filepath.Join(dir, fmt.Sprintf("account-%02d", i+1))
		res := result{Hash: a.Hash, Type: a.Type}
		if a.UID == "" {
			res.Error = "NO_ACCOUNT_ID"
			say("  account %d: the bank does not let its movements be read", i+1)
			if err := saveJSON(filepath.Join(folder, "result.json"), res); err != nil {
				return err
			}
			continue
		}
		if err := saveJSON(filepath.Join(folder, "result.json"), res); err != nil {
			return err
		}
		n, err := pages(c, folder, r, a, psu, &res)
		res.Complete = err == nil
		if err != nil {
			res.Error = publicCode(err)
			failed = errors.Join(failed, fmt.Errorf("account %d: %w", i+1, err))
		}
		say("  account %d (%s): %d movements in %d pages, complete: %v", i+1, a.Type, n, res.Pages, res.Complete)
		if err := saveJSON(filepath.Join(folder, "result.json"), res); err != nil {
			return err
		}
		if isRateLimit(err) {
			return fmt.Errorf("%w\nThe bank's limit was reached, so nothing more was asked. Wait at least 6 hours", failed)
		}
	}
	return failed
}

func pages(c *client, folder string, r run, a account, psu map[string]string, res *result) (int, error) {
	q := url.Values{"strategy": {r.Strategy}, "transaction_status": {"BOOK"}}
	if r.DateFrom != "" {
		q.Set("date_from", r.DateFrom)
	}
	total, seen := 0, map[string]int{}
	for {
		raw, err := c.get("/accounts/"+url.PathEscape(a.UID)+"/transactions", q, psu)
		if err != nil {
			return total, err
		}
		res.Pages++
		if err := save(filepath.Join(folder, fmt.Sprintf("page-%04d.json", res.Pages)), raw); err != nil {
			return total, err
		}
		var page struct {
			Transactions []json.RawMessage `json:"transactions"`
			Next         string            `json:"continuation_key"`
		}
		if err := json.Unmarshal(raw, &page); err != nil {
			return total, err
		}
		total += len(page.Transactions)
		if page.Next == "" {
			return total, nil
		}
		// An empty page is normal, but the same key for ever is not.
		if seen[page.Next]++; seen[page.Next] > 3 {
			return total, &apiError{Code: "CONTINUATION_KEY_REPEATED", Message: "the bank keeps returning the same page"}
		}
		q.Set("continuation_key", page.Next)
	}
}
