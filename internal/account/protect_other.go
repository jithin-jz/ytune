//go:build !windows

package account

// protect does nothing outside Windows, where the session file is only protected
// by being readable by its owner alone.
func protect(data []byte) ([]byte, error) { return data, nil }

func unprotect(data []byte) ([]byte, error) { return data, nil }
