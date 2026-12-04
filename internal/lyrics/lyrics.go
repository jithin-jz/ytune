// Package lyrics finds the words to a song, with timing when it can.
//
// Timed lyrics come from LRCLIB, a free community database. YouTube Music's own
// lyrics have no timing, so they're only used when LRCLIB has nothing.
package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jithin-jz/ytune/internal/youtube"
)

const (
	lrclibURL      = "https://lrclib.net"
	requestTimeout = 10 * time.Second
	// A result this many seconds longer or shorter is a different recording.
	durationTolerance = 5
)

// ErrNotFound means nobody has lyrics for the song.
var ErrNotFound = errors.New("no lyrics found")

var (
	timestampPattern = regexp.MustCompile(`\[(\d+):(\d{1,2}(?:\.\d+)?)\]`)
	// Words in brackets that describe the upload rather than name the song.
	uploadNotePattern = regexp.MustCompile(`(?i)\s*[(\[][^)\]]*(official|video|audio|lyric|visuali[sz]er|remaster|feat\.?|ft\.?)[^)\]]*[)\]]`)
	artistSplitter    = regexp.MustCompile(`\s*(,|&| x | feat\.?| ft\.?)\s*`)
)

// Line is one line of a song. At is in seconds and only means anything when the
// lyrics are synced.
type Line struct {
	At   float64
	Text string
}

// Lyrics are the words to a song.
type Lyrics struct {
	Lines        []Line
	Synced       bool
	Instrumental bool
}

// Client finds lyrics.
type Client struct {
	ctx       context.Context
	base      string
	client    *http.Client
	userAgent string
	plain     func(id string) (string, error)
}

// New returns a Client. plain fetches YouTube Music's lyrics by their ID.
func New(ctx context.Context, userAgent string, plain func(id string) (string, error)) *Client {
	return &Client{
		ctx:       ctx,
		base:      lrclibURL,
		client:    &http.Client{Timeout: requestTimeout},
		userAgent: userAgent,
		plain:     plain,
	}
}

type record struct {
	Duration     float64 `json:"duration"`
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  string  `json:"plainLyrics"`
	SyncedLyrics string  `json:"syncedLyrics"`
}

func (r record) usable() bool {
	return r.Instrumental || r.SyncedLyrics != "" || r.PlainLyrics != ""
}

// Find returns the lyrics of a track. youtubeID is where YouTube Music keeps its
// own lyrics for it, and can be empty.
func (c *Client) Find(track youtube.Track, youtubeID string) (Lyrics, error) {
	found, lookupErr := c.lookup(track)
	if lookupErr == nil {
		return found.lyrics(), nil
	}
	if youtubeID != "" {
		text, err := c.plain(youtubeID)
		if errors.Is(err, youtube.ErrSignedOut) {
			return Lyrics{}, err
		}
		if err == nil && strings.TrimSpace(text) != "" {
			return Lyrics{Lines: parsePlain(text)}, nil
		}
	}
	return Lyrics{}, lookupErr
}

func (c *Client) lookup(track youtube.Track) (record, error) {
	title, artist := cleanTitle(track.Title), firstArtist(track.Artist)
	query := url.Values{"track_name": {title}, "artist_name": {artist}}
	if track.Duration > 0 {
		query.Set("duration", strconv.Itoa(track.Duration))
	}
	var exact record
	err := c.get("/api/get", query, &exact)
	if err == nil && exact.usable() {
		return exact, nil
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return record{}, err
	}

	// The exact lookup misses when the length is off by a second or two.
	var results []record
	if err := c.get("/api/search", url.Values{"track_name": {title}, "artist_name": {artist}}, &results); err != nil {
		return record{}, err
	}
	return bestMatch(results, track.Duration)
}

// bestMatch prefers timed lyrics among the results of about the right length.
func bestMatch(results []record, duration int) (record, error) {
	var plain *record
	for i := range results {
		candidate := &results[i]
		if !candidate.usable() {
			continue
		}
		if duration > 0 && candidate.Duration > 0 && absDifference(candidate.Duration, duration) > durationTolerance {
			continue
		}
		if candidate.SyncedLyrics != "" {
			return *candidate, nil
		}
		if plain == nil {
			plain = candidate
		}
	}
	if plain != nil {
		return *plain, nil
	}
	return record{}, ErrNotFound
}

func absDifference(a float64, b int) float64 {
	difference := a - float64(b)
	if difference < 0 {
		return -difference
	}
	return difference
}

func (r record) lyrics() Lyrics {
	if r.Instrumental {
		return Lyrics{Instrumental: true}
	}
	if lines := parseSynced(r.SyncedLyrics); len(lines) > 0 {
		return Lyrics{Lines: lines, Synced: true}
	}
	return Lyrics{Lines: parsePlain(r.PlainLyrics)}
}

func (c *Client) get(path string, query url.Values, into any) error {
	request, err := http.NewRequestWithContext(c.ctx, http.MethodGet, c.base+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	request.Header.Set("User-Agent", c.userAgent)
	response, err := c.client.Do(request)
	if err != nil {
		return errors.New("could not reach the lyrics service")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return ErrNotFound
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the lyrics service answered with an error (%s)", response.Status)
	}
	if err := json.NewDecoder(response.Body).Decode(into); err != nil {
		return errors.New("could not read the lyrics service's answer")
	}
	return nil
}

func cleanTitle(title string) string {
	return strings.TrimSpace(uploadNotePattern.ReplaceAllString(title, ""))
}

func firstArtist(artist string) string {
	return strings.TrimSpace(artistSplitter.Split(artist, 2)[0])
}

// parseSynced reads the LRC format, where a line can carry several timestamps.
func parseSynced(text string) []Line {
	var lines []Line
	for row := range strings.SplitSeq(text, "\n") {
		matches := timestampPattern.FindAllStringSubmatch(row, -1)
		if len(matches) == 0 {
			continue
		}
		words := strings.TrimSpace(timestampPattern.ReplaceAllString(row, ""))
		for _, match := range matches {
			minutes, _ := strconv.Atoi(match[1])
			seconds, _ := strconv.ParseFloat(match[2], 64)
			lines = append(lines, Line{At: float64(minutes)*60 + seconds, Text: words})
		}
	}
	slices.SortStableFunc(lines, func(a, b Line) int {
		switch {
		case a.At < b.At:
			return -1
		case a.At > b.At:
			return 1
		}
		return 0
	})
	return lines
}

// parsePlain also strips timestamps, which some untimed entries still contain.
func parsePlain(text string) []Line {
	var lines []Line
	for row := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		lines = append(lines, Line{Text: strings.TrimSpace(timestampPattern.ReplaceAllString(row, ""))})
	}
	return lines
}

// CurrentLine returns the index of the line being sung at position, or -1 before
// the first one.
func (l Lyrics) CurrentLine(position float64) int {
	current := -1
	for i, line := range l.Lines {
		if line.At > position {
			break
		}
		current = i
	}
	return current
}
