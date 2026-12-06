package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
)

// writeFileWithBackup writes data to path. An existing file is kept as a
// backup named path+"~" (replacing an older backup). If the existing file
// already has exactly this content, nothing is written. The new content is
// written to a temporary file first, so that a failed write leaves the
// existing file untouched. It returns the backup path ("" if no backup was
// made) and whether the file was left unchanged.
func writeFileWithBackup(path string, data []byte) (backup string, unchanged bool, err error) {
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return "", false, err
	}
	if exists && bytes.Equal(old, data) {
		return "", true, nil
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return "", false, err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return "", false, err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return "", false, err
	}
	if err := tmp.Close(); err != nil {
		return "", false, err
	}

	if exists {
		backup = path + "~"
		if err := os.Rename(path, backup); err != nil {
			return "", false, fmt.Errorf("creating backup: %w", err)
		}
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", false, err
	}
	return backup, false, nil
}
