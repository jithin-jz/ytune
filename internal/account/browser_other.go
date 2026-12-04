//go:build !windows

package account

// defaultBrowser has no portable answer outside Windows, so the first supported
// browser that's installed gets used instead.
func defaultBrowser() (Browser, bool) {
	return Browser{}, false
}
