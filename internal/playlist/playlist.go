// Package playlist holds the play queue: tracks and a position in them.
package playlist

import (
	"math/rand/v2"
	"slices"

	"github.com/jithin-jz/ytune/internal/youtube"
)

// Repeat says what happens at the end of a track or the queue.
type Repeat int

// The repeat modes, in the order the shortcut cycles through them.
const (
	RepeatOff Repeat = iota
	RepeatAll
	RepeatOne
	repeatModes
)

// Playlist is an ordered list of tracks with a current position.
type Playlist struct {
	Tracks   []youtube.Track
	Index    int // Position of the current track, or -1 before the first.
	Repeat   Repeat
	Shuffled bool

	// unshuffled keeps the upcoming tracks in their proper order, so that turning
	// shuffle off can put them back.
	unshuffled []youtube.Track
}

// New returns an empty playlist.
func New() *Playlist {
	return &Playlist{Index: -1}
}

// Current returns the track at the current position.
func (p *Playlist) Current() (youtube.Track, bool) {
	if p.Index >= 0 && p.Index < len(p.Tracks) {
		return p.Tracks[p.Index], true
	}
	return youtube.Track{}, false
}

// Upcoming returns the track after the current one.
func (p *Playlist) Upcoming() (youtube.Track, bool) {
	if next := p.Index + 1; next < len(p.Tracks) {
		return p.Tracks[next], true
	}
	if p.Repeat != RepeatOff && len(p.Tracks) > 0 {
		return p.Tracks[0], true
	}
	return youtube.Track{}, false
}

// Add puts tracks at the end.
func (p *Playlist) Add(tracks ...youtube.Track) {
	if p.Shuffled && p.Index >= 0 {
		p.unshuffled = append(p.unshuffled, tracks...)
		p.Tracks = append(p.Tracks, tracks...)
		shuffle(p.Tracks[min(p.Index+1, len(p.Tracks)):])
		return
	}
	p.Tracks = append(p.Tracks, tracks...)
}

// Replace makes tracks the whole queue, playing from index. Shuffle applies to
// everything after it.
func (p *Playlist) Replace(tracks []youtube.Track, index int) {
	p.Tracks = slices.Clone(tracks)
	p.Index = index
	p.unshuffled = nil
	if p.Shuffled {
		p.shuffleUpcoming()
	}
}

// Jump moves to the track at index.
func (p *Playlist) Jump(index int) {
	p.Index = index
}

// Advance moves to the next track, reporting whether there was one.
func (p *Playlist) Advance() bool {
	if p.Index+1 < len(p.Tracks) {
		p.Index++
		return true
	}
	if p.Repeat != RepeatOff && len(p.Tracks) > 0 {
		p.Index = 0
		return true
	}
	return false
}

// Back moves to the previous track, reporting whether there was one.
func (p *Playlist) Back() bool {
	if p.Index <= 0 {
		return false
	}
	p.Index--
	return true
}

// Remove deletes the track at index and reports whether it was the current one.
// After removing the current track the position sits just before its old slot,
// so Advance moves on to whatever followed it.
func (p *Playlist) Remove(index int) bool {
	removed := p.Tracks[index]
	wasCurrent := index == p.Index
	p.Tracks = slices.Delete(p.Tracks, index, index+1)
	if index <= p.Index {
		p.Index--
	}
	if at := slices.Index(p.unshuffled, removed); at >= 0 {
		p.unshuffled = slices.Delete(p.unshuffled, at, at+1)
	}
	return wasCurrent
}

// CycleRepeat moves to the next repeat mode.
func (p *Playlist) CycleRepeat() {
	p.Repeat = (p.Repeat + 1) % repeatModes
}

// SetShuffle turns shuffle on or off. The current track stays where it is.
func (p *Playlist) SetShuffle(on bool) {
	if on == p.Shuffled {
		return
	}
	p.Shuffled = on
	if on {
		p.shuffleUpcoming()
		return
	}
	if p.unshuffled != nil {
		p.Tracks = append(p.Tracks[:p.Index+1:p.Index+1], p.unshuffled...)
		p.unshuffled = nil
	}
}

func (p *Playlist) shuffleUpcoming() {
	start := min(p.Index+1, len(p.Tracks))
	p.unshuffled = slices.Clone(p.Tracks[start:])
	shuffle(p.Tracks[start:])
}

func shuffle(tracks []youtube.Track) {
	rand.Shuffle(len(tracks), func(i, j int) { tracks[i], tracks[j] = tracks[j], tracks[i] })
}
