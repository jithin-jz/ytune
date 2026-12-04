package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jithin-jz/ytune/internal/youtube"
)

var song = youtube.Track{ID: "x", Title: "Believer (Official Music Video)", Artist: "Imagine Dragons & Friend", Duration: 204}

// service stands in for LRCLIB. get and search are what its two endpoints answer
// with, and a nil get means a 404.
type service struct {
	get     *record
	search  []record
	failing bool
	queries []string
}

func newClient(t *testing.T, s *service, plain func(string) (string, error)) *Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.queries = append(s.queries, r.URL.Path+" "+r.URL.Query().Get("track_name")+"|"+r.URL.Query().Get("artist_name")+"|"+r.URL.Query().Get("duration")+"|"+r.Header.Get("User-Agent"))
		switch {
		case s.failing:
			http.Error(w, "down", http.StatusBadGateway)
		case r.URL.Path == "/api/search":
			json.NewEncoder(w).Encode(s.search)
		case s.get == nil:
			http.NotFound(w, r)
		default:
			json.NewEncoder(w).Encode(s.get)
		}
	}))
	t.Cleanup(server.Close)
	if plain == nil {
		plain = func(string) (string, error) { return "", nil }
	}
	client := New(context.Background(), "ytune-test", plain)
	client.base = server.URL
	return client
}

func TestTimedLyricsAreRead(t *testing.T) {
	s := &service{get: &record{SyncedLyrics: "[ar:Someone]\n[00:12.50] First line\n[01:02.00] Second line\n"}}
	got, err := newClient(t, s, nil).Find(song, "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Synced || len(got.Lines) != 2 || got.Lines[0].At != 12.5 || got.Lines[1].At != 62 || got.Lines[1].Text != "Second line" {
		t.Fatalf("got %+v", got)
	}
}

func TestTheSearchIsMadeWithTheSongsRealNameAndMainArtist(t *testing.T) {
	s := &service{get: &record{SyncedLyrics: "[00:01.00] x"}}
	if _, err := newClient(t, s, nil).Find(song, ""); err != nil {
		t.Fatal(err)
	}
	if want := "/api/get Believer|Imagine Dragons|204|ytune-test"; s.queries[0] != want {
		t.Fatalf("got %q, want %q", s.queries[0], want)
	}
}

func TestAMissIsSearchedForByNameAndLength(t *testing.T) {
	s := &service{search: []record{
		{Duration: 300, SyncedLyrics: "[00:01.00] Wrong recording"},
		{Duration: 206, PlainLyrics: "Untimed"},
		{Duration: 203, SyncedLyrics: "[00:01.00] Right recording"},
	}}
	got, err := newClient(t, s, nil).Find(song, "")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Synced || got.Lines[0].Text != "Right recording" {
		t.Fatalf("got %+v", got)
	}
}

func TestUntimedLyricsAreUsedWhenThatIsAllThereIs(t *testing.T) {
	s := &service{search: []record{{Duration: 204, PlainLyrics: "One\n[00:12.15] Two"}}}
	got, err := newClient(t, s, nil).Find(song, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Synced || len(got.Lines) != 2 || got.Lines[1].Text != "Two" {
		t.Fatalf("got %+v", got)
	}
}

func TestInstrumentalsAreSaidToBe(t *testing.T) {
	s := &service{get: &record{Instrumental: true}}
	got, err := newClient(t, s, nil).Find(song, "")
	if err != nil || !got.Instrumental {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestYouTubeMusicsLyricsAreTheFallback(t *testing.T) {
	var asked string
	plain := func(id string) (string, error) {
		asked = id
		return "From YouTube\n\nSecond verse", nil
	}
	got, err := newClient(t, &service{}, plain).Find(song, "MPLYabc")
	if err != nil {
		t.Fatal(err)
	}
	if asked != "MPLYabc" || got.Synced || len(got.Lines) != 3 || got.Lines[0].Text != "From YouTube" {
		t.Fatalf("asked %q, got %+v", asked, got)
	}
}

func TestSongsWithNoLyricsAnywhereSaySo(t *testing.T) {
	if _, err := newClient(t, &service{}, nil).Find(song, "MPLYabc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestAnExpiredSignInIsPassedOn(t *testing.T) {
	plain := func(string) (string, error) { return "", youtube.ErrSignedOut }
	if _, err := newClient(t, &service{}, plain).Find(song, "MPLYabc"); !errors.Is(err, youtube.ErrSignedOut) {
		t.Fatalf("got %v", err)
	}
}

func TestAnOutageIsNotReportedAsNoLyrics(t *testing.T) {
	_, err := newClient(t, &service{failing: true}, nil).Find(song, "")
	if err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestCleanTitleOnlyRemovesNotesAboutTheUpload(t *testing.T) {
	for title, want := range map[string]string{
		"Believer (Official Music Video)": "Believer",
		"Song [Lyric Video]":              "Song",
		"Song (feat. Someone)":            "Song",
		"Song (Remastered 2011)":          "Song",
		"(I Can't Get No) Satisfaction":   "(I Can't Get No) Satisfaction",
		"Malare":                          "Malare",
	} {
		if got := cleanTitle(title); got != want {
			t.Errorf("%q: got %q", title, got)
		}
	}
}

func TestFirstArtist(t *testing.T) {
	for artist, want := range map[string]string{
		"A, B & C":   "A",
		"A & B":      "A",
		"A x B":      "A",
		"A feat. B":  "A",
		"Solo Name":  "Solo Name",
		"Axl Rose":   "Axl Rose",
	} {
		if got := firstArtist(artist); got != want {
			t.Errorf("%q: got %q", artist, got)
		}
	}
}

func TestLinesWithSeveralTimestampsAreRepeatedInOrder(t *testing.T) {
	lines := parseSynced("[00:20.00][00:05.00] Chorus\n[00:10.00] Verse")
	if len(lines) != 3 || lines[0].At != 5 || lines[1].Text != "Verse" || lines[2].At != 20 {
		t.Fatalf("got %+v", lines)
	}
}

func TestCurrentLineFollowsThePosition(t *testing.T) {
	l := Lyrics{Synced: true, Lines: []Line{{At: 10}, {At: 20}, {At: 30}}}
	for position, want := range map[float64]int{0: -1, 10: 0, 19.9: 0, 25: 1, 500: 2} {
		if got := l.CurrentLine(position); got != want {
			t.Errorf("%v: got %d", position, got)
		}
	}
}
