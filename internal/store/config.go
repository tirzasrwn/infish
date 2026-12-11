package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Config binds a stored service to one project/environment/path and lists the
// secret keys whose values must be masked in CLI output.
type Config struct {
	Project     string   `json:"project,omitempty"`
	Environment string   `json:"environment,omitempty"`
	Path        string   `json:"path,omitempty"`
	MaskedKeys  []string `json:"maskedKeys,omitempty"`
}

// Bound reports whether the config points at a usable target.
func (c Config) Bound() bool {
	return c.Project != "" && c.Environment != ""
}

func (c Config) PathOrRoot() string {
	if c.Path == "" {
		return "/"
	}
	return c.Path
}

func (c Config) Masked(key string) bool {
	for _, k := range c.MaskedKeys {
		if k == key {
			return true
		}
	}
	return false
}

func (s *Store) ConfigPath(name string) string {
	return filepath.Join(s.Dir, name+".json")
}

// ReadConfig returns the service config. A missing file returns an empty Config
// (Bound() == false) and no error.
func (s *Store) ReadConfig(name string) (Config, error) {
	if !validName.MatchString(name) {
		return Config{}, fmt.Errorf("%w: %q", ErrName, name)
	}
	b, err := os.ReadFile(s.ConfigPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", s.ConfigPath(name), err)
	}
	return c.sanitized(), nil
}

func (s *Store) WriteConfig(name string, c Config) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrName, name)
	}
	c = c.sanitized()
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.ConfigPath(name))
}

func (s *Store) DeleteConfig(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrName, name)
	}
	err := os.Remove(s.ConfigPath(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (c Config) sanitized() Config {
	c.Project = strings.TrimSpace(c.Project)
	c.Environment = strings.TrimSpace(c.Environment)
	c.Path = strings.TrimSpace(c.Path)
	if c.Path != "" && !strings.HasPrefix(c.Path, "/") {
		c.Path = "/" + c.Path
	}
	seen := map[string]bool{}
	var keys []string
	for _, k := range c.MaskedKeys {
		k = strings.TrimSpace(k)
		if k == "" || seen[k] {
			continue
		}
		seen[k] = true
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		keys = nil
	}
	c.MaskedKeys = keys
	return c
}
