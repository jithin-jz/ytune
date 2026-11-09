package account

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The test binary doubles as a stand-in for the browser: when this variable is
// set it records its arguments and creates a profile, then exits.
const fakeBrowser = "YTUNE_FAKE_BROWSER"

func TestMain(m *testing.M) {
	if log := os.Getenv(fakeBrowser); log != "" {
		os.WriteFile(log, []byte(strings.Join(os.Args[1:], "\n")), 0o644)
		for _, arg := range os.Args[1:] {
			if profile, found := strings.CutPrefix(arg, "--user-data-dir="); found {
				os.MkdirAll(filepath.Join(profile, "Default"), 0o755)
			}
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func useFakeBrowser(t *testing.T) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	old := findBrowser
	findBrowser = func() (string, error) { return self, nil }
	t.Cleanup(func() { findBrowser = old })
	log := filepath.Join(t.TempDir(), "args.log")
	t.Setenv(fakeBrowser, log)
	return log
}

func TestNobodyIsSignedInAtFirst(t *testing.T) {
	if got := New(t.TempDir()).Cookies(); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestSignInOpensItsOwnProfileWithNothingAttached(t *testing.T) {
	log := useFakeBrowser(t)
	home := t.TempDir()
	a := New(home)
	if err := a.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	args := strings.Split(string(data), "\n")
	if !slices.Contains(args, "--user-data-dir="+filepath.Join(home, "browser")) || !slices.Contains(args, signInURL) {
		t.Fatalf("args: %v", args)
	}
	// Google refuses to sign in to a browser that's being remotely controlled.
	for _, arg := range args {
		if strings.Contains(arg, "remote-debugging") || strings.Contains(arg, "headless") {
			t.Fatalf("must look like a normal browser: %v", args)
		}
	}
	if got, want := a.Cookies(), "edge:"+filepath.Join(home, "browser", "Default"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestSignInWaitsForTheBrowserToLetGoOfItsProfile(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("relies on Windows refusing to delete an open file")
	}
	useFakeBrowser(t)
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "browser"), 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Create(filepath.Join(home, "browser", "lockfile"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()

	done := make(chan error, 1)
	go func() { done <- New(home).SignIn(context.Background()) }()
	select {
	case err := <-done:
		t.Fatalf("returned while the browser was running: %v", err)
	case <-time.After(700 * time.Millisecond):
	}
	lock.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("kept waiting after the browser closed")
	}
}

func TestCancellingStopsTheWait(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("relies on Windows refusing to delete an open file")
	}
	home := t.TempDir()
	a := New(home)
	if err := os.MkdirAll(a.profile, 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := os.Create(filepath.Join(a.profile, "lockfile"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := a.waitUntilClosed(ctx); err == nil {
		t.Fatal("expected the wait to be cancelled")
	}
}

func TestAMissingBrowserIsExplained(t *testing.T) {
	old := findBrowser
	findBrowser = func() (string, error) { return "", os.ErrNotExist }
	t.Cleanup(func() { findBrowser = old })
	if err := New(t.TempDir()).SignIn(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
}

func TestSignOutRemovesTheSession(t *testing.T) {
	useFakeBrowser(t)
	home := t.TempDir()
	a := New(home)
	if err := a.SignIn(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := a.SignOut(); err != nil {
		t.Fatal(err)
	}
	if got := a.Cookies(); got != "" {
		t.Fatalf("still signed in: %q", got)
	}
	if err := a.SignOut(); err != nil {
		t.Fatalf("signing out twice should be fine: %v", err)
	}
}
