package manager

import (
	"errors"
	"io"
	"os"
	"path/filepath"
)

// Write and close the complete replacement in the same directory before
// touching the current snapshot. Never unlink the destination on failure.
func replaceFile(path string, write func(io.Writer) error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".grader-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	err = write(tmp)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func snapshot(path string, write func(io.Writer) error) error {
	old, err := os.Open(path)
	if err == nil {
		err = replaceFile(path+".bak", func(dst io.Writer) error {
			_, err := io.Copy(dst, old)
			return err
		})
		closeErr := old.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return replaceFile(path, write)
}
