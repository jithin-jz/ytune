// Package settings remembers the player's preferences between runs.
package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const fileName = "settings.json"

// Settings are the preferences that carry over to the next run.
type Settings struct {
	Volume  int  `json:"volume"`
	Shuffle bool `json:"shuffle"`
	Repeat  int  `json:"repeat"`
}

// Load returns the saved settings, or the defaults if there are none.
func Load(home string) Settings {
	result := Settings{Volume: 100}
	data, err := os.ReadFile(filepath.Join(home, fileName))
	if err != nil {
		return result
	}
	if json.Unmarshal(data, &result) != nil || result.Volume < 0 || result.Volume > 130 {
		return Settings{Volume: 100}
	}
	return result
}

// Save stores the settings. Losing them is harmless, so errors are ignored.
func Save(home string, s Settings) {
	if data, err := json.Marshal(s); err == nil {
		os.WriteFile(filepath.Join(home, fileName), data, 0o644)
	}
}
