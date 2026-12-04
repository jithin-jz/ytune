package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jithin-jz/ytune/internal/proc"
)

const (
	// A stream URL this close to expiring is looked up again, so that it can't
	// run out straight after playback starts.
	streamExpiryMargin = 5 * time.Minute
	// How long to trust a stream URL that doesn't say when it expires.
	defaultStreamLife = time.Hour
	// How many songs can be looked up ahead of time at once.
	prefetchSlots = 2
)

// Audio says where a track's sound can be streamed from.
type Audio struct {
	URL     string
	Headers map[string]string // What to send when requesting it.
}

type lookup struct {
	audio   Audio
	expires time.Time
}

// Streams finds audio streams through yt-dlp, which keeps up with the checks
// YouTube puts in front of them. Nothing is ever downloaded.
type Streams struct {
	ctx       context.Context
	ytDlp     func() string
	jsRuntime string
	cookies   atomic.Pointer[string]
	slots     chan struct{}

	mu    sync.Mutex
	locks map[string]*sync.Mutex
	known map[string]lookup
}

// NewStreams returns a Streams. ytDlp is called before each run because the
// installed version can change while ytune is open. jsRuntime is in the form
// yt-dlp's --js-runtimes option expects. Cancelling ctx stops anything running.
func NewStreams(ctx context.Context, ytDlp func() string, jsRuntime string) *Streams {
	return &Streams{
		ctx:       ctx,
		ytDlp:     ytDlp,
		jsRuntime: jsRuntime,
		slots:     make(chan struct{}, prefetchSlots),
		locks:     map[string]*sync.Mutex{},
		known:     map[string]lookup{},
	}
}

// UseAccount sets where yt-dlp reads the signed-in session from, in the form its
// --cookies-from-browser option expects.
func (s *Streams) UseAccount(cookies string) {
	s.cookies.Store(&cookies)
}

func (s *Streams) account() string {
	if cookies := s.cookies.Load(); cookies != nil {
		return *cookies
	}
	return ""
}

// Resolve returns the tracks behind a song or playlist link.
func (s *Streams) Resolve(link string) ([]Track, error) {
	output, err := s.runAccountIfNeeded("--flat-playlist", "--dump-single-json", "--", link)
	if err != nil {
		return nil, err
	}
	return parseEntries(output)
}

// Locate returns where t can be streamed from. Playback and looking ahead can
// ask for the same track at once, so each track has a lock, and whoever comes
// second gets the first one's answer.
func (s *Streams) Locate(t Track) (Audio, error) {
	lock := s.lockFor(t.ID)
	lock.Lock()
	defer lock.Unlock()

	if audio, ok := s.knownStream(t.ID); ok {
		return audio, nil
	}
	output, err := s.runAccountIfNeeded("--format", "bestaudio/best", "--dump-single-json", "--", t.URL())
	if err != nil {
		return Audio{}, err
	}
	audio, err := parseStream(output, t)
	if err != nil {
		return Audio{}, err
	}
	s.mu.Lock()
	s.known[t.ID] = lookup{audio, streamExpiry(audio.URL, time.Now())}
	s.mu.Unlock()
	return audio, nil
}

// Prefetch looks a track up ahead of time so that it can start straight away.
// It's only a guess at what comes next, so it gives up if enough are running.
func (s *Streams) Prefetch(t Track) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
		s.Locate(t) // A failure will be reported if the track is actually played.
	default:
	}
}

// Forget drops a track's stream URL because it has stopped working.
func (s *Streams) Forget(t Track) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.known, t.ID)
}

func (s *Streams) lockFor(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, ok := s.locks[id]
	if !ok {
		lock = &sync.Mutex{}
		s.locks[id] = lock
	}
	return lock
}

func (s *Streams) knownStream(id string) (Audio, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known, ok := s.known[id]
	if !ok || time.Now().After(known.expires.Add(-streamExpiryMargin)) {
		return Audio{}, false
	}
	return known.audio, true
}

// streamExpiry reads when a stream URL stops working from its expire parameter.
func streamExpiry(location string, now time.Time) time.Time {
	if parsed, err := url.Parse(location); err == nil {
		if seconds, err := strconv.ParseInt(parsed.Query().Get("expire"), 10, 64); err == nil {
			return time.Unix(seconds, 0)
		}
	}
	return now.Add(defaultStreamLife)
}

func parseStream(output []byte, t Track) (Audio, error) {
	var info struct {
		URL     string            `json:"url"`
		Headers map[string]string `json:"http_headers"`
	}
	if err := json.Unmarshal(output, &info); err != nil {
		return Audio{}, fmt.Errorf("could not read yt-dlp's answer: %w", err)
	}
	if info.URL == "" {
		return Audio{}, fmt.Errorf("no audio stream was found for %s", t.Title)
	}
	return Audio{URL: info.URL, Headers: info.Headers}, nil
}

// run calls yt-dlp without the account, so streaming a song needs nothing that
// ties it to the user unless YouTube insists.
func (s *Streams) run(args ...string) ([]byte, error) {
	return s.exec(nil, args)
}

// runAccountIfNeeded tries without the account first and only uses it, if there
// is one, for things YouTube refused, such as private playlists. If that fails
// too, the first error is the one that explains the problem.
func (s *Streams) runAccountIfNeeded(args ...string) ([]byte, error) {
	output, err := s.run(args...)
	account := s.account()
	if err == nil || account == "" || s.ctx.Err() != nil {
		return output, err
	}
	if output, retryErr := s.exec([]string{"--cookies-from-browser", account}, args); retryErr == nil {
		return output, nil
	}
	return nil, err
}

func (s *Streams) exec(account, args []string) ([]byte, error) {
	// Config files are ignored so that a user's own yt-dlp settings can't
	// change what gets looked up.
	common := []string{"--ignore-config", "--no-warnings", "--no-playlist", "--js-runtimes", s.jsRuntime}
	common = append(common, account...)
	cmd := exec.CommandContext(s.ctx, s.ytDlp(), append(common, args...)...)
	proc.Hide(cmd)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, errors.New(errorMessage(stderr.String(), err))
	}
	return output, nil
}

// errorMessage picks the line worth showing out of yt-dlp's error output.
func errorMessage(stderr string, err error) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if message, found := strings.CutPrefix(strings.TrimSpace(lines[i]), "ERROR: "); found {
			return message
		}
	}
	if lines[0] != "" {
		return strings.TrimSpace(lines[0])
	}
	return err.Error()
}

type entry struct {
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Channel  string    `json:"channel"`
	Uploader string    `json:"uploader"`
	Duration float64   `json:"duration"`
	Entries  *[]*entry `json:"entries"`
}

func (e entry) track() Track {
	track := Track{ID: e.ID, Title: e.Title, Artist: e.Channel, Duration: int(e.Duration)}
	if track.Title == "" {
		track.Title = e.ID
	}
	if track.Artist == "" {
		track.Artist = e.Uploader
	}
	track.Artist = strings.TrimSuffix(track.Artist, " - Topic")
	return track
}

func parseEntries(output []byte) ([]Track, error) {
	var info entry
	if err := json.Unmarshal(output, &info); err != nil {
		return nil, fmt.Errorf("could not read yt-dlp's answer: %w", err)
	}
	if info.Entries == nil {
		return []Track{info.track()}, nil
	}
	tracks := make([]Track, 0, len(*info.Entries))
	for _, item := range *info.Entries {
		// Deleted and private videos come back as empty placeholders.
		if item != nil && item.ID != "" {
			tracks = append(tracks, item.track())
		}
	}
	return tracks, nil
}
