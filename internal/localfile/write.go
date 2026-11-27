package localfile

import (
	"os"
	"path/filepath"
)

// Write replaces path only after the completed contents have been flushed.
func Write(path string, data []byte) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".swimupstream-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
