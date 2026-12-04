package ui

// row is one line of a list: a title and, optionally, a little about it.
type row struct {
	title  string
	detail string
}

// list is a scrolling list of rows with a highlighted one.
type list struct {
	rows   []row
	cursor int
	offset int // The first visible row.
}

func (l *list) setRows(rows []row, height int) {
	l.rows = rows
	l.clamp(height)
}

// clamp keeps the cursor on a real row and that row on screen.
func (l *list) clamp(height int) {
	l.cursor = max(min(l.cursor, len(l.rows)-1), 0)
	if l.cursor < l.offset {
		l.offset = l.cursor
	}
	if l.cursor >= l.offset+height {
		l.offset = l.cursor - height + 1
	}
	l.offset = max(min(l.offset, len(l.rows)-height), 0)
}

// navigate handles the movement keys, reporting whether key was one of them.
func (l *list) navigate(key string, height int) bool {
	switch key {
	case "up", "k":
		l.cursor--
	case "down", "j":
		l.cursor++
	case "pgup":
		l.cursor -= height
	case "pgdown":
		l.cursor += height
	case "home":
		l.cursor = 0
	case "end":
		l.cursor = len(l.rows) - 1
	default:
		return false
	}
	l.clamp(height)
	return true
}

// render draws the visible rows. playing says which row is the song playing now,
// and can be nil.
func (l *list) render(width, height int, playing func(int) bool) []string {
	lines := make([]string, 0, height)
	for i := l.offset; i < len(l.rows) && len(lines) < height; i++ {
		lines = append(lines, renderRow(l.rows[i], i == l.cursor, playing != nil && playing(i), width))
	}
	return lines
}

func renderRow(r row, selected, playing bool, width int) string {
	title := r.title
	if playing {
		title = "♪ " + title
	}
	marker := "  "
	switch {
	case selected:
		marker = styleSelected.Render("› ")
		title = styleSelected.Render(title)
	case playing:
		title = styleAccent.Render(title)
	}
	line := marker + title
	if r.detail != "" {
		line += styleMuted.Render(" · " + r.detail)
	}
	return fit(line, width)
}
