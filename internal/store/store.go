// Package store keeps one copied cURL per service under a local directory.
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const (
	// Default keeps infish curls apart from the curls/ store that portsh,
	// portlog, doksh and doklog share in the same project directory.
	DefaultDir = "curls/infish"
	EnvDir     = "INFISH_CURLS_DIR"
	ext        = ".curl"
)

var (
	validName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	ErrName   = errors.New("invalid service name")
)

type Store struct {
	Dir string
}

// New returns a store rooted at dir. An empty dir falls back to
// $INFISH_CURLS_DIR, then ./curls/infish.
func New(dir string) *Store {
	if dir == "" {
		dir = os.Getenv(EnvDir)
	}
	if dir == "" {
		dir = DefaultDir
	}
	return &Store{Dir: dir}
}

func (s *Store) Path(name string) string {
	return filepath.Join(s.Dir, name+ext)
}

func (s *Store) List() ([]string, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ext) {
			continue
		}
		name := strings.TrimSuffix(e.Name(), ext)
		if validName.MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names, nil
}

func (s *Store) Read(name string) (string, error) {
	if !validName.MatchString(name) {
		return "", fmt.Errorf("%w: %q", ErrName, name)
	}
	b, err := os.ReadFile(s.Path(name))
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (s *Store) Write(name, data string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrName, name)
	}
	if strings.TrimSpace(data) == "" {
		return errors.New("empty curl")
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Dir, ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.WriteString(data); err != nil {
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
	return os.Rename(tmp.Name(), s.Path(name))
}

func (s *Store) Delete(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("%w: %q", ErrName, name)
	}
	return os.Remove(s.Path(name))
}
