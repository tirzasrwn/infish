package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConfigRoundTrip(t *testing.T) {
	s := New(t.TempDir())
	if err := s.WriteConfig("api", Config{
		Project:     " p1 ",
		Environment: " prod ",
		Path:        "apis",
		MaskedKeys:  []string{"DB_PASSWORD", " DB_PASSWORD ", "", "JWT_SECRET"},
	}); err != nil {
		t.Fatal(err)
	}
	c, err := s.ReadConfig("api")
	if err != nil {
		t.Fatal(err)
	}
	if c.Project != "p1" || c.Environment != "prod" || c.Path != "/apis" {
		t.Fatalf("config = %+v", c)
	}
	if len(c.MaskedKeys) != 2 || c.MaskedKeys[0] != "DB_PASSWORD" || c.MaskedKeys[1] != "JWT_SECRET" {
		t.Fatalf("masked = %v", c.MaskedKeys)
	}
	if !c.Bound() || c.PathOrRoot() != "/apis" || !c.Masked("JWT_SECRET") || c.Masked("OTHER") {
		t.Fatalf("helpers wrong: %+v", c)
	}
	if fi, err := os.Stat(s.ConfigPath("api")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", fi, err)
	}
}

func TestConfigMissingIsEmpty(t *testing.T) {
	s := New(t.TempDir())
	c, err := s.ReadConfig("api")
	if err != nil {
		t.Fatal(err)
	}
	if c.Bound() || c.PathOrRoot() != "/" || len(c.MaskedKeys) != 0 {
		t.Fatalf("config = %+v", c)
	}
	if err := s.DeleteConfig("api"); err != nil {
		t.Fatal(err)
	}
}

func TestConfigInvalidName(t *testing.T) {
	s := New(t.TempDir())
	if err := s.WriteConfig("../x", Config{}); err == nil {
		t.Fatal("want name error")
	}
	if _, err := s.ReadConfig("../x"); err == nil {
		t.Fatal("want name error")
	}
}

func TestConfigPathTraversalName(t *testing.T) {
	s := New(t.TempDir())
	if err := s.WriteConfig("a/b", Config{}); err == nil {
		t.Fatal("want name error")
	}
	if _, err := os.Stat(filepath.Join(s.Dir, "a")); !os.IsNotExist(err) {
		t.Fatal("wrote outside the store")
	}
}
