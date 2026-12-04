// Package account signs ytune in to YouTube Music through the user's own browser.
//
// The sign-in happens in an ordinary window of the default browser, using a
// profile only ytune touches. Nothing is attached to that window, so Google sees
// a normal browser and the password never passes through ytune. Once the window
// is closed the session is read from the profile and kept encrypted on disk.
package account

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jithin-jz/ytune/internal/proc"
)

const (
	signInURL   = "https://music.youtube.com/"
	profilesDir = "profiles"
	sessionFile = "session"
	// legacyProfile is where earlier versions kept their Edge profile.
	legacyProfile = "browser"
	exportPrefix  = "export-"
)

// ErrNotCompleted means the browser was closed without signing in.
var ErrNotCompleted = errors.New("the sign-in wasn't completed, so please try again")

// Session is what ytune keeps after signing in.
type Session struct {
	Cookie string `json:"cookie"` // The Cookie header for youtube.com.
	Source string `json:"source"` // Where yt-dlp can read the same session from.
}

// Account is the signed-in session kept under ytune's folder.
type Account struct {
	home  string
	ytDlp func() string
}

// New returns the account kept under home. ytDlp returns the yt-dlp to run.
func New(home string, ytDlp func() string) *Account {
	return &Account{home: home, ytDlp: ytDlp}
}

// Browser returns the browser that signing in will use.
func (a *Account) Browser() (Browser, error) {
	return findBrowser()
}

// Session returns the saved session, or nil if there's no usable one.
func (a *Account) Session() *Session {
	data, err := os.ReadFile(filepath.Join(a.home, sessionFile))
	if err != nil {
		return nil
	}
	plain, err := unprotect(data)
	if err != nil {
		return nil
	}
	var session Session
	if json.Unmarshal(plain, &session) != nil || session.Cookie == "" {
		return nil
	}
	return &session
}

// SignIn opens a browser window on YouTube Music, returns once the user has
// closed it, and saves the session. Closing the window is also what makes the
// browser write the session to disk.
func (a *Account) SignIn(ctx context.Context) (*Session, error) {
	browser, err := findBrowser()
	if err != nil {
		return nil, err
	}
	profile := filepath.Join(a.home, profilesDir, browser.Kind)
	if err := os.MkdirAll(profile, 0o700); err != nil {
		return nil, fmt.Errorf("could not create a browser profile: %w", err)
	}
	cmd := exec.CommandContext(ctx, browser.Path, browserArgs(browser, profile)...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("could not open %s: %w", browser.Name, err)
	}
	cmd.Wait() // Closing the window is the normal way out, whatever the exit code.
	if err := waitUntilClosed(ctx, browser, profile); err != nil {
		return nil, err
	}

	session, err := Export(ctx, a.ytDlp, a.home, cookieSource(browser, profile))
	if err != nil {
		return nil, err
	}
	if err := a.save(session); err != nil {
		return nil, err
	}
	// A profile from an earlier version holds a session nothing uses any more.
	os.RemoveAll(filepath.Join(a.home, legacyProfile))
	return session, nil
}

func browserArgs(browser Browser, profile string) []string {
	if browser.Kind == firefox {
		return []string{"-no-remote", "-profile", profile, signInURL}
	}
	return []string{
		"--user-data-dir=" + profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
		signInURL,
	}
}

// cookieSource is the session's location in the form yt-dlp's
// --cookies-from-browser option expects.
func cookieSource(browser Browser, profile string) string {
	if browser.Kind == firefox {
		return firefox + ":" + profile
	}
	return browser.Kind + ":" + filepath.Join(profile, "Default")
}

// waitUntilClosed waits for the browser to let go of its profile. The process
// that was started can end while the real browser lives on, and the session
// can't be read until the browser has gone. On Windows the lock file can't be
// deleted while the browser is running.
func waitUntilClosed(ctx context.Context, browser Browser, profile string) error {
	name := "lockfile"
	if browser.Kind == firefox {
		name = "parent.lock"
	}
	lock := filepath.Join(profile, name)
	for {
		if err := os.Remove(lock); err == nil || errors.Is(err, os.ErrNotExist) {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Export reads a signed-in session out of a browser profile. yt-dlp has to write
// the cookies to a file to hand them over, so that file lives in a private
// folder for as long as this takes.
func Export(ctx context.Context, ytDlp func() string, home, source string) (*Session, error) {
	dir, err := os.MkdirTemp(home, exportPrefix)
	if err != nil {
		return nil, fmt.Errorf("could not read the sign-in: %w", err)
	}
	defer os.RemoveAll(dir)

	file := filepath.Join(dir, "cookies.txt")
	cmd := exec.CommandContext(ctx, ytDlp(), "--ignore-config", "--no-warnings", "--cookies-from-browser", source, "--cookies", file)
	proc.Hide(cmd)
	// With no link to download, yt-dlp saves the cookies and then exits with a
	// usage error, so whether the file appeared is what counts.
	output, _ := cmd.CombinedOutput()
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("could not read the sign-in from the browser: %s", lastLine(output))
	}
	cookie := cookieHeader(string(data), time.Now())
	if !strings.Contains(cookie, "SAPISID=") {
		return nil, ErrNotCompleted
	}
	return &Session{Cookie: cookie, Source: source}, nil
}

func lastLine(output []byte) string {
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// cookieHeader turns a Netscape cookie file into a Cookie header for youtube.com.
func cookieHeader(file string, now time.Time) string {
	var names []string
	values := map[string]string{}
	for line := range strings.Lines(file) {
		line = strings.TrimRight(line, "\r\n")
		line = strings.TrimPrefix(line, "#HttpOnly_")
		fields := strings.Split(line, "\t")
		if len(fields) != 7 || !isYouTube(fields[0]) {
			continue
		}
		if expires, err := strconv.ParseInt(fields[4], 10, 64); err == nil && expires != 0 && expires < now.Unix() {
			continue
		}
		name := fields[5]
		if _, seen := values[name]; !seen {
			names = append(names, name)
		}
		values[name] = fields[6]
	}
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+values[name])
	}
	return strings.Join(pairs, "; ")
}

func isYouTube(domain string) bool {
	domain = strings.TrimPrefix(domain, ".")
	return domain == "youtube.com" || strings.HasSuffix(domain, ".youtube.com")
}

func (a *Account) save(session *Session) error {
	plain, err := json.Marshal(session)
	if err != nil {
		return err
	}
	data, err := protect(plain)
	if err != nil {
		return err
	}
	// Written to the side first, so a crash can't leave half a session behind.
	path := filepath.Join(a.home, sessionFile)
	if err := os.WriteFile(path+".tmp", data, 0o600); err != nil {
		return fmt.Errorf("could not save the sign-in: %w", err)
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return fmt.Errorf("could not save the sign-in: %w", err)
	}
	return nil
}

// SignOut deletes the saved session and the browser profiles that hold it.
func (a *Account) SignOut() error {
	for _, name := range []string{sessionFile, profilesDir, legacyProfile} {
		if err := os.RemoveAll(filepath.Join(a.home, name)); err != nil {
			return fmt.Errorf("could not remove the sign-in, is its browser window still open? %w", err)
		}
	}
	return nil
}
