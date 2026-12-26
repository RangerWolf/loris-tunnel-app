package main

import (
	"fmt"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// SelectSSHPrivateKey opens a native file dialog and returns a local absolute path.
// Cancelling returns an empty path and leaves the caller's previous value unchanged.
// The dialog accepts OpenSSH keys with or without an extension; only the path is returned.
func (a *App) SelectSSHPrivateKey() (string, error) {
	if err := a.ensureReady(); err != nil {
		return "", err
	}
	path, err := wailsruntime.OpenFileDialog(a.ctx, wailsruntime.OpenDialogOptions{
		Title: "SSH private key",
		Filters: []wailsruntime.FileFilter{
			{DisplayName: "SSH private key", Pattern: "*.pem;*.key;id_*"},
			{DisplayName: "All files", Pattern: "*"},
		},
	})
	if err != nil {
		return "", fmt.Errorf("file dialog: %w", err)
	}
	return strings.TrimSpace(path), nil
}
