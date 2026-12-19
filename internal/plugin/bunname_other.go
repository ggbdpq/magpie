//go:build !linux

package plugin

import "os"

// Outside Linux keep the original name change (#1048).
func takeBunName(old, exe string) {
	if _, err := os.Lstat(exe); os.IsNotExist(err) {
		_ = os.Rename(old, exe)
	}
}
