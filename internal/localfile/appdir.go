package localfile

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
)

const (
	appDirName    = "SwimUpstream"
	legacyDirName = "aData"
)

var migrateMu sync.Mutex

// ConfigDir returns the application data directory under the user's config dir,
// moving the legacy aData directory on first access when the new directory does not exist.
func ConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return configDirIn(base)
}

func configDirIn(base string) (string, error) {
	target := filepath.Join(base, appDirName)
	legacy := filepath.Join(base, legacyDirName)

	migrateMu.Lock()
	defer migrateMu.Unlock()

	if _, err := os.Stat(target); err == nil {
		return target, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	info, err := os.Stat(legacy)
	if errors.Is(err, os.ErrNotExist) {
		return target, nil
	}
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return target, nil
	}
	if err := os.Rename(legacy, target); err != nil {
		if _, statErr := os.Stat(target); statErr == nil {
			return target, nil
		}
		return "", err
	}
	return target, nil
}
