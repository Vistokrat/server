//go:build preferans_docker

package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDockerIdentity(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "table")
	if err := provision(dir); err != nil {
		t.Fatal(err)
	}
	first, err := loadPair(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.Leaf.VerifyHostname("localhost") == nil {
		t.Fatal("unexpected DNS name")
	}
	if err = provision(dir); err != nil {
		t.Fatal(err)
	}
	again, err := loadPair(dir)
	if err != nil || !first.Leaf.Equal(again.Leaf) {
		t.Fatal("identity changed on restart")
	}
	st, err := os.Stat(filepath.Join(dir, "key.pem"))
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("key permissions")
	}
	other := filepath.Join(t.TempDir(), "other")
	if err = provision(other); err != nil {
		t.Fatal(err)
	}
	root, err := os.ReadFile(filepath.Join(other, "ca.pem"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "ca.pem"), root, 0600); err != nil {
		t.Fatal(err)
	}
	if err = provision(dir); err == nil {
		t.Fatal("wrong issuer was accepted or overwritten")
	}
}
