// Package ui is the full-screen interface.
package ui

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/jithin-jz/ytune/internal/lyrics"
	"github.com/jithin-jz/ytune/internal/player"
	"github.com/jithin-jz/ytune/internal/playlist"
	"github.com/jithin-jz/ytune/internal/settings"
	"github.com/jithin-jz/ytune/internal/youtube"
)

const (
	tickInterval       = 500 * time.Millisecond
	lyricsTickInterval = 200 * time.Millisecond // Timed lyrics need a finer step.
	noticeDuration     = 4 * time.Second
	// How long the cursor must rest on a song before it's worth looking up.
	dwellDelay = 400 * time.Millisecond
	// A stream that ends further than this from the end of its song was cut off.
	// mpv reports a dropped connection as an ordinary end of file.
	cutOffMargin = 15.0
	// How many times a broken stream is looked up afresh before moving on.
	maxStreamRetries = 2
	// Songs failing one after another means the problem isn't the songs.
	maxFailuresInARow = 3
)

// Player is what the interface needs from the audio player. Its commands return
// straight away and take effect in the order they're called.
type Player interface {
	Play(url string, headers map[string]string, start float64)
	Stop()
	TogglePause()
	Seek(seconds float64)
	SetVolume(volume int)
	ChangeVolume(delta int)
	Status() (player.Status, error)
}

// Source is what the interface needs to find music. Its methods block, so
// they're only ever called from commands.
type Source interface {
	Search(query string) ([]youtube.Track, error)
	Library() ([]youtube.Collection, error)
	Tracks(id, token string) (youtube.Page, error)
	Watch(track youtube.Track) (youtube.Watch, error)
	SetLiked(track youtube.Track, liked bool) error
	Resolve(link string) ([]youtube.Track, error)
	Locate(track youtube.Track) (youtube.Audio, error)
	Prefetch(track youtube.Track)
	Forget(track youtube.Track)
	Find(track youtube.Track, lyricsID string) (lyrics.Lyrics, error)
}

// Auth signs the user in.
type Auth interface {
	BrowserName() string
	SignIn() error // Blocks until the user has finished.
}

// Options is what the interface starts from.
type Options struct {
	Player   Player
	Source   Source
	Auth     Auth
	SignedIn bool
	Startup  string // An optional search or link to open straight away.
	// Update is an optional background check for a newer yt-dlp, which returns
	// the new version if it installed one.
	Update   func() (string, error)
	Settings settings.Settings
}

type view int

const (
	viewLibrary view = iota
	viewSearch
	viewQueue
	viewLyrics
	viewCount
)

var viewNames = [viewCount]string{"Library", "Search", "Queue", "Lyrics"}

type (
	tickMsg     struct{}
	statusMsg   struct {
		status player.Status
		err    error
		token  int
	}
	libraryMsg struct {
		collections []youtube.Collection
		err         error
	}
	pageMsg struct {
		collection *collection
		page       youtube.Page
		err        error
	}
	searchMsg struct {
		seq    int
		query  string
		tracks []youtube.Track
		err    error
	}
	linkMsg struct {
		tracks []youtube.Track
		err    error
	}
	locatedMsg struct {
		token int
		audio youtube.Audio
		start float64 // Where to start playing, in seconds.
		err   error
	}
	watchMsg struct {
		trackID string
		watch   youtube.Watch
		err     error
	}
	lyricsMsg struct {
		trackID string
		lyrics  lyrics.Lyrics
		err     error
	}
	likedMsg struct {
		trackID string
		liked   bool
		err     error
	}
	signedInMsg      struct{ err error }
	dwellMsg         struct{ seq int }
	noticeExpiredMsg struct{ seq int }
	updatedMsg       struct{ version string }
)

// collection is a playlist that has been opened, kept so that it can be
// reopened without waiting.
type collection struct {
	id, title string
	tracks    []youtube.Track
	seen      map[string]bool // YouTube Music lists some songs twice.
	list      list
	loading   bool
	stale     bool
}

type watchState struct {
	done     bool
	lyricsID string
	liked    bool
}

type lyricsStatus int

const (
	lyricsWaiting lyricsStatus = iota // For the song's details to arrive.
	lyricsLoading
	lyricsReady
	lyricsMissing
	lyricsFailed
)

type lyricsState struct {
	trackID string
	status  lyricsStatus
	data    lyrics.Lyrics
	offset  int // How far untimed lyrics have been scrolled.
}

// Model is the whole state of the interface.
type Model struct {
	player  Player
	source  Source
	auth    Auth
	update  func() (string, error)
	startup string
	// after delivers msg once d has passed. Tests replace it to avoid waiting.
	after func(d time.Duration, msg tea.Msg) tea.Cmd

	signedIn    bool
	signingIn   bool
	signInError string
	browserName string

	view     view
	lastView view // Where closing the lyrics goes back to.
	helpOpen bool
	typing   bool
	width    int
	height   int
	ticks    int

	input textinput.Model

	library       []youtube.Collection
	libraryList   list
	libraryLoaded bool
	collections   map[string]*collection
	openID        string // The collection on screen, if any.

	results     []youtube.Track
	resultsList list
	searching   bool
	lastQuery   string
	searchSeq   int
	dwellSeq    int

	playlist    *playlist.Playlist
	queueList   list
	queueSource string // The collection the queue was started from.

	status    player.Status
	active    bool // A track is playing or being looked up.
	loading   bool
	loadToken int // Lets a finished lookup notice it was overtaken by a newer one.
	retries   int // How often the current track's stream has been replaced.
	failures  int // How many tracks in a row have failed.
	watch     watchState
	lyrics    lyricsState

	notice        string
	noticeIsError bool
	noticeSeq     int

	fatal error
}

// New returns the interface.
func New(o Options) *Model {
	input := textinput.New()
	input.Placeholder = "Search for a song, or paste a link"
	input.Prompt = "/ "
	input.SetVirtualCursor(false)
	styles := textinput.DefaultDarkStyles()
	styles.Focused.Text = lipgloss.NewStyle()
	styles.Blurred.Text = lipgloss.NewStyle()
	styles.Focused.Placeholder = styleMuted
	styles.Blurred.Placeholder = styleMuted
	styles.Focused.Prompt = styleAccent
	styles.Blurred.Prompt = styleMuted
	input.SetStyles(styles)

	queue := playlist.New()
	queue.Shuffled = o.Settings.Shuffle
	queue.Repeat = playlist.Repeat(o.Settings.Repeat)

	browserName := "your browser"
	if o.Auth != nil {
		browserName = o.Auth.BrowserName()
	}
	return &Model{
		player:      o.Player,
		source:      o.Source,
		auth:        o.Auth,
		update:      o.Update,
		startup:     o.Startup,
		signedIn:    o.SignedIn,
		browserName: browserName,
		after: func(d time.Duration, msg tea.Msg) tea.Cmd {
			return tea.Tick(d, func(time.Time) tea.Msg { return msg })
		},
		input:       input,
		collections: map[string]*collection{},
		playlist:    queue,
		status:      player.Status{Position: -1, Duration: -1, Volume: o.Settings.Volume},
	}
}

// Err returns the error that ended the program, if one did.
func (m *Model) Err() error {
	return m.fatal
}

// Settings returns the preferences to remember for next time.
func (m *Model) Settings() settings.Settings {
	return settings.Settings{
		Volume:  m.status.Volume,
		Shuffle: m.playlist.Shuffled,
		Repeat:  int(m.playlist.Repeat),
	}
}

// Filter is a tea.WithFilter function that keeps Bubble Tea measuring text one
// character at a time. Windows Terminal reports mode 2027, which would switch it
// to measuring by grapheme clusters, but that's far from how wide Indic text
// really is there: a Hindi title that takes up 24 columns measures as 17.
func Filter(_ tea.Model, msg tea.Msg) tea.Msg {
	if report, ok := msg.(tea.ModeReportMsg); ok && report.Mode == ansi.ModeUnicodeCore {
		return nil
	}
	return msg
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	m.player.SetVolume(m.status.Volume)
	cmds := []tea.Cmd{m.after(tickInterval, tickMsg{})}
	if m.update != nil {
		cmds = append(cmds, m.updateCmd())
	}
	if m.signedIn {
		cmds = append(cmds, m.begin())
	}
	return tea.Batch(cmds...)
}

// begin starts things off once there's a signed-in account.
func (m *Model) begin() tea.Cmd {
	cmds := []tea.Cmd{m.loadLibraryCmd()}
	if m.startup != "" {
		startup := m.startup
		m.startup = ""
		m.view = viewSearch
		m.input.SetValue(startup)
		cmds = append(cmds, m.submit(startup))
	}
	return tea.Batch(cmds...)
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.resize(msg.Width, msg.Height)
		return m, nil
	case tea.KeyPressMsg:
		return m, m.handleKey(msg)
	case tickMsg:
		m.ticks++
		return m, tea.Batch(m.statusCmd(), m.after(m.tickEvery(), tickMsg{}))
	case statusMsg:
		return m, m.handleStatus(msg)
	case libraryMsg:
		return m, m.handleLibrary(msg)
	case pageMsg:
		return m, m.handlePage(msg)
	case searchMsg:
		return m, m.handleSearch(msg)
	case linkMsg:
		return m, m.handleLink(msg)
	case locatedMsg:
		return m, m.handleLocated(msg)
	case watchMsg:
		return m, m.handleWatch(msg)
	case lyricsMsg:
		return m, m.handleLyrics(msg)
	case likedMsg:
		return m, m.handleLiked(msg)
	case signedInMsg:
		return m, m.handleSignedIn(msg)
	case dwellMsg:
		return m, m.handleDwell(msg)
	case noticeExpiredMsg:
		if msg.seq == m.noticeSeq {
			m.notice = ""
		}
		return m, nil
	case updatedMsg:
		return m, m.setNotice("Updated yt-dlp to "+msg.version, false)
	}
	// Anything else, such as pasted text, belongs to the search box.
	if m.typing {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

func (m *Model) resize(width, height int) {
	m.width, m.height = width, height
	m.input.SetWidth(max(m.contentWidth()-lipgloss.Width(m.input.Prompt)-1, 1))
	listHeight := m.listHeight()
	m.libraryList.clamp(listHeight)
	m.resultsList.clamp(listHeight)
	m.queueList.clamp(listHeight)
	for _, open := range m.collections {
		open.list.clamp(listHeight)
	}
}

func (m *Model) tickEvery() time.Duration {
	if m.view == viewLyrics && m.lyrics.data.Synced {
		return lyricsTickInterval
	}
	return tickInterval
}

// Keys.

func (m *Model) handleKey(msg tea.KeyPressMsg) tea.Cmd {
	key := msg.String()
	if key == "ctrl+c" {
		return tea.Quit
	}
	switch {
	case !m.signedIn:
		return m.handleSignInKey(key)
	case m.typing:
		return m.handleTypingKey(msg, key)
	case m.helpOpen:
		m.helpOpen = false
		return nil
	}
	if m.view == viewLyrics && m.scrollLyrics(key) {
		return nil
	}
	if selected, height := m.activeList(); selected != nil && selected.navigate(key, height) {
		return m.cursorMoved()
	}

	switch key {
	case keyQuit:
		return tea.Quit
	case keyHelp:
		m.helpOpen = true
	case keyNextView:
		return m.switchView((m.view + 1) % viewCount)
	case keyPrevView:
		return m.switchView((m.view + viewCount - 1) % viewCount)
	case "1", "2", "3", "4":
		return m.switchView(view(key[0] - '1'))
	case keySearch:
		m.view = viewSearch
		m.input.SetValue("")
		m.startTyping()
	case keyLyrics:
		if m.view == viewLyrics {
			return m.switchView(m.lastView)
		}
		m.lastView = m.view
		return m.switchView(viewLyrics)
	case keyBack, keyBackAlt:
		m.openID = ""
	case keyPause:
		m.player.TogglePause()
	case keySeekBack:
		m.player.Seek(-seekSeconds)
	case keySeekForward:
		m.player.Seek(seekSeconds)
	case keyVolumeDown:
		m.player.ChangeVolume(-volumeStep)
	case keyVolumeUp, keyVolumeUpAlt:
		m.player.ChangeVolume(volumeStep)
	case keyNext:
		if _, ok := m.playlist.Upcoming(); ok {
			return m.advance()
		}
	case keyPrevious:
		if m.playlist.Back() {
			return m.startCurrent()
		}
	case keyShuffle:
		m.playlist.SetShuffle(!m.playlist.Shuffled)
		m.refreshQueue()
		return m.prefetchCmd()
	case keyRepeat:
		m.playlist.CycleRepeat()
	case keyLike:
		return m.toggleLike()
	case keyEnqueue:
		if track, ok := m.highlighted(); ok {
			m.playlist.Add(track)
			return tea.Batch(m.queueChanged(), m.setNotice("Added to the queue", false))
		}
	case keyRemove:
		if m.view == viewQueue && len(m.playlist.Tracks) > 0 {
			if m.playlist.Remove(m.queueList.cursor) {
				return m.advance()
			}
			m.refreshQueue()
		}
	case "enter":
		return m.activate()
	}
	return nil
}

func (m *Model) handleTypingKey(msg tea.KeyPressMsg, key string) tea.Cmd {
	switch key {
	case "enter":
		text := strings.TrimSpace(m.input.Value())
		if text == "" {
			return nil
		}
		m.stopTyping()
		return m.submit(text)
	case keyBack:
		m.stopTyping()
		return nil
	case keyNextView:
		return m.switchView((m.view + 1) % viewCount)
	case keyPrevView:
		return m.switchView((m.view + viewCount - 1) % viewCount)
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd
}

func (m *Model) handleSignInKey(key string) tea.Cmd {
	if m.signingIn {
		return nil
	}
	switch key {
	case "enter":
		m.signingIn = true
		m.signInError = ""
		auth := m.auth
		return func() tea.Msg { return signedInMsg{auth.SignIn()} }
	case keyQuit:
		return tea.Quit
	}
	return nil
}

func (m *Model) switchView(v view) tea.Cmd {
	m.stopTyping()
	m.view = v
	switch v {
	case viewSearch:
		if len(m.results) == 0 {
			m.startTyping()
		}
	case viewLyrics:
		return m.ensureLyrics()
	}
	return nil
}

func (m *Model) startTyping() {
	m.typing = true
	m.input.Focus()
}

func (m *Model) stopTyping() {
	m.typing = false
	m.input.Blur()
}

// Lists.

func (m *Model) opened() *collection {
	if m.openID == "" {
		return nil
	}
	return m.collections[m.openID]
}

func (m *Model) activeList() (*list, int) {
	height := m.listHeight()
	switch m.view {
	case viewLibrary:
		if open := m.opened(); open != nil {
			return &open.list, height
		}
		return &m.libraryList, height
	case viewSearch:
		return &m.resultsList, height
	case viewQueue:
		return &m.queueList, height
	}
	return nil, 0
}

// highlighted returns the song under the cursor, outside the queue.
func (m *Model) highlighted() (youtube.Track, bool) {
	switch m.view {
	case viewLibrary:
		if open := m.opened(); open != nil && len(open.tracks) > 0 {
			return open.tracks[open.list.cursor], true
		}
	case viewSearch:
		if len(m.results) > 0 {
			return m.results[m.resultsList.cursor], true
		}
	}
	return youtube.Track{}, false
}

// cursorMoved arranges for the highlighted song to be looked up if the cursor
// stays there, so that pressing Enter on it doesn't have to wait. Waiting a
// moment first means holding an arrow key doesn't look up every row it passes.
func (m *Model) cursorMoved() tea.Cmd {
	if _, ok := m.highlighted(); !ok {
		return nil
	}
	m.dwellSeq++
	return m.after(dwellDelay, dwellMsg{m.dwellSeq})
}

func (m *Model) handleDwell(msg dwellMsg) tea.Cmd {
	if msg.seq != m.dwellSeq {
		return nil
	}
	if track, ok := m.highlighted(); ok {
		return m.prefetch(track)
	}
	return nil
}

func (m *Model) prefetch(track youtube.Track) tea.Cmd {
	source := m.source
	return func() tea.Msg {
		source.Prefetch(track)
		return nil
	}
}

func songRows(tracks []youtube.Track) []row {
	rows := make([]row, len(tracks))
	for i, track := range tracks {
		rows[i] = row{title: track.Title, detail: track.Artist}
	}
	return rows
}

// activate does what Enter means on the highlighted row.
func (m *Model) activate() tea.Cmd {
	switch m.view {
	case viewLibrary:
		if open := m.opened(); open != nil {
			if len(open.tracks) == 0 {
				return nil
			}
			return m.playFrom(open.tracks, open.list.cursor, open.id)
		}
		if len(m.library) > 0 {
			return m.openCollection(m.library[m.libraryList.cursor])
		}
	case viewSearch:
		if len(m.results) > 0 {
			// Just this song. The radio fills in what comes after it.
			return m.playFrom(m.results[m.resultsList.cursor:m.resultsList.cursor+1], 0, "")
		}
	case viewQueue:
		if len(m.playlist.Tracks) > 0 {
			m.playlist.Jump(m.queueList.cursor)
			return m.startCurrent()
		}
	}
	return nil
}

func (m *Model) playFrom(tracks []youtube.Track, index int, source string) tea.Cmd {
	m.playlist.Replace(tracks, index)
	m.queueSource = source
	return m.startCurrent()
}

// Library.

func (m *Model) loadLibraryCmd() tea.Cmd {
	source := m.source
	return func() tea.Msg {
		collections, err := source.Library()
		return libraryMsg{collections, err}
	}
}

func (m *Model) handleLibrary(msg libraryMsg) tea.Cmd {
	if msg.err != nil {
		return m.report(msg.err)
	}
	m.library = msg.collections
	m.libraryLoaded = true
	rows := make([]row, len(msg.collections))
	for i, item := range msg.collections {
		rows[i] = row{title: item.Title}
	}
	m.libraryList.setRows(rows, m.listHeight())
	return nil
}

func (m *Model) openCollection(item youtube.Collection) tea.Cmd {
	m.openID = item.ID
	if existing := m.collections[item.ID]; existing != nil && !existing.stale {
		return nil
	}
	open := &collection{id: item.ID, title: item.Title, seen: map[string]bool{}, loading: true}
	m.collections[item.ID] = open
	return m.pageCmd(open, "")
}

func (m *Model) pageCmd(open *collection, token string) tea.Cmd {
	source, id := m.source, open.id
	return func() tea.Msg {
		page, err := source.Tracks(id, token)
		return pageMsg{open, page, err}
	}
}

// handlePage shows each batch as it arrives, so a long list can be used straight
// away while the rest of it loads.
func (m *Model) handlePage(msg pageMsg) tea.Cmd {
	open := msg.collection
	if m.collections[open.id] != open {
		return nil
	}
	if msg.err != nil {
		open.loading = false
		return m.report(msg.err)
	}
	added := make([]youtube.Track, 0, len(msg.page.Tracks))
	for _, track := range msg.page.Tracks {
		if !open.seen[track.ID] {
			open.seen[track.ID] = true
			added = append(added, track)
		}
	}
	open.tracks = append(open.tracks, added...)
	open.list.setRows(songRows(open.tracks), m.listHeight())
	if m.queueSource == open.id {
		m.playlist.Add(added...)
		m.refreshQueue()
	}
	if msg.page.Next != "" {
		return m.pageCmd(open, msg.page.Next)
	}
	open.loading = false
	return nil
}

// Search.

func isURL(text string) bool {
	return strings.HasPrefix(text, "https://") || strings.HasPrefix(text, "http://")
}

func (m *Model) submit(text string) tea.Cmd {
	source := m.source
	if isURL(text) {
		return func() tea.Msg {
			tracks, err := source.Resolve(text)
			return linkMsg{tracks, err}
		}
	}
	m.searchSeq++
	seq := m.searchSeq
	m.searching = true
	return func() tea.Msg {
		tracks, err := source.Search(text)
		return searchMsg{seq, text, tracks, err}
	}
}

func (m *Model) handleSearch(msg searchMsg) tea.Cmd {
	if msg.seq != m.searchSeq {
		return nil
	}
	m.searching = false
	if msg.err != nil {
		return m.report(msg.err)
	}
	m.results = msg.tracks
	m.lastQuery = msg.query
	m.resultsList.cursor = 0
	m.resultsList.setRows(songRows(msg.tracks), m.listHeight())
	if len(msg.tracks) == 0 {
		m.startTyping()
		return m.setNotice("No songs found.", true)
	}
	// The top result is by far the likeliest one to be played.
	return m.prefetch(msg.tracks[0])
}

func (m *Model) handleLink(msg linkMsg) tea.Cmd {
	if msg.err != nil {
		return m.report(msg.err)
	}
	if len(msg.tracks) == 0 {
		return m.setNotice("Nothing to play at that link.", true)
	}
	m.playlist.Add(msg.tracks...)
	return tea.Batch(m.queueChanged(), m.setNotice(fmt.Sprintf("Added %d to the queue", len(msg.tracks)), false))
}

// Playback.

func (m *Model) queueChanged() tea.Cmd {
	m.refreshQueue()
	if !m.active {
		return m.advance()
	}
	if !m.loading {
		return m.prefetchCmd()
	}
	return nil
}

func (m *Model) refreshQueue() {
	m.queueList.setRows(songRows(m.playlist.Tracks), m.listHeight())
}

func (m *Model) advance() tea.Cmd {
	if m.playlist.Advance() {
		return m.startCurrent()
	}
	return m.goIdle()
}

func (m *Model) goIdle() tea.Cmd {
	m.loadToken++
	m.active, m.loading = false, false
	m.player.Stop()
	m.refreshQueue()
	return nil
}

func (m *Model) startCurrent() tea.Cmd {
	m.loadToken++
	m.active, m.loading = true, true
	m.retries = 0
	m.watch = watchState{}
	m.player.Stop()
	m.refreshQueue()

	track, _ := m.playlist.Current()
	cmds := []tea.Cmd{m.locateCmd(track, 0), m.watchCmd(track)}
	if m.view == viewLyrics {
		cmds = append(cmds, m.ensureLyrics())
	}
	return tea.Batch(cmds...)
}

func (m *Model) locateCmd(track youtube.Track, start float64) tea.Cmd {
	token, source := m.loadToken, m.source
	return func() tea.Msg {
		audio, err := source.Locate(track)
		return locatedMsg{token, audio, start, err}
	}
}

func (m *Model) watchCmd(track youtube.Track) tea.Cmd {
	source := m.source
	return func() tea.Msg {
		watch, err := source.Watch(track)
		return watchMsg{track.ID, watch, err}
	}
}

func (m *Model) handleLocated(msg locatedMsg) tea.Cmd {
	if msg.token != m.loadToken {
		return nil
	}
	if msg.err != nil {
		return m.trackFailed(msg.err.Error())
	}
	m.loading = false
	// The last position read belongs to the previous song.
	m.status.Position, m.status.Duration = -1, -1
	m.player.Play(msg.audio.URL, msg.audio.Headers, msg.start)
	return m.prefetchCmd()
}

// trackFailed moves past a track that can't be played, unless so many have
// failed in a row that carrying on would just burn through the queue.
func (m *Model) trackFailed(reason string) tea.Cmd {
	m.failures++
	if m.failures >= maxFailuresInARow {
		m.failures = 0
		m.goIdle()
		return m.setNotice("Playback stopped because several songs wouldn't play. Check your connection.", true)
	}
	return tea.Batch(m.setNotice(reason, true), m.advance())
}

// replaceStream gets a fresh stream for the current track after the old one broke
// and carries on from position.
func (m *Model) replaceStream(position float64) tea.Cmd {
	m.retries++
	m.loadToken++
	m.loading = true
	m.player.Stop()

	track, _ := m.playlist.Current()
	source := m.source
	locate := m.locateCmd(track, max(position, 0))
	return func() tea.Msg {
		source.Forget(track)
		return locate()
	}
}

// prefetchCmd finds the next track's audio while the current one plays, so that
// it starts straight away.
func (m *Model) prefetchCmd() tea.Cmd {
	if track, ok := m.playlist.Upcoming(); ok {
		return m.prefetch(track)
	}
	return nil
}

func (m *Model) statusCmd() tea.Cmd {
	token, p := m.loadToken, m.player
	return func() tea.Msg {
		status, err := p.Status()
		return statusMsg{status, err, token}
	}
}

func (m *Model) handleStatus(msg statusMsg) tea.Cmd {
	if errors.Is(msg.err, player.ErrClosed) {
		m.fatal = errors.New("mpv stopped unexpectedly")
		return tea.Quit
	}
	if msg.err != nil {
		return nil
	}
	last := m.status
	m.status = msg.status
	if msg.status.Position > 1 && !m.loading {
		m.failures = 0
	}
	// If the token changed, the user already moved on while this was in flight,
	// and advancing again would skip a track.
	if !msg.status.Finished || msg.token != m.loadToken || !m.active {
		return nil
	}
	broken := msg.status.Failed || m.cutOff(last)
	switch {
	case broken && m.retries < maxStreamRetries:
		return m.replaceStream(last.Position)
	case msg.status.Failed:
		track, _ := m.playlist.Current()
		return m.trackFailed("Couldn't play " + track.Title)
	case m.playlist.Repeat == playlist.RepeatOne:
		return m.startCurrent()
	}
	return m.advance()
}

// cutOff reports whether a stream that just ended stopped well short of the end
// of its song. last is the final status read while it was still playing.
func (m *Model) cutOff(last player.Status) bool {
	track, _ := m.playlist.Current()
	length := max(last.Duration, float64(track.Duration))
	return last.Position >= 0 && length > 0 && last.Position < length-cutOffMargin
}

func (m *Model) handleWatch(msg watchMsg) tea.Cmd {
	track, ok := m.playlist.Current()
	if !ok || track.ID != msg.trackID {
		return nil
	}
	if errors.Is(msg.err, youtube.ErrSignedOut) {
		return m.report(msg.err)
	}
	m.watch = watchState{done: true, lyricsID: msg.watch.LyricsID, liked: msg.watch.Liked}

	var cmds []tea.Cmd
	if _, more := m.playlist.Upcoming(); !more && m.playlist.Repeat == playlist.RepeatOff {
		if radio := m.notQueued(msg.watch.Radio); len(radio) > 0 {
			m.playlist.Add(radio...)
			m.refreshQueue()
			if !m.loading {
				cmds = append(cmds, m.prefetchCmd())
			}
		}
	}
	if m.view == viewLyrics {
		cmds = append(cmds, m.ensureLyrics())
	}
	return tea.Batch(cmds...)
}

func (m *Model) notQueued(tracks []youtube.Track) []youtube.Track {
	queued := map[string]bool{}
	for _, track := range m.playlist.Tracks {
		queued[track.ID] = true
	}
	var fresh []youtube.Track
	for _, track := range tracks {
		if !queued[track.ID] {
			fresh = append(fresh, track)
		}
	}
	return fresh
}

// Likes.

func (m *Model) toggleLike() tea.Cmd {
	track, ok := m.playlist.Current()
	if !ok || !m.active || !m.watch.done {
		return nil
	}
	// Shown straight away, and undone if YouTube Music says no.
	m.watch.liked = !m.watch.liked
	liked, source := m.watch.liked, m.source
	return func() tea.Msg {
		return likedMsg{track.ID, liked, source.SetLiked(track, liked)}
	}
}

func (m *Model) handleLiked(msg likedMsg) tea.Cmd {
	if msg.err != nil {
		if track, ok := m.playlist.Current(); ok && track.ID == msg.trackID {
			m.watch.liked = !msg.liked
		}
		return m.report(msg.err)
	}
	if liked := m.collections[youtube.LikedSongsID]; liked != nil {
		liked.stale = true
	}
	if msg.liked {
		return m.setNotice("Added to your liked songs", false)
	}
	return m.setNotice("Removed from your liked songs", false)
}

// Lyrics.

// ensureLyrics fetches the current song's lyrics if they're not there yet. It
// needs the song's details first, so handleWatch calls it again when they arrive.
func (m *Model) ensureLyrics() tea.Cmd {
	track, ok := m.playlist.Current()
	if !ok || !m.active {
		return nil
	}
	if m.lyrics.trackID != track.ID || m.lyrics.status == lyricsFailed {
		m.lyrics = lyricsState{trackID: track.ID, status: lyricsWaiting}
	}
	if m.lyrics.status != lyricsWaiting || !m.watch.done {
		return nil
	}
	m.lyrics.status = lyricsLoading
	source, id := m.source, m.watch.lyricsID
	return func() tea.Msg {
		found, err := source.Find(track, id)
		return lyricsMsg{track.ID, found, err}
	}
}

func (m *Model) handleLyrics(msg lyricsMsg) tea.Cmd {
	if msg.trackID != m.lyrics.trackID {
		return nil
	}
	switch {
	case msg.err == nil:
		m.lyrics.status = lyricsReady
		m.lyrics.data = msg.lyrics
	case errors.Is(msg.err, youtube.ErrSignedOut):
		return m.report(msg.err)
	case errors.Is(msg.err, lyrics.ErrNotFound):
		m.lyrics.status = lyricsMissing
	default:
		m.lyrics.status = lyricsFailed
	}
	return nil
}

// scrollLyrics moves through untimed lyrics. Timed ones scroll by themselves.
func (m *Model) scrollLyrics(key string) bool {
	if m.lyrics.status != lyricsReady || m.lyrics.data.Synced {
		return false
	}
	height := m.listHeight()
	offset := m.lyrics.offset
	switch key {
	case "up", "k":
		offset--
	case "down", "j":
		offset++
	case "pgup":
		offset -= height
	case "pgdown":
		offset += height
	case "home":
		offset = 0
	case "end":
		offset = len(m.lyricRows(m.contentWidth()))
	default:
		return false
	}
	m.lyrics.offset = max(min(offset, len(m.lyricRows(m.contentWidth()))-height), 0)
	return true
}

// Sign-in.

func (m *Model) handleSignedIn(msg signedInMsg) tea.Cmd {
	m.signingIn = false
	if msg.err != nil {
		m.signInError = msg.err.Error()
		return nil
	}
	m.signedIn = true
	m.signInError = ""
	m.collections = map[string]*collection{}
	m.openID = ""
	return m.begin()
}

// report shows an error, or the sign-in screen if the session has run out.
func (m *Model) report(err error) tea.Cmd {
	if errors.Is(err, youtube.ErrSignedOut) {
		m.signedIn = false
		m.signInError = "Your sign-in has expired. Please sign in again."
		m.stopTyping()
		return m.goIdle()
	}
	return m.setNotice(err.Error(), true)
}

func (m *Model) updateCmd() tea.Cmd {
	update := m.update
	return func() tea.Msg {
		version, err := update()
		if err != nil || version == "" {
			return nil // A failed check just waits for the next launch.
		}
		return updatedMsg{version}
	}
}

func (m *Model) setNotice(text string, isError bool) tea.Cmd {
	m.noticeSeq++
	m.notice, m.noticeIsError = text, isError
	return m.after(noticeDuration, noticeExpiredMsg{m.noticeSeq})
}
