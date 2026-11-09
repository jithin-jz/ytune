// Package account signs ytune in to YouTube through a browser profile of its own.
//
// The sign-in happens in an ordinary Microsoft Edge window with nothing attached
// to it, so Google sees a normal browser and the password never passes through
// ytune. The session then stays in that profile, encrypted by Edge, and yt-dlp
// reads it from there. Edge is the browser used because yt-dlp can't decrypt the
// cookies of current versions of Chrome on Windows.
package account

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const (
	profileDir = "browser"
	signInURL  = "https://music.youtube.com/"
)

// findBrowser locates Edge. Tests replace it.
var findBrowser = func() (string, error) {
	for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA")} {
		if base == "" {
			continue
		}
		path := filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe")
		if _, err := os.Stat(path); err == nil {
			return path, nil
		}
	}
	for _, name := range []string{"msedge", "microsoft-edge", "microsoft-edge-stable"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	return "", errors.New("signing in needs Microsoft Edge, which wasn't found")
}

// Account is the browser profile that holds the signed-in session.
type Account struct {
	profile string
}

// New returns the account kept under home, ytune's own folder.
func New(home string) *Account {
	return &Account{profile: filepath.Join(home, profileDir)}
}

func (a *Account) defaultProfile() string {
	return filepath.Join(a.profile, "Default")
}

// Cookies returns where yt-dlp can read the session from, in the form its
// --cookies-from-browser option expects, or "" if nobody has signed in.
func (a *Account) Cookies() string {
	if _, err := os.Stat(a.defaultProfile()); err != nil {
		return ""
	}
	return "edge:" + a.defaultProfile()
}

// SignIn opens a browser window on YouTube Music and returns once the user has
// closed it, which is also what makes the browser save the session.
func (a *Account) SignIn(ctx context.Context) error {
	browser, err := findBrowser()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(a.profile, 0o700); err != nil {
		return fmt.Errorf("could not create a browser profile: %w", err)
	}
	cmd := exec.CommandContext(ctx, browser,
		"--user-data-dir="+a.profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-background-mode",
		signInURL,
	)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not open the browser: %w", err)
	}
	cmd.Wait() // Closing the window is the normal way out, whatever the exit code.
	return a.waitUntilClosed(ctx)
}

// waitUntilClosed waits for the browser to let go of its profile. The process
// that was started can end while the real browser lives on, and yt-dlp can't
// read the cookies until the browser has gone. On Windows the lock file can't be
// deleted while the browser is running.
func (a *Account) waitUntilClosed(ctx context.Context) error {
	lock := filepath.Join(a.profile, "lockfile")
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

// SignOut deletes the profile and the session in it.
func (a *Account) SignOut() error {
	if err := os.RemoveAll(a.profile); err != nil {
		return fmt.Errorf("could not remove the sign-in, is its browser window still open? %w", err)
	}
	return nil
}
