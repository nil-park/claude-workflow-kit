package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
)

type settings map[string]json.RawMessage

func readSettings(path string) (settings, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var result settings
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &result); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if result == nil {
		return nil, fmt.Errorf("%s must contain a JSON object", path)
	}
	return result, nil
}

func (s settings) permissions() (settings, error) {
	var permissions settings
	if raw, exists := s["permissions"]; exists {
		if err := json.Unmarshal(raw, &permissions); err != nil {
			return nil, fmt.Errorf("invalid permissions: %w", err)
		}
	}
	if permissions == nil {
		permissions = make(settings)
	}
	return permissions, nil
}

func syncSettings(paths settingsPaths, pull bool) error {
	tracked, err := readSettings(paths.tracked)
	if err != nil {
		return err
	}
	local, err := readSettings(paths.local)
	if err != nil && !(pull && errors.Is(err, os.ErrNotExist)) {
		return err
	}
	if err := checkDistinct(paths); err != nil {
		return err
	}
	if pull {
		trackedPermissions, err := tracked.permissions()
		if err != nil {
			return err
		}
		localPermissions, err := local.permissions()
		if err != nil {
			return err
		}
		result := maps.Clone(local)
		if result == nil {
			result = make(settings)
		}
		for key, value := range tracked {
			if key != "trustedWorkspaces" && key != "permissions" {
				result[key] = value
			}
		}
		maps.Copy(localPermissions, trackedPermissions)
		setPermissions(result, localPermissions)
		return writeSettings(paths.local, local, result)
	}
	result := maps.Clone(local)
	delete(result, "trustedWorkspaces")
	return writeSettings(paths.tracked, tracked, result)
}

func setPermissions(s, permissions settings) {
	if len(permissions) == 0 {
		delete(s, "permissions")
		return
	}
	// Each value already came from a successfully decoded JSON object.
	s["permissions"], _ = json.Marshal(permissions)
}

func checkDistinct(paths settingsPaths) error {
	tracked, err := os.Stat(paths.tracked)
	if err != nil {
		return err
	}
	local, err := os.Stat(paths.local)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if os.SameFile(tracked, local) {
		return errors.New("local and tracked settings must be separate files")
	}
	return nil
}

func writeSettings(path string, previous, next settings) error {
	data, err := json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	old, err := json.MarshalIndent(previous, "", "  ")
	if err != nil || bytes.Equal(old, data) {
		return err
	}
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
	file, err := os.CreateTemp(filepath.Dir(path), ".agy-settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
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
