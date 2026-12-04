// Package youtube finds music on YouTube Music and locates its audio.
package youtube

// Track is one playable song.
type Track struct {
	ID       string
	Title    string
	Artist   string
	Duration int // Seconds, or 0 if unknown.
}

// URL returns the track's YouTube address. It's the www address on purpose:
// stream URLs found through a music.youtube.com address get rejected.
func (t Track) URL() string {
	return "https://www.youtube.com/watch?v=" + t.ID
}

// Collection is a playlist in the user's library.
type Collection struct {
	ID    string
	Title string
}

// Page is one batch of a collection's tracks. Next is empty on the last one.
type Page struct {
	Tracks []Track
	Next   string
}

// Watch is what YouTube Music says about a song once it starts playing.
type Watch struct {
	Radio    []Track // Songs like this one.
	LyricsID string  // Empty if it has no lyrics there.
	Liked    bool
}
