package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"time"
)

// Everything lives in one folder outside the repository:
//
//	key.pem, config.json
//	downloads/<time>-<command>-<bank>/
//	    run.json                      what was asked
//	    bank.json, session.json       raw, only for connect
//	    account-01/result.json        whether it finished
//	    account-01/page-0001.json     raw, written as soon as it arrives
//	report.md
var dataDir string

type config struct {
	AppID       string `json:"app_id"`
	RedirectURL string `json:"redirect_url"`
}

type run struct {
	Command    string    `json:"command"`
	Bank       string    `json:"bank"`
	At         time.Time `json:"at"`
	SessionRun string    `json:"session_run"` // folder of the connect that signed in
	SignedInAt time.Time `json:"signed_in_at"`
	Strategy   string    `json:"strategy"`
	DateFrom   string    `json:"date_from,omitempty"`
	PSUPresent bool      `json:"psu_headers_sent"`
}

type result struct {
	Hash     string `json:"identification_hash"`
	Type     string `json:"cash_account_type"`
	Complete bool   `json:"complete"`
	Error    string `json:"error,omitempty"`
	Pages    int    `json:"pages"`
}

// prepareDir creates the data folder, readable only by this user.
func prepareDir() error {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return err
	}
	dataDir = abs
	for d := abs; ; d = filepath.Dir(d) {
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return fmt.Errorf("%s is inside the git repository %s: choose a folder outside it", abs, d)
		}
		if d == filepath.Dir(d) {
			break
		}
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Chmod(abs, 0o700)
	}
	// Go's file modes do nothing on Windows: drop the inherited permissions and
	// leave only this user, for the folder and whatever is created in it.
	u, err := user.Current()
	if err != nil {
		return err
	}
	out, err := exec.Command("icacls", abs, "/inheritance:r", "/grant:r", "*"+u.Uid+":(OI)(CI)F").CombinedOutput()
	if err != nil {
		return fmt.Errorf("making %s private: %v: %s", abs, err, out)
	}
	return nil
}

func save(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func saveJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return save(path, b)
}

func loadJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9]+`)

// newRun creates the folder of a download and returns its path.
func newRun(r run) (string, error) {
	base := filepath.Join(dataDir, "downloads", r.At.UTC().Format("20060102T150405Z")+"-"+r.Command+"-"+unsafeName.ReplaceAllString(r.Bank, "_"))
	dir := base
	for i := 2; ; i++ {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			break
		}
		dir = fmt.Sprintf("%s-%d", base, i)
	}
	if r.SessionRun == "" {
		r.SessionRun = filepath.Base(dir)
	}
	return dir, saveJSON(filepath.Join(dir, "run.json"), r)
}

// runDirs lists the downloads, oldest first.
func runDirs() []string {
	dirs, _ := filepath.Glob(filepath.Join(dataDir, "downloads", "*", "run.json"))
	for i := range dirs {
		dirs[i] = filepath.Dir(dirs[i])
	}
	sort.Strings(dirs)
	return dirs
}
