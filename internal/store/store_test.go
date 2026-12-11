package store

import "testing"

func TestDefaultDirIsNamespaced(t *testing.T) {
	if DefaultDir != "curls/infish" {
		t.Fatalf("DefaultDir = %q, want curls/infish", DefaultDir)
	}
}
