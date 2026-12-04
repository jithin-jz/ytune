package youtube

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	musicOrigin    = "https://music.youtube.com"
	requestTimeout = 15 * time.Second
	userAgent      = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"

	// songsOnly limits a search to songs, leaving out videos, podcasts and so on.
	songsOnly = "EgWKAQIIAWoKEAkQBRAKEAMQBA=="
	// LikedSongsID is the collection holding the songs the user has liked.
	LikedSongsID = "VLLM"
	libraryID    = "FEmusic_liked_playlists"
	// episodesID is the "Episodes for later" list, which holds podcasts.
	episodesID = "VLSE"
)

// ErrSignedOut means YouTube Music no longer accepts the session.
var ErrSignedOut = errors.New("signed out of YouTube Music")

var errUnreachable = errors.New("could not reach YouTube Music, check your connection")

type session struct {
	cookie  string
	sapisid string
}

// API talks to YouTube Music the way its website does.
type API struct {
	ctx     context.Context
	base    string
	client  *http.Client
	now     func() time.Time
	session atomic.Pointer[session]
}

// NewAPI returns an API with no session. Cancelling ctx stops any request.
func NewAPI(ctx context.Context) *API {
	return &API{
		ctx:    ctx,
		base:   musicOrigin,
		client: &http.Client{Timeout: requestTimeout},
		now:    time.Now,
	}
}

// UseSession sets the Cookie header of the signed-in session.
func (a *API) UseSession(cookie string) {
	a.session.Store(&session{cookie: cookie, sapisid: sapisid(cookie)})
}

// sapisid finds the cookie that YouTube's request signature is made from.
func sapisid(cookie string) string {
	var fallback string
	for pair := range strings.SplitSeq(cookie, "; ") {
		name, value, _ := strings.Cut(pair, "=")
		switch name {
		case "__Secure-3PAPISID":
			return value
		case "SAPISID":
			fallback = value
		}
	}
	return fallback
}

func authorization(sapisid string, now time.Time) string {
	stamp := strconv.FormatInt(now.Unix(), 10)
	sum := sha1.Sum([]byte(stamp + " " + sapisid + " " + musicOrigin))
	return fmt.Sprintf("SAPISIDHASH %s_%x", stamp, sum)
}

func (a *API) call(endpoint string, payload map[string]any) (any, error) {
	current := a.session.Load()
	if current == nil || current.sapisid == "" {
		return nil, ErrSignedOut
	}
	now := a.now().UTC()
	payload["context"] = map[string]any{"client": map[string]any{
		"clientName":    "WEB_REMIX",
		"clientVersion": "1." + now.Format("20060102") + ".01.00",
		"hl":            "en",
	}}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	url := a.base + "/youtubei/v1/" + endpoint + "?prettyPrint=false"
	request, err := http.NewRequestWithContext(a.ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("Origin", musicOrigin)
	request.Header.Set("X-Origin", musicOrigin)
	request.Header.Set("X-Goog-AuthUser", "0")
	request.Header.Set("Cookie", current.cookie)
	request.Header.Set("Authorization", authorization(current.sapisid, now))

	response, err := a.client.Do(request)
	if err != nil {
		return nil, errUnreachable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return nil, ErrSignedOut
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("YouTube Music answered with an error (%s)", response.Status)
	}
	var data any
	if err := json.NewDecoder(response.Body).Decode(&data); err != nil {
		return nil, errUnreachable
	}
	if reportsSignedOut(data) {
		return nil, ErrSignedOut
	}
	return data, nil
}

// Search returns the songs matching query. Videos are never included.
func (a *API) Search(query string) ([]Track, error) {
	data, err := a.call("search", map[string]any{"query": query, "params": songsOnly})
	if err != nil {
		return nil, err
	}
	return parseTracks(data), nil
}

// Library returns the user's playlists, with their liked songs first.
func (a *API) Library() ([]Collection, error) {
	data, err := a.call("browse", map[string]any{"browseId": libraryID})
	if err != nil {
		return nil, err
	}
	return parseLibrary(data), nil
}

// Tracks returns one page of a collection. token is empty for the first page and
// the previous page's Next after that.
func (a *API) Tracks(id, token string) (Page, error) {
	payload := map[string]any{"browseId": id}
	if token != "" {
		payload = map[string]any{"continuation": token}
	}
	data, err := a.call("browse", payload)
	if err != nil {
		return Page{}, err
	}
	return parsePage(data), nil
}

// Watch returns what's known about a song that's starting to play.
func (a *API) Watch(t Track) (Watch, error) {
	data, err := a.call("next", map[string]any{
		"videoId":                       t.ID,
		"playlistId":                    "RDAMVM" + t.ID,
		"params":                        "wAEB",
		"isAudioOnly":                   true,
		"enablePersistentPlaylistPanel": true,
		"tunerSettingValue":             "AUTOMIX_SETTING_NORMAL",
	})
	if err != nil {
		return Watch{}, err
	}
	return parseWatch(data, t.ID), nil
}

// SetLiked adds a song to the user's liked songs or removes it.
func (a *API) SetLiked(t Track, liked bool) error {
	endpoint := "like/removelike"
	if liked {
		endpoint = "like/like"
	}
	_, err := a.call(endpoint, map[string]any{"target": map[string]any{"videoId": t.ID}})
	return err
}

// Lyrics returns the plain lyrics stored under id, or "" if there are none.
func (a *API) Lyrics(id string) (string, error) {
	data, err := a.call("browse", map[string]any{"browseId": id})
	if err != nil {
		return "", err
	}
	return parseLyrics(data), nil
}
