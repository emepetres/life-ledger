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
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The demo runs the real commands against a fake Enable Banking with made-up
// banks. The fake knows which movement is which, so the numbers of the report,
// which are worked out without knowing it, can be checked.

const demoApp = "00000000-0000-4000-8000-000000000214"

type fakeTx struct {
	id, text, sign string
	day            time.Time
	cents, mcc     int
	visible        time.Time // when the bank starts to report it
	contract       string
}

type fakeBank struct {
	name    string
	headers []string
	txs     []fakeTx
	// how this bank misbehaves
	ref            func(f *fake, t fakeTx, posInDay int) string
	shortAfterHour bool // only 90 days an hour after signing in
	needsFrom      bool // without date_from, it guesses a short history
	textChanges    bool // rewrites the spaces of some texts after connecting again
	limitAt        int  // refuses the download with this number, on its 2nd page
	downloads      int
	sessions       int
}

type fake struct {
	clock     time.Time
	key       *rsa.PublicKey
	banks     []*fakeBank
	redirect  string
	state     string
	signing   *fakeBank
	signedIn  map[string]time.Time // by account uid
	owner     map[string]*fakeBank
	truth     map[[32]byte][]string
	afterStop int // requests to a bank after it refused one
	stopped   *fakeBank
	problems  []string
}

func (f *fake) fail(w http.ResponseWriter, status int, code string) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"code": status, "error": code, "message": "made-up error"})
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := f.checkToken(r.Header.Get("Authorization")); err != nil {
		f.problems = append(f.problems, err.Error())
		f.fail(w, 401, "UNAUTHORIZED_ACCESS")
		return
	}
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	switch {
	case r.URL.Path == "/application":
		reply(map[string]any{"active": true, "environment": "PRODUCTION", "redirect_urls": []string{f.redirect}})
	case r.URL.Path == "/aspsps":
		var list []any
		for _, b := range f.banks {
			list = append(list, map[string]any{"name": b.name, "country": "ES", "maximum_consent_validity": 180 * 86400, "required_psu_headers": b.headers})
		}
		reply(map[string]any{"aspsps": list})
	case r.URL.Path == "/auth":
		var body struct {
			State string
			ASPSP struct{ Name string }
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.state = body.State
		for _, b := range f.banks {
			if b.name == body.ASPSP.Name {
				f.signing = b
			}
		}
		reply(map[string]any{"url": "https://fake.invalid/sign-in"})
	case r.URL.Path == "/sessions":
		b := f.signing
		b.sessions++
		uid := fmt.Sprintf("uid-%s-%d", unsafeName.ReplaceAllString(b.name, ""), b.sessions)
		f.signedIn[uid], f.owner[uid] = f.clock, b
		reply(map[string]any{"session_id": "s", "accounts": []any{map[string]any{"uid": uid, "identification_hash": "hash-" + b.name, "cash_account_type": "CACC"}}})
	default:
		f.transactions(w, r, strings.Split(r.URL.Path, "/")[2])
	}
}

func (f *fake) transactions(w http.ResponseWriter, r *http.Request, uid string) {
	b, q := f.owner[uid], r.URL.Query()
	if f.stopped == b {
		f.afterStop++
	}
	if q.Get("transaction_status") != "BOOK" {
		f.problems = append(f.problems, "asked for movements that are not booked")
	}
	page, _ := strconv.Atoi(q.Get("continuation_key"))
	if page == 0 {
		b.downloads++
	}
	if b.downloads == b.limitAt && page == 2 {
		f.stopped = b
		f.fail(w, 429, "ASPSP_RATE_LIMIT_EXCEEDED")
		return
	}
	if r.Header.Get("Psu-Ip-Address") != "" && r.Header.Get("Psu-User-Agent") == "" {
		f.fail(w, 422, "PSU_HEADER_NOT_PROVIDED")
		return
	}
	from := f.clock.AddDate(-2, 0, 0)
	if q.Get("date_from") != "" {
		from, _ = time.Parse(time.DateOnly, q.Get("date_from"))
	} else if b.needsFrom {
		from = f.clock.AddDate(0, -5, 0)
	}
	if limit := f.clock.AddDate(0, 0, -90); b.shortAfterHour && f.clock.Sub(f.signedIn[uid]) > time.Hour && from.Before(limit) {
		from = limit.Truncate(24 * time.Hour)
	}
	var rows []any
	var ids []string
	pos := map[time.Time]int{}
	// newest first, and the late ones first within their day
	list := append([]fakeTx{}, b.txs...)
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].day.Equal(list[j].day) {
			return list[i].day.After(list[j].day)
		}
		return list[i].visible.After(list[j].visible)
	})
	for i, t := range list {
		if t.visible.After(f.clock) || t.day.Before(from.Truncate(24*time.Hour)) {
			continue
		}
		pos[t.day]++
		text := t.text
		if b.textChanges && b.sessions > 1 && i%9 == 0 {
			text = strings.Replace(text, " ", "  ", 1)
		}
		m := map[string]any{
			"entry_reference": nil, "status": "BOOK", "booking_date": t.day.Format(time.DateOnly), "value_date": t.day.Format(time.DateOnly),
			"transaction_amount":     map[string]any{"amount": fmt.Sprintf("%d.%02d", t.cents/100, t.cents%100), "currency": "EUR"},
			"credit_debit_indicator": t.sign, "remittance_information": []string{text},
			"transaction_id": fmt.Sprintf("t-%d-%d", b.downloads, i),
		}
		if ref := b.ref(f, t, pos[t.day]); ref != "" {
			m["entry_reference"] = ref
		}
		if t.mcc != 0 {
			m["merchant_category_code"] = strconv.Itoa(t.mcc)
		}
		rows, ids = append(rows, m), append(ids, t.id)
	}
	// Pages of 50, and the second one is empty although there are more.
	const size = 50
	start := page * size
	if page > 1 {
		start = (page - 1) * size
	}
	end := min(start+size, len(rows))
	if page == 1 {
		end = start
	}
	start = min(start, end)
	out := map[string]any{"transactions": append([]any{}, rows[start:end]...), "continuation_key": nil}
	if page < 2 && len(rows) > size || end < len(rows) && page >= 1 {
		out["continuation_key"] = strconv.Itoa(page + 1)
	}
	raw, _ := json.Marshal(out)
	f.truth[sha256.Sum256(raw)] = ids[start:end]
	_, _ = w.Write(raw)
}

func (f *fake) checkToken(header string) error {
	parts := strings.Split(strings.TrimPrefix(header, "Bearer "), ".")
	if len(parts) != 3 {
		return errors.New("no token")
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	if err := rsa.VerifyPKCS1v15(f.key, crypto.SHA256, sum[:], sig); err != nil {
		return err
	}
	head, _ := base64.RawURLEncoding.DecodeString(parts[0])
	body, _ := base64.RawURLEncoding.DecodeString(parts[1])
	var h, b map[string]any
	_ = json.Unmarshal(head, &h)
	_ = json.Unmarshal(body, &b)
	if h["kid"] != demoApp || h["alg"] != "RS256" || b["aud"] != "api.enablebanking.com" || b["exp"].(float64)-b["iat"].(float64) > 86400 {
		return errors.New("wrong token contents")
	}
	return nil
}

// madeUp invents 18 months of movements up to the day after the start: every
// day a bus ticket, which on Mondays is paid twice, plus shops, a payroll and a
// fee each month. Three movements reach the bank's list a day late.
func madeUp(start time.Time) []fakeTx {
	var out []fakeTx
	today := start.Truncate(24 * time.Hour)
	shops := []string{"SUPERMERCADO EJEMPLO", "CAFETERIA INVENTADA", "LIBRERIA FICTICIA"}
	add := func(day time.Time, text, sign string, cents, mcc int, contract string) {
		visible := day.Add(6 * time.Hour)
		if day.After(today.AddDate(0, 0, -4)) && strings.Contains(text, "LIBRERIA") {
			visible = start.Add(25 * time.Hour) // late
		}
		out = append(out, fakeTx{id: strconv.Itoa(len(out)), day: day, text: text, sign: sign, cents: cents, mcc: mcc, visible: visible, contract: contract})
	}
	n := 0
	for d := today.AddDate(0, -18, 0); !d.After(today.AddDate(0, 0, 1)); d = d.AddDate(0, 0, 1) {
		n++
		add(d, "COMPRA TARJ BUS EJEMPLO", "DBIT", 150, 4111, "")
		if d.Weekday() == time.Monday {
			add(d, "COMPRA TARJ BUS EJEMPLO", "DBIT", 150, 4111, "")
		}
		add(d, "COMPRA TARJ "+shops[n%3], "DBIT", 500+(n*137)%9000, 5411, "")
		if d.After(today.AddDate(0, 0, -4)) {
			add(d, "COMPRA TARJ LIBRERIA FICTICIA", "DBIT", 1900+n%7, 5942, "")
		}
		if d.Day() == 3 {
			add(d, "RECIBO GIMNASIO INVENTADO", "DBIT", 3000, 0, "CONTRATO-1")
			add(d, "NOMINA EMPRESA FICTICIA", "CRDT", 150000, 0, "")
		}
	}
	return out
}

func demo(keep bool) error {
	dir, err := os.MkdirTemp("", "bankprobe-demo-")
	if err != nil {
		return err
	}
	if keep {
		defer say("The made-up downloads are in %s", dir)
	} else {
		defer os.RemoveAll(dir)
	}
	dataDir = filepath.Join(dir, "data")
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	start := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	stable := func(_ *fake, t fakeTx, _ int) string { return "REF" + t.id }
	f := &fake{clock: start, key: &key.PublicKey, redirect: "https://localhost/bankprobe",
		signedIn: map[string]time.Time{}, owner: map[string]*fakeBank{}, truth: map[[32]byte][]string{},
		banks: []*fakeBank{
			{name: "Banco Estable", headers: []string{"Psu-Ip-Address", "Psu-User-Agent"}, ref: stable, needsFrom: true},
			{name: "Banco Cambiante", shortAfterHour: true, textChanges: true, ref: func(f *fake, t fakeTx, _ int) string {
				return fmt.Sprintf("%s-%d", t.id, f.signing.downloads*1000+f.clock.Hour()*60+f.clock.Day())
			}},
			{name: "Banco Posicional", limitAt: 3, ref: func(_ *fake, t fakeTx, pos int) string {
				if t.mcc == 0 {
					return ""
				}
				return fmt.Sprintf("%s.%d", t.day.Format(time.DateOnly), pos)
			}},
			{name: "Banco Repetido", ref: func(_ *fake, t fakeTx, _ int) string {
				if t.contract != "" {
					return t.contract
				}
				return "REF" + t.id
			}},
		}}
	for _, b := range f.banks {
		b.txs = madeUp(start)
	}
	server := httptest.NewServer(f)
	defer server.Close()
	apiURL, now = server.URL, func() time.Time { return f.clock }
	sleep = func(time.Duration) {}
	truthOf = func(raw []byte) []string { return f.truth[sha256.Sum256(raw)] }
	wrongState := 0
	ask = func(prompt string) (string, error) {
		answer := "203.0.113.7" // an address reserved for documentation
		if strings.Contains(prompt, "Paste") {
			state := f.state
			if wrongState == 0 {
				state = "from-another-try"
			}
			wrongState++
			answer = f.redirect + "?" + url.Values{"state": {state}, "code": {"made-up"}}.Encode()
		}
		say("%s%s", prompt, answer)
		return answer, nil
	}

	keyFile := filepath.Join(dir, demoApp+".pem")
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	if err := save(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})); err != nil {
		return err
	}
	step := func(title string) { say("\n=== %s ===\n", title) }
	step("setup")
	if err := setup(keyFile, "", f.redirect); err != nil {
		return err
	}
	for _, b := range f.banks {
		step("connect: " + b.name)
		if err := connect(b.name); err != nil {
			return err
		}
	}
	f.clock = start.Add(2 * time.Hour)
	step("2 hours later: fetch")
	if err := fetch("", false); err != nil {
		return err
	}
	step("2 hours later: fetch -history (one bank reaches its limit)")
	if fetch("", true) == nil {
		f.problems = append(f.problems, "the rate limit was not reported")
	}
	f.stopped = nil
	f.clock = start.Add(26 * time.Hour)
	step("the next day: fetch")
	if err := fetch("", false); err != nil {
		return err
	}
	f.clock = start.Add(27 * time.Hour)
	for _, b := range f.banks {
		step("connect again: " + b.name)
		if err := connect(b.name); err != nil {
			return err
		}
	}
	step("compare")
	text, accounts, err := buildReport(true)
	if err != nil {
		return err
	}
	if err := save(filepath.Join(dataDir, "report.md"), []byte(text)); err != nil {
		return err
	}
	fmt.Print(text)

	step("is the report right?")
	bad := len(f.problems)
	for _, p := range f.problems {
		say("WRONG  %s", p)
	}
	check := func(ok bool, what string) {
		word := "ok    "
		if !ok {
			word, bad = "WRONG ", bad+1
		}
		say("%s %s", word, what)
	}
	for _, a := range accounts {
		for _, c := range a.comps {
			check(c.ref == c.trueRef && c.content == c.trueContent, fmt.Sprintf("%s, %s apart: the report says %v %v, the fake bank knows %v %v",
				a.label, age(c.b.At.Sub(c.a.At)), c.ref, c.content, c.trueRef, c.trueContent))
		}
	}
	check(f.afterStop == 0, "nothing more is asked to a bank after it refuses for its limit")
	check(wrongState == 2*len(f.banks)+1, "an address with the wrong state is refused")
	leak := false
	for _, secret := range []string{"TARJ", "NOMINA", "GIMNASIO", "1500", "REF", "CONTRATO", "hash-", "uid-", demoApp, "203.0.113"} {
		leak = leak || strings.Contains(text, secret)
	}
	check(!leak, "no text, amount, reference, account, key or address in the report")
	wide := 0
	_ = filepath.Walk(dataDir, func(path string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().Perm()&0o077 != 0 {
			wide++
		}
		data, _ := os.ReadFile(path)
		if bytes.Contains(data, []byte("203.0.113")) {
			wide++
		}
		return nil
	})
	if runtime.GOOS == "windows" {
		say("-      file permissions: look at them with icacls, this check only works on Linux and macOS")
	} else {
		check(wide == 0, "files are readable only by the user, and the IP address is in none")
	}
	if bad > 0 {
		return fmt.Errorf("%d checks are wrong", bad)
	}
	return nil
}
