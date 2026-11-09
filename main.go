// ytune is a full-screen terminal music player for YouTube.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/jithin-jz/ytune/internal/account"
	"github.com/jithin-jz/ytune/internal/player"
	"github.com/jithin-jz/ytune/internal/proc"
	"github.com/jithin-jz/ytune/internal/setup"
	"github.com/jithin-jz/ytune/internal/ui"
	"github.com/jithin-jz/ytune/internal/youtube"
)

const (
	version     = "0.2.0"
	cachePrefix = "ytune-"
	// A session's audio is normally deleted on quit. Anything older than this
	// was left behind by a crash or a forced shutdown.
	staleCacheAge = 24 * time.Hour
)

func main() {
	os.Exit(run())
}

func run() int {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "A full-screen terminal music player for YouTube.")
		fmt.Fprintln(os.Stderr, "\nUsage:\n  ytune [search words or a YouTube link]")
		fmt.Fprintln(os.Stderr, "  ytune login     sign in to your YouTube account")
		fmt.Fprintln(os.Stderr, "  ytune logout    remove the sign-in from this PC")
		fmt.Fprintln(os.Stderr, "\nOptions:")
		flag.PrintDefaults()
	}
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("ytune", version)
		return 0
	}

	var err error
	switch words := strings.Join(flag.Args(), " "); words {
	case "login":
		err = login()
	case "logout":
		err = logout()
	default:
		err = play(words)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "ytune:", err)
		proc.WaitIfOwnConsole()
		return 1
	}
	return 0
}

func openAccount() (*account.Account, error) {
	home, err := setup.Home()
	if err != nil {
		return nil, err
	}
	return account.New(home), nil
}

func login() error {
	ctx := context.Background()
	setup.UserAgent = "ytune/" + version
	tools, err := setup.Ensure(ctx, os.Stdin, os.Stdout)
	if err != nil {
		return err
	}
	acct, err := openAccount()
	if err != nil {
		return err
	}

	fmt.Println("Opening a browser window. Sign in to YouTube Music there, then close the window.")
	if err := acct.SignIn(ctx); err != nil {
		return err
	}

	fmt.Println("Checking the sign-in...")
	source := youtube.New(ctx, tools.YtDlp, tools.JSRuntime, "")
	source.UseAccount(acct.Cookies())
	if err := source.CheckAccount(); err != nil {
		return fmt.Errorf("YouTube didn't accept the sign-in (%w). If you signed in and have no liked songs yet, like one and run ytune login again", err)
	}
	fmt.Println("Signed in. Open ytune and press l for your liked songs.")
	return nil
}

func logout() error {
	acct, err := openAccount()
	if err != nil {
		return err
	}
	if err := acct.SignOut(); err != nil {
		return err
	}
	fmt.Println("Signed out on this PC.")
	return nil
}

func play(startup string) error {
	proc.KillChildrenOnExit()
	removeStaleCaches()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	setup.UserAgent = "ytune/" + version
	tools, err := setup.Ensure(ctx, os.Stdin, os.Stdout)
	if err != nil {
		return err
	}

	cacheDir, err := os.MkdirTemp("", cachePrefix)
	if err != nil {
		return fmt.Errorf("could not create a folder for audio: %w", err)
	}
	defer removeCache(cacheDir)

	mpv, err := player.Start(tools.Mpv)
	if err != nil {
		return err
	}
	defer mpv.Close()

	acct, err := openAccount()
	if err != nil {
		return err
	}
	source := youtube.New(ctx, tools.YtDlp, tools.JSRuntime, cacheDir)
	source.UseAccount(acct.Cookies())
	update := func() (string, error) { return tools.Update(ctx) }

	model := ui.New(mpv, source, startup, update)
	_, err = tea.NewProgram(model, tea.WithFilter(ui.Filter)).Run()
	cancel() // Stops any download still running, so the cache can be deleted.

	// Closing the window or pressing Ctrl+C is an ordinary way to leave.
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && !errors.Is(err, tea.ErrProgramKilled) {
		return err
	}
	return model.Err()
}

func removeCache(dir string) {
	// A download that was just stopped can hold its file open for a moment.
	for range 20 {
		if os.RemoveAll(dir) == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func removeStaleCaches() {
	dirs, _ := filepath.Glob(filepath.Join(os.TempDir(), cachePrefix+"*"))
	for _, dir := range dirs {
		if info, err := os.Stat(dir); err == nil && time.Since(info.ModTime()) > staleCacheAge {
			os.RemoveAll(dir)
		}
	}
}
