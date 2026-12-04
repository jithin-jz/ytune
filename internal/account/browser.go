package account

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Browser is a web browser installed on this computer.
type Browser struct {
	Name string // What to call it on screen.
	Kind string // yt-dlp's name for it.
	Path string // The program to run.
}

// firefox is the one supported browser that isn't built on Chromium, so its
// profiles and command line differ.
const firefox = "firefox"

// supported lists the browsers yt-dlp can read a session from, most popular
// first. Opera and Safari are missing because they can't be pointed at a
// separate profile folder in the same way.
var supported = []struct {
	kind, name string
	progID     string   // How Windows names it, as a prefix.
	windows    string   // Where it's installed, under Program Files or AppData.
	commands   []string // What it's called on the PATH elsewhere.
}{
	{"chrome", "Google Chrome", "ChromeHTML", `Google\Chrome\Application\chrome.exe`, []string{"google-chrome", "google-chrome-stable"}},
	{"edge", "Microsoft Edge", "MSEdgeHTM", `Microsoft\Edge\Application\msedge.exe`, []string{"microsoft-edge", "microsoft-edge-stable"}},
	{firefox, "Firefox", "FirefoxURL", `Mozilla Firefox\firefox.exe`, []string{"firefox"}},
	{"brave", "Brave", "Brave", `BraveSoftware\Brave-Browser\Application\brave.exe`, []string{"brave-browser", "brave"}},
	{"vivaldi", "Vivaldi", "VivaldiHTM", `Vivaldi\Application\vivaldi.exe`, []string{"vivaldi", "vivaldi-stable"}},
	{"chromium", "Chromium", "ChromiumHTM", `Chromium\Application\chrome.exe`, []string{"chromium", "chromium-browser"}},
}

// ErrNoBrowser means no supported browser could be found.
var ErrNoBrowser = errors.New("signing in needs Chrome, Edge, Firefox, Brave or Vivaldi, and none of them was found")

// findBrowser returns the browser to sign in with. Tests replace it.
var findBrowser = func() (Browser, error) {
	if browser, ok := defaultBrowser(); ok {
		return browser, nil
	}
	return installedBrowser()
}

// browserForProgID matches the name Windows gives a browser to a supported one.
func browserForProgID(progID, path string) (Browser, bool) {
	for _, known := range supported {
		if strings.HasPrefix(progID, known.progID) {
			return Browser{Name: known.name, Kind: known.kind, Path: path}, true
		}
	}
	return Browser{}, false
}

// programFromCommand takes the program out of a Windows open command such as
// "C:\Program Files\Chrome\chrome.exe" --single-argument %1.
func programFromCommand(command string) string {
	command = strings.TrimSpace(command)
	if rest, quoted := strings.CutPrefix(command, `"`); quoted {
		path, _, _ := strings.Cut(rest, `"`)
		return path
	}
	path, _, _ := strings.Cut(command, " ")
	return path
}

// installedBrowser is used when the default browser is missing or unsupported.
func installedBrowser() (Browser, error) {
	roots := []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LOCALAPPDATA")}
	for _, known := range supported {
		for _, root := range roots {
			if root == "" {
				continue
			}
			path := filepath.Join(root, known.windows)
			if _, err := os.Stat(path); err == nil {
				return Browser{Name: known.name, Kind: known.kind, Path: path}, nil
			}
		}
		for _, command := range known.commands {
			if path, err := exec.LookPath(command); err == nil {
				return Browser{Name: known.name, Kind: known.kind, Path: path}, nil
			}
		}
	}
	return Browser{}, ErrNoBrowser
}
