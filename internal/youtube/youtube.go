// Package youtube finds tracks and locates their audio through yt-dlp.
package youtube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jithin-jz/ytune/internal/proc"
)

const (
	searchLimit   = 20
	likedMusicURL = "https://music.youtube.com/playlist?list=LM"

	// A stream URL this close to expiring is looked up again, so that it can't
	// run out straight after playback starts.
	streamExpiryMargin = 5 * time.Minute
	// How long to trust a stream URL that doesn't say when it expires.
	defaultStreamLife = time.Hour
)

// ErrNotSignedIn means something needs a YouTube account and none is set up.
var ErrNotSignedIn = errors.New("this needs your YouTube account: quit and run ytune login")

// Audio says where a track's sound can be played from.
type Audio struct {
	Location string            // A local file, or a URL if Stream is set.
	Stream   bool              // Location is a URL to stream.
	Headers  map[string]string // What to send when requesting a stream.
}

type lookup struct {
	audio   Audio
	expires time.Time
}

// Track is one playable song.
type Track struct {
	ID       string
	Title    string
	Channel  string
	Duration int // Seconds, or 0 if unknown.
}

// URL returns the track's YouTube address.
func (t Track) URL() string {
	return "https://www.youtube.com/watch?v=" + t.ID
}

// Client runs yt-dlp and keeps downloaded audio in a folder.
type Client struct {
	ctx       context.Context
	ytDlp     func() string
	jsRuntime string
	cacheDir  string
	cookies   string

	mu      sync.Mutex
	locks   map[string]*sync.Mutex
	streams map[string]lookup
}

// New returns a Client. ytDlp is called before each run because the installed
// version can change while ytune is open. jsRuntime is in the form yt-dlp's
// --js-runtimes option expects. Cancelling ctx stops anything still running.
func New(ctx context.Context, ytDlp func() string, jsRuntime, cacheDir string) *Client {
	return &Client{
		ctx:       ctx,
		ytDlp:     ytDlp,
		jsRuntime: jsRuntime,
		cacheDir:  cacheDir,
		locks:     map[string]*sync.Mutex{},
		streams:   map[string]lookup{},
	}
}

// UseAccount sets where yt-dlp reads the signed-in session from, in the form its
// --cookies-from-browser option expects. Call it before anything else. An empty
// string means no account.
func (c *Client) UseAccount(cookies string) {
	c.cookies = cookies
}

// Search returns the top YouTube results for query.
func (c *Client) Search(query string) ([]Track, error) {
	output, err := c.run(listArgs(fmt.Sprintf("ytsearch%d:%s", searchLimit, query))...)
	if err != nil {
		return nil, err
	}
	return parseTracks(output)
}

// Resolve returns the tracks behind a video or playlist link.
func (c *Client) Resolve(url string) ([]Track, error) {
	output, err := c.runAccountIfNeeded(listArgs(url)...)
	if err != nil {
		return nil, err
	}
	return parseTracks(output)
}

// Liked returns the songs in the account's Liked Music playlist.
func (c *Client) Liked() ([]Track, error) {
	if c.cookies == "" {
		return nil, ErrNotSignedIn
	}
	output, err := c.runWithAccount(listArgs(likedMusicURL)...)
	if err != nil {
		return nil, fmt.Errorf("could not open your liked songs, try ytune login again: %w", err)
	}
	return parseTracks(output)
}

// CheckAccount confirms that YouTube accepts the signed-in session.
func (c *Client) CheckAccount() error {
	_, err := c.runWithAccount("--playlist-end", "1", "--flat-playlist", "--dump-single-json", "--", likedMusicURL)
	return err
}

func listArgs(target string) []string {
	return []string{"--flat-playlist", "--dump-single-json", "--", target}
}

// Locate returns where t can be played from without waiting for a download: a
// file if it has already been downloaded, otherwise a stream. Playback and
// looking ahead can ask for the same track at once, so each track has a lock.
func (c *Client) Locate(t Track) (Audio, error) {
	lock := c.lockFor(t.ID)
	lock.Lock()
	defer lock.Unlock()

	if path := c.cached(t); path != "" {
		return Audio{Location: path}, nil
	}
	if audio, ok := c.knownStream(t.ID); ok {
		return audio, nil
	}
	output, err := c.runAccountIfNeeded("--format", "bestaudio/best", "--dump-single-json", "--", t.URL())
	if err != nil {
		return Audio{}, err
	}
	audio, err := parseStream(output, t)
	if err != nil {
		return Audio{}, err
	}
	c.mu.Lock()
	c.streams[t.ID] = lookup{audio, streamExpiry(audio.Location, time.Now())}
	c.mu.Unlock()
	return audio, nil
}

func (c *Client) knownStream(id string) (Audio, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	known, ok := c.streams[id]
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
	return Audio{Location: info.URL, Stream: true, Headers: info.Headers}, nil
}

// Fetch returns a local audio file for t, downloading it if needed.
func (c *Client) Fetch(t Track) (string, error) {
	lock := c.lockFor(t.ID)
	lock.Lock()
	defer lock.Unlock()

	if path := c.cached(t); path != "" {
		return path, nil
	}
	// A % in the folder name would otherwise be read as part of the template.
	template := strings.ReplaceAll(filepath.Join(c.cacheDir, t.ID), "%", "%%") + ".%(ext)s"
	if _, err := c.runAccountIfNeeded("--format", "bestaudio/best", "--quiet", "--no-progress", "--output", template, "--", t.URL()); err != nil {
		return "", err
	}
	if path := c.cached(t); path != "" {
		return path, nil
	}
	return "", fmt.Errorf("no audio was downloaded for %s", t.Title)
}

func (c *Client) lockFor(id string) *sync.Mutex {
	c.mu.Lock()
	defer c.mu.Unlock()
	lock, ok := c.locks[id]
	if !ok {
		lock = &sync.Mutex{}
		c.locks[id] = lock
	}
	return lock
}

// cached finds a finished download. Partial files carry an extra suffix such as
// abc.webm.part, so a complete file is exactly the ID and one extension.
func (c *Client) cached(t Track) string {
	entries, err := os.ReadDir(c.cacheDir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		extension, found := strings.CutPrefix(entry.Name(), t.ID+".")
		if !found || strings.Contains(extension, ".") {
			continue
		}
		switch extension {
		case "part", "ytdl", "temp":
			continue
		}
		return filepath.Join(c.cacheDir, entry.Name())
	}
	return ""
}

// run calls yt-dlp without the account, so ordinary searching and playing never
// send YouTube anything that ties them to it.
func (c *Client) run(args ...string) ([]byte, error) {
	return c.exec(nil, args)
}

func (c *Client) runWithAccount(args ...string) ([]byte, error) {
	return c.exec([]string{"--cookies-from-browser", c.cookies}, args)
}

// runAccountIfNeeded tries without the account first and only uses it, if there
// is one, for things YouTube refused, such as private playlists. If that fails
// too, the first error is the one that explains the problem.
func (c *Client) runAccountIfNeeded(args ...string) ([]byte, error) {
	output, err := c.run(args...)
	if err == nil || c.cookies == "" || c.ctx.Err() != nil {
		return output, err
	}
	if output, retryErr := c.runWithAccount(args...); retryErr == nil {
		return output, nil
	}
	return nil, err
}

func (c *Client) exec(account, args []string) ([]byte, error) {
	// Config files are ignored so that a user's own yt-dlp settings can't
	// change what gets downloaded or where it goes.
	common := []string{"--ignore-config", "--no-warnings", "--no-playlist", "--js-runtimes", c.jsRuntime}
	common = append(common, account...)
	cmd := exec.CommandContext(c.ctx, c.ytDlp(), append(common, args...)...)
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
	track := Track{ID: e.ID, Title: e.Title, Channel: e.Channel, Duration: int(e.Duration)}
	if track.Title == "" {
		track.Title = e.ID
	}
	if track.Channel == "" {
		track.Channel = e.Uploader
	}
	return track
}

func parseTracks(output []byte) ([]Track, error) {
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
