package ui

// The keyboard shortcuts. Change a value here to rebind that action.
const (
	keySearch      = "/"
	keyLyrics      = "l"
	keyPause       = "space"
	keyEnqueue     = "a"
	keyRemove      = "d"
	keyNext        = "n"
	keyPrevious    = "b"
	keySeekBack    = "left"
	keySeekForward = "right"
	keyVolumeDown  = "-"
	keyVolumeUp    = "+"
	keyVolumeUpAlt = "=" // The same physical key as + without Shift.
	keyShuffle     = "s"
	keyRepeat      = "r"
	keyLike        = "f"
	keyHelp        = "?"
	keyQuit        = "q"
	keyBack        = "esc"
	keyBackAlt     = "backspace"
	keyNextView    = "tab"
	keyPrevView    = "shift+tab"
)

const (
	seekSeconds = 5
	volumeStep  = 5
)

type hint struct{ key, label string }

// helpItems is everything the help screen lists.
var helpItems = []hint{
	{"up down", "move"},
	{"enter", "play or open"},
	{keyBack, "go back"},
	{keyNextView, "next tab"},
	{keySearch, "search"},
	{keyPause, "pause"},
	{"left right", "seek"},
	{keyNext + " " + keyPrevious, "next or previous"},
	{keyVolumeDown + " " + keyVolumeUp, "volume"},
	{keyEnqueue, "add to queue"},
	{keyRemove, "remove from queue"},
	{keyShuffle, "shuffle"},
	{keyRepeat, "repeat"},
	{keyLike, "like"},
	{keyLyrics, "lyrics"},
	{keyQuit, "quit"},
}

// The short lists along the bottom of the screen, which change with what's on
// it. They're kept short enough to fit a standard 80-column window.
var (
	hintsSignIn  = []hint{{"enter", "sign in"}, {keyQuit, "quit"}}
	hintsTyping  = []hint{{"enter", "search"}, {keyBack, "cancel"}}
	hintsHelp    = []hint{{"any key", "close"}}
	hintsLibrary = []hint{{"enter", "open"}, {keySearch, "search"}, {keyHelp, "keys"}, {keyQuit, "quit"}}
	hintsSongs   = []hint{{"enter", "play"}, {keyEnqueue, "queue"}, {keySearch, "search"}, {keyLyrics, "lyrics"}, {keyHelp, "keys"}, {keyQuit, "quit"}}
	hintsQueue   = []hint{{"enter", "play"}, {keyRemove, "remove"}, {keyShuffle, "shuffle"}, {keyRepeat, "repeat"}, {keyHelp, "keys"}, {keyQuit, "quit"}}
	hintsLyrics  = []hint{{keyLyrics, "close"}, {keyPause, "pause"}, {keyNext, "next"}, {keyHelp, "keys"}, {keyQuit, "quit"}}
)
