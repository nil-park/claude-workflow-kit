package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

func syncSettings(source, destination string, pull bool) error {
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return err
	}
	destinationInfo, err := os.Stat(destination)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if exists && os.SameFile(sourceInfo, destinationInfo) {
		return errors.New("local and tracked settings must be separate files")
	}
	sourceData, err := os.ReadFile(source)
	if err != nil {
		return err
	}
	var destinationData []byte
	if exists {
		destinationData, err = os.ReadFile(destination)
		if err != nil {
			return err
		}
	}
	src, err := parseTOML(string(sourceData))
	if err != nil {
		return fmt.Errorf("read %s: %w", source, err)
	}
	dst, err := parseTOML(string(destinationData))
	if err != nil {
		return fmt.Errorf("read %s: %w", destination, err)
	}
	src, err = expandStateInlineTables(src)
	if err != nil {
		return fmt.Errorf("read %s: %w", source, err)
	}
	dst, err = expandStateInlineTables(dst)
	if err != nil {
		return fmt.Errorf("read %s: %w", destination, err)
	}
	result := []byte(mergeTOML(src, dst, pull))
	if exists && (bytes.Equal(result, destinationData) || string(result) == dst.text) {
		return nil
	}
	return writeSettings(destination, result)
}

func writeSettings(path string, data []byte) error {
	mode := os.FileMode(0o600)
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			path, err = filepath.EvalSymlinks(path)
			if err != nil {
				return err
			}
			info, err = os.Stat(path)
			if err != nil {
				return err
			}
		}
		mode = info.Mode().Perm()
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".codex-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(data); err != nil {
		return err
	}
	if err := file.Chmod(mode); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
