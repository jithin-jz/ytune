package ui

import "charm.land/lipgloss/v2"

// The colors. Change them here to restyle the whole app.
var (
	colorAccent = lipgloss.Color("#FF4E6B") // The selection, progress and active tab.
	colorMuted  = lipgloss.Color("#8A8A8A") // Secondary text.
	colorFaint  = lipgloss.Color("#4E4E4E") // Dividing lines.
	colorError  = lipgloss.Color("#FF5F5F") // Error messages.
)

var (
	styleAccent   = lipgloss.NewStyle().Foreground(colorAccent)
	styleSelected = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleHeading  = lipgloss.NewStyle().Bold(true)
	styleMuted    = lipgloss.NewStyle().Foreground(colorMuted)
	styleFaint    = lipgloss.NewStyle().Foreground(colorFaint)
	styleError    = lipgloss.NewStyle().Foreground(colorError)
)
