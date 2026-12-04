// ytune is a full-screen terminal player for YouTube Music.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/jithin-jz/ytune/internal/account"
	"github.com/jithin-jz/ytune/internal/lyrics"
	"github.com/jithin-jz/ytune/internal/player"
	"github.com/jithin-jz/ytune/internal/proc"
	"github.com/jithin-jz/ytune/internal/settings"
	"github.com/jithin-jz/ytune/internal/setup"
	"github.com/jithin-jz/ytune/internal/ui"
	"github.com/jithin-jz/ytune/internal/youtube"
)

const (
	version   = "1.0.0"
	userAgent = "ytune/" + version + " (https://github.com/jithin-jz/ytune)"
)

func main() {
	os.Exit(run())
}

func run() int {
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "A full-screen terminal player for YouTube Music.")
		fmt.Fprintln(os.Stderr, "\nUsage:\n  ytune [song to search for, or a link]")
		fmt.Fprintln(os.Stderr, "  ytune login     sign in to YouTube Music")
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

// services is everything that talks to YouTube Music, joined up so that signing
// in reaches all of it.
type services struct {
	ctx     context.Context
	account *account.Account
	api     *youtube.API
	streams *youtube.Streams
}

func newServices(ctx context.Context, tools *setup.Tools, home string) *services {
	s := &services{
		ctx:     ctx,
		account: account.New(home, tools.YtDlp),
		api:     youtube.NewAPI(ctx),
		streams: youtube.NewStreams(ctx, tools.YtDlp, tools.JSRuntime),
	}
	if session := s.account.Session(); session != nil {
		s.use(session)
	}
	return s
}

func (s *services) use(session *account.Session) {
	s.api.UseSession(session.Cookie)
	s.streams.UseAccount(session.Source)
}

// BrowserName implements ui.Auth.
func (s *services) BrowserName() string {
	browser, err := s.account.Browser()
	if err != nil {
		return "your browser"
	}
	return browser.Name
}

// SignIn implements ui.Auth.
func (s *services) SignIn() error {
	session, err := s.account.SignIn(s.ctx)
	if err != nil {
		return err
	}
	s.use(session)
	return nil
}

func prepare(ctx context.Context) (*setup.Tools, string, error) {
	setup.UserAgent = "ytune/" + version
	tools, err := setup.Ensure(ctx, os.Stdin, os.Stdout)
	if err != nil {
		return nil, "", err
	}
	home, err := setup.Home()
	if err != nil {
		return nil, "", err
	}
	if err := os.MkdirAll(home, 0o755); err != nil {
		return nil, "", fmt.Errorf("could not create %s: %w", home, err)
	}
	return tools, home, nil
}

func login() error {
	ctx := context.Background()
	tools, home, err := prepare(ctx)
	if err != nil {
		return err
	}
	s := newServices(ctx, tools, home)
	fmt.Printf("Opening %s. Sign in to YouTube Music there, then close the window.\n", s.BrowserName())
	if err := s.SignIn(); err != nil {
		return err
	}
	if _, err := s.api.Library(); err != nil {
		return fmt.Errorf("YouTube Music didn't accept the sign-in: %w", err)
	}
	fmt.Println("Signed in. Run ytune to start listening.")
	return nil
}

func logout() error {
	home, err := setup.Home()
	if err != nil {
		return err
	}
	if err := account.New(home, nil).SignOut(); err != nil {
		return err
	}
	fmt.Println("Signed out on this PC.")
	return nil
}

func play(startup string) error {
	proc.KillChildrenOnExit()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	tools, home, err := prepare(ctx)
	if err != nil {
		return err
	}
	mpv, err := player.Start(tools.Mpv)
	if err != nil {
		return err
	}
	defer mpv.Close()

	s := newServices(ctx, tools, home)
	source := struct {
		*youtube.API
		*youtube.Streams
		*lyrics.Client
	}{s.api, s.streams, lyrics.New(ctx, userAgent, s.api.Lyrics)}

	model := ui.New(ui.Options{
		Player:   mpv,
		Source:   source,
		Auth:     s,
		SignedIn: s.account.Session() != nil,
		Startup:  startup,
		Update:   func() (string, error) { return tools.Update(ctx) },
		Settings: settings.Load(home),
	})
	_, err = tea.NewProgram(model, tea.WithFilter(ui.Filter)).Run()
	cancel()
	settings.Save(home, model.Settings())

	// Closing the window or pressing Ctrl+C is an ordinary way to leave.
	if err != nil && !errors.Is(err, tea.ErrInterrupted) && !errors.Is(err, tea.ErrProgramKilled) {
		return err
	}
	return model.Err()
}
