package youtube

import (
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// YouTube Music's responses are deeply nested and their layout shifts between
// pages and over time. So these parsers look for the named pieces wherever they
// turn up instead of following one exact path.

const (
	bylineSeparator = " • "
	songVideoType   = "MUSIC_VIDEO_TYPE_ATV" // A song, as opposed to a video.
	lyricsPrefix    = "MPLY"
)

var durationPattern = regexp.MustCompile(`^\d+(:\d{2})+$`)

// dig follows a path of map keys and slice indexes, returning nil if it can't.
func dig(value any, path ...any) any {
	for _, step := range path {
		switch key := step.(type) {
		case string:
			object, ok := value.(map[string]any)
			if !ok {
				return nil
			}
			value = object[key]
		case int:
			items, ok := value.([]any)
			if !ok || key < 0 || key >= len(items) {
				return nil
			}
			value = items[key]
		}
	}
	return value
}

func digString(value any, path ...any) string {
	text, _ := dig(value, path...).(string)
	return text
}

// collect returns every value stored under key, in a repeatable order. A list's
// items stay in order, and a map's keys are walked alphabetically because Go
// would otherwise visit them differently each time.
func collect(value any, key string) []any {
	var found []any
	var visit func(any)
	visit = func(current any) {
		switch typed := current.(type) {
		case map[string]any:
			if match, ok := typed[key]; ok {
				found = append(found, match)
			}
			for _, name := range slices.Sorted(maps.Keys(typed)) {
				visit(typed[name])
			}
		case []any:
			for _, item := range typed {
				visit(item)
			}
		}
	}
	visit(value)
	return found
}

// runsText joins a block of text, which YouTube splits into pieces called runs.
func runsText(value any) string {
	runs, _ := dig(value, "runs").([]any)
	var text strings.Builder
	for _, run := range runs {
		text.WriteString(digString(run, "text"))
	}
	if text.Len() == 0 {
		return digString(value, "simpleText")
	}
	return text.String()
}

func parseDuration(text string) int {
	text = strings.TrimSpace(text)
	if !durationPattern.MatchString(text) {
		return 0
	}
	total := 0
	for part := range strings.SplitSeq(text, ":") {
		number, _ := strconv.Atoi(part)
		total = total*60 + number
	}
	return total
}

// reportsSignedOut looks for YouTube's own note about whether the request came
// from a signed-in user.
func reportsSignedOut(data any) bool {
	services, _ := dig(data, "responseContext", "serviceTrackingParams").([]any)
	for _, service := range services {
		params, _ := dig(service, "params").([]any)
		for _, param := range params {
			if digString(param, "key") == "logged_in" {
				return digString(param, "value") == "0"
			}
		}
	}
	return false
}

func parseTracks(data any) []Track {
	var tracks []Track
	for _, item := range collect(data, "musicResponsiveListItemRenderer") {
		if track, ok := parseListItem(item); ok {
			tracks = append(tracks, track)
		}
	}
	return tracks
}

func parseListItem(item any) (Track, bool) {
	if digString(item, "musicItemRendererDisplayPolicy") == "MUSIC_ITEM_RENDERER_DISPLAY_POLICY_GREY_OUT" {
		return Track{}, false // No longer available.
	}
	first := dig(item, "flexColumns", 0, "musicResponsiveListItemFlexColumnRenderer", "text")
	id := digString(item, "playlistItemData", "videoId")
	if id == "" {
		id = digString(first, "runs", 0, "navigationEndpoint", "watchEndpoint", "videoId")
	}
	title := runsText(first)
	if id == "" || title == "" {
		return Track{}, false
	}
	byline := strings.Split(runsText(dig(item, "flexColumns", 1, "musicResponsiveListItemFlexColumnRenderer", "text")), bylineSeparator)
	track := Track{ID: id, Title: title, Artist: strings.TrimSpace(byline[0])}
	// Search results put the length in the byline, playlists in a column of its own.
	track.Duration = parseDuration(byline[len(byline)-1])
	if track.Duration == 0 {
		track.Duration = parseDuration(runsText(dig(item, "fixedColumns", 0, "musicResponsiveListItemFixedColumnRenderer", "text")))
	}
	return track, true
}

// parsePage reads one batch of a playlist. A playlist page also carries other
// shelves, such as suggestions, with rows and continuation tokens of their own,
// so only the playlist's own list may be looked at.
func parsePage(data any) Page {
	var page Page
	for _, item := range playlistItems(data) {
		if token := digString(item, "continuationItemRenderer", "continuationEndpoint", "continuationCommand", "token"); token != "" {
			page.Next = token
			continue
		}
		if track, ok := parseListItem(dig(item, "musicResponsiveListItemRenderer")); ok {
			page.Tracks = append(page.Tracks, track)
		}
	}
	return page
}

func playlistItems(data any) []any {
	lookups := []struct{ container, list string }{
		{"musicPlaylistShelfRenderer", "contents"},       // The first page.
		{"appendContinuationItemsAction", "continuationItems"}, // Later pages.
		{"musicPlaylistShelfContinuation", "contents"},   // Later pages, older layout.
	}
	for _, lookup := range lookups {
		if containers := collect(data, lookup.container); len(containers) > 0 {
			items, _ := dig(containers[0], lookup.list).([]any)
			return items
		}
	}
	return nil
}

func parseLibrary(data any) []Collection {
	collections := []Collection{{ID: LikedSongsID, Title: "Liked songs"}}
	for _, item := range collect(data, "musicTwoRowItemRenderer") {
		id := digString(item, "navigationEndpoint", "browseEndpoint", "browseId")
		title := runsText(dig(item, "title"))
		if !strings.HasPrefix(id, "VL") || title == "" || id == LikedSongsID || id == episodesID {
			continue
		}
		collections = append(collections, Collection{ID: id, Title: title})
	}
	return collections
}

func parseWatch(data any, id string) Watch {
	watch := Watch{}
	seen := map[string]bool{id: true}
	for _, item := range collect(data, "playlistPanelVideoRenderer") {
		endpoint := dig(item, "navigationEndpoint", "watchEndpoint")
		kind := digString(endpoint, "watchEndpointMusicSupportedConfigs", "watchEndpointMusicConfig", "musicVideoType")
		itemID := digString(item, "videoId")
		title := runsText(dig(item, "title"))
		if kind != songVideoType || itemID == "" || title == "" || seen[itemID] {
			continue
		}
		seen[itemID] = true
		byline := strings.Split(runsText(dig(item, "longBylineText")), bylineSeparator)
		watch.Radio = append(watch.Radio, Track{
			ID:       itemID,
			Title:    title,
			Artist:   strings.TrimSpace(byline[0]),
			Duration: parseDuration(runsText(dig(item, "lengthText"))),
		})
	}
	for _, browseID := range collect(data, "browseId") {
		if text, _ := browseID.(string); strings.HasPrefix(text, lyricsPrefix) {
			watch.LyricsID = text
			break
		}
	}
	if statuses := collect(data, "likeStatus"); len(statuses) > 0 {
		watch.Liked = statuses[0] == "LIKE"
	}
	return watch
}

func parseLyrics(data any) string {
	for _, shelf := range collect(data, "musicDescriptionShelfRenderer") {
		if text := runsText(dig(shelf, "description")); text != "" {
			return text
		}
	}
	return ""
}
