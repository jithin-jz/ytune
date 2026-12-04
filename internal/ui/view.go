package ui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jithin-jz/ytune/internal/playlist"
)

// The layout deliberately keeps nothing to the right of a song title: no second
// column and no right-hand border. Terminals disagree by a few columns on how
// wide Hindi or Malayalam text is, and no measurement matches them all, so
// anything drawn after a title would land in the wrong place on some of them.
const (
	// The rows around the main area: the tabs and the blank row under them, a
	// dividing line, the two rows of the player and the hints.
	chromeRows = 6
	// A heading, or the search box, and the blank row under it.
	headerRows  = 2
	sidePadding = 1
	searchRow   = 2 // Which row of the screen the search box is on.

	// Below this the progress line can't fit a track that's over an hour long.
	minWidth  = 40
	minHeight = 12

	helpKeyWidth = 12
	helpColumn   = 34
	// How far above the main area's top the current lyric sits, as a fraction.
	lyricsAnchor = 3
)

// View implements tea.Model.
func (m *Model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.WindowTitle = "ytune"
	if cursor := m.input.Cursor(); cursor != nil && m.typing && m.signedIn && !m.helpOpen && m.fitsScreen() {
		cursor.Position.X += sidePadding
		cursor.Position.Y += searchRow
		view.Cursor = cursor
	}
	return view
}

func (m *Model) fitsScreen() bool {
	return m.width >= minWidth && m.height >= minHeight
}

func (m *Model) render() string {
	if !m.fitsScreen() {
		return "The window is too small for ytune."
	}
	if !m.signedIn {
		return m.renderSignIn()
	}
	lines := []string{m.tabs(), strings.Repeat(" ", m.width)}
	lines = append(lines, m.rows(m.content(), m.contentHeight())...)
	lines = append(lines, styleFaint.Render(strings.Repeat("─", m.width)))
	lines = append(lines, m.rows(m.nowPlaying(m.contentWidth()), 2)...)
	lines = append(lines, m.footer())
	return strings.Join(lines, "\n")
}

func (m *Model) renderSignIn() string {
	content := []string{styleSelected.Render("ytune"), ""}
	if m.signingIn {
		content = append(content,
			"Sign in to YouTube Music in the "+m.browserName+" window that just opened.",
			"",
			styleMuted.Render("When you're done, close that window and ytune will carry on."),
		)
	} else {
		content = append(content,
			"Sign in to YouTube Music to start listening.",
			"",
			"Press Enter to continue with "+m.browserName+".",
		)
	}
	if m.signInError != "" {
		content = append(content, "", styleError.Render(m.signInError))
	}
	lines := m.rows(content, m.height-1)
	hints := hintsSignIn
	if m.signingIn {
		hints = nil
	}
	return strings.Join(append(lines, fit(" "+renderHints(hints), m.width)), "\n")
}

func (m *Model) tabs() string {
	parts := []string{styleSelected.Render("ytune")}
	for i, name := range viewNames {
		if view(i) == m.view {
			parts = append(parts, styleHeading.Render(name))
		} else {
			parts = append(parts, styleMuted.Render(name))
		}
	}
	return fit(" "+strings.Join(parts, "  "), m.width)
}

func (m *Model) contentWidth() int {
	return m.width - 2*sidePadding
}

func (m *Model) contentHeight() int {
	return max(m.height-chromeRows, 1)
}

func (m *Model) listHeight() int {
	return max(m.contentHeight()-headerRows, 1)
}

// rows indents lines and pads them with blank rows to exactly height.
func (m *Model) rows(lines []string, height int) []string {
	padding := strings.Repeat(" ", sidePadding)
	result := make([]string, 0, height)
	for i := range height {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		result = append(result, padding+fit(line, m.contentWidth())+padding)
	}
	return result
}

func (m *Model) content() []string {
	if m.helpOpen {
		return m.helpLines()
	}
	switch m.view {
	case viewLibrary:
		return m.libraryContent()
	case viewSearch:
		return m.searchContent()
	case viewQueue:
		return m.queueContent()
	}
	return m.lyricsContent()
}

func withHeader(header string, body []string) []string {
	return append([]string{header, ""}, body...)
}

func muted(text string) []string {
	return []string{styleMuted.Render(text)}
}

func (m *Model) playingTrack(tracks []string) func(int) bool {
	current, ok := m.playlist.Current()
	if !ok || !m.active {
		return nil
	}
	return func(i int) bool { return tracks[i] == current.ID }
}

func (m *Model) libraryContent() []string {
	width, height := m.contentWidth(), m.listHeight()
	open := m.opened()
	if open == nil {
		header := styleHeading.Render("Your library")
		if !m.libraryLoaded {
			return withHeader(header, muted("Loading..."))
		}
		return withHeader(header, m.libraryList.render(width, height, nil))
	}
	info := fmt.Sprintf(" · %d songs", len(open.tracks))
	if open.loading {
		info += ", loading more"
	}
	header := styleHeading.Render(open.title) + styleMuted.Render(info)
	if len(open.tracks) == 0 {
		if open.loading {
			return withHeader(header, muted("Loading..."))
		}
		return withHeader(header, muted("Nothing here yet."))
	}
	ids := make([]string, len(open.tracks))
	for i, track := range open.tracks {
		ids[i] = track.ID
	}
	return withHeader(header, open.list.render(width, height, m.playingTrack(ids)))
}

func (m *Model) searchContent() []string {
	header := m.input.View()
	switch {
	case m.searching && len(m.results) == 0:
		return withHeader(header, muted("Searching..."))
	case len(m.results) == 0:
		return withHeader(header, muted("Type a song or artist and press Enter."))
	}
	ids := make([]string, len(m.results))
	for i, track := range m.results {
		ids[i] = track.ID
	}
	return withHeader(header, m.resultsList.render(m.contentWidth(), m.listHeight(), m.playingTrack(ids)))
}

func (m *Model) queueContent() []string {
	count := len(m.playlist.Tracks)
	header := styleHeading.Render("Queue") + styleMuted.Render(fmt.Sprintf(" · %d songs", count))
	if count == 0 {
		return withHeader(header, muted("Songs you play or add will show up here."))
	}
	playing := func(i int) bool { return m.active && i == m.playlist.Index }
	return withHeader(header, m.queueList.render(m.contentWidth(), m.listHeight(), playing))
}

type lyricRow struct {
	text string
	line int // Which line of the lyrics this row belongs to.
}

func (m *Model) lyricRows(width int) []lyricRow {
	var rows []lyricRow
	for i, line := range m.lyrics.data.Lines {
		text := line.Text
		if text == "" {
			if m.lyrics.data.Synced {
				text = "♪" // A pause in the singing.
			}
			rows = append(rows, lyricRow{text, i})
			continue
		}
		for part := range strings.SplitSeq(ansi.WordwrapWc(text, width, ""), "\n") {
			rows = append(rows, lyricRow{part, i})
		}
	}
	return rows
}

func (m *Model) lyricsContent() []string {
	track, ok := m.playlist.Current()
	if !ok || !m.active {
		return withHeader(styleHeading.Render("Lyrics"), muted("Play a song to see its lyrics."))
	}
	header := styleHeading.Render(track.Title) + styleMuted.Render(" · "+track.Artist)
	if m.lyrics.trackID != track.ID {
		return withHeader(header, muted("Loading lyrics..."))
	}
	switch m.lyrics.status {
	case lyricsWaiting, lyricsLoading:
		return withHeader(header, muted("Loading lyrics..."))
	case lyricsMissing:
		return withHeader(header, muted("No lyrics found for this song."))
	case lyricsFailed:
		return withHeader(header, muted("Couldn't load the lyrics. Press l twice to try again."))
	}
	if m.lyrics.data.Instrumental {
		return withHeader(header, muted("This song is instrumental."))
	}
	return withHeader(header, m.renderLyrics())
}

func (m *Model) renderLyrics() []string {
	width, height := m.contentWidth(), m.listHeight()
	rows := m.lyricRows(width)
	current := -1
	if m.lyrics.data.Synced {
		current = m.lyrics.data.CurrentLine(m.status.Position)
	}
	offset := m.lyrics.offset
	if current >= 0 {
		// The line being sung stays a little above the middle.
		for i, item := range rows {
			if item.line == current {
				offset = max(i-height/lyricsAnchor, 0)
				break
			}
		}
	}
	offset = max(min(offset, len(rows)-height), 0)

	lines := make([]string, 0, height)
	for _, item := range rows[offset:min(offset+height, len(rows))] {
		switch {
		case !m.lyrics.data.Synced:
			lines = append(lines, item.text)
		case item.line == current:
			lines = append(lines, styleSelected.Render(item.text))
		default:
			lines = append(lines, styleMuted.Render(item.text))
		}
	}
	return lines
}

func (m *Model) helpLines() []string {
	entries := make([]string, len(helpItems))
	for i, item := range helpItems {
		entries[i] = styleAccent.Render(pad(item.key, helpKeyWidth)) + item.label
	}
	lines := []string{styleHeading.Render("Keyboard shortcuts"), ""}
	room := m.contentHeight() - headerRows
	if len(entries) <= room || m.contentWidth() < 2*helpColumn {
		return append(lines, entries...)
	}
	// Too short for one column, so use two.
	half := (len(entries) + 1) / 2
	for i := range half {
		line := fit(entries[i], helpColumn)
		if i+half < len(entries) {
			line += entries[i+half]
		}
		lines = append(lines, line)
	}
	return lines
}

func pad(text string, width int) string {
	return text + strings.Repeat(" ", max(width-len(text), 1))
}

func (m *Model) nowPlaying(width int) []string {
	track, ok := m.playlist.Current()
	if !m.active || !ok {
		return muted("Nothing playing")
	}
	title := track.Title + styleMuted.Render(" · "+track.Artist)
	if m.loading {
		dots := strings.Repeat(".", m.ticks%3+1)
		return []string{title, styleMuted.Render("Starting" + dots)}
	}
	icon := "▶"
	if m.status.Paused {
		icon = "⏸"
	}
	details := fmt.Sprintf("  %s / %s  vol %d",
		formatTime(m.status.Position), formatTime(m.status.Duration), m.status.Volume)
	// Short flags go on the end only when there's room for them.
	if flags := m.flags(); width-ansi.StringWidthWc(details+flags) >= 10 {
		details += flags
	}
	barWidth := max(width-ansi.StringWidthWc(details), 1)
	bar := progressBar(m.status.Position, m.status.Duration, barWidth)
	return []string{icon + " " + title, styleAccent.Render(bar) + details}
}

func (m *Model) flags() string {
	var flags strings.Builder
	if m.watch.liked {
		flags.WriteString("  ♥")
	}
	if m.playlist.Shuffled {
		flags.WriteString("  shuffle")
	}
	switch m.playlist.Repeat {
	case playlist.RepeatAll:
		flags.WriteString("  repeat")
	case playlist.RepeatOne:
		flags.WriteString("  repeat 1")
	}
	return flags.String()
}

func (m *Model) footer() string {
	if m.notice != "" {
		if m.noticeIsError {
			return fit(styleError.Render(" "+m.notice), m.width)
		}
		return fit(" "+m.notice, m.width)
	}
	return fit(" "+renderHints(m.hints()), m.width)
}

func (m *Model) hints() []hint {
	switch {
	case m.helpOpen:
		return hintsHelp
	case m.typing:
		return hintsTyping
	case m.view == viewQueue:
		return hintsQueue
	case m.view == viewLyrics:
		return hintsLyrics
	case m.view == viewLibrary && m.opened() == nil:
		return hintsLibrary
	}
	return hintsSongs
}

func renderHints(hints []hint) string {
	parts := make([]string, len(hints))
	for i, item := range hints {
		parts[i] = styleAccent.Render(item.key) + " " + styleMuted.Render(item.label)
	}
	return strings.Join(parts, "  ")
}

// fit cuts or pads a line to exactly width columns, ignoring color codes.
func fit(line string, width int) string {
	line = truncate(line, width)
	return line + strings.Repeat(" ", max(width-ansi.StringWidthWc(line), 0))
}

// truncate cuts a line down to width. TruncateWc alone isn't enough: it decides
// whether to cut by measuring with GraphemeWidth, so it can hand back a Hindi or
// Malayalam line that's still too long. Asking for less forces the cut.
func truncate(line string, width int) string {
	if ansi.StringWidthWc(line) <= width {
		return line
	}
	for limit := width; limit > 0; limit-- {
		if cut := ansi.TruncateWc(line, limit, "…"); ansi.StringWidthWc(cut) <= width {
			return cut
		}
	}
	return ""
}

// formatTime shows seconds as mm:ss or h:mm:ss. Negative means unknown.
func formatTime(seconds float64) string {
	if seconds < 0 {
		return "--:--"
	}
	total := int(seconds)
	hours, minutes, secs := total/3600, total/60%60, total%60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%02d:%02d", minutes, secs)
}

func progressBar(position, duration float64, width int) string {
	fraction := 0.0
	if position > 0 && duration > 0 {
		fraction = min(position/duration, 1)
	}
	filled := int(fraction*float64(width-1) + 0.5)
	return strings.Repeat("━", filled) + "●" + strings.Repeat("─", width-1-filled)
}
