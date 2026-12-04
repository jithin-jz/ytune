package account

import (
	"os"

	"golang.org/x/sys/windows/registry"
)

const defaultHTTPSHandler = `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\https\UserChoice`

// defaultBrowser reads which browser the user has chosen as their default.
func defaultBrowser() (Browser, bool) {
	progID, err := readString(registry.CURRENT_USER, defaultHTTPSHandler, "ProgId")
	if err != nil {
		return Browser{}, false
	}
	command, err := readString(registry.CLASSES_ROOT, progID+`\shell\open\command`, "")
	if err != nil {
		return Browser{}, false
	}
	path := programFromCommand(command)
	if _, err := os.Stat(path); err != nil {
		return Browser{}, false
	}
	return browserForProgID(progID, path)
}

func readString(root registry.Key, path, name string) (string, error) {
	key, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return "", err
	}
	defer key.Close()
	value, _, err := key.GetStringValue(name)
	return value, err
}
