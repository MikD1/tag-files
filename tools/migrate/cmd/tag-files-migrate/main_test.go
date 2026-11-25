package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCLIRefusesAmbiguousConfigurationBeforeNetwork(t *testing.T) {
	for _, args := range [][]string{nil, {"scan"}, {"serve"}, {"copy", "-config", "missing"}, {"verify", "-config", "missing"}, {"probe", "-config", "missing"}, {"catalog"}, {"auto"}, {"catalog", "-config", "missing"}} {
		if e := run(context.Background(), args); e == nil {
			t.Fatal("accepted ambiguous command", args)
		}
	}
}
func TestCredentialFilesAndDisjointRoots(t *testing.T) {
	p := filepath.Join(t.TempDir(), "secret")
	os.WriteFile(p, []byte("secret\n"), 0600)
	if v, e := readSecret(p); e != nil || v != "secret" {
		t.Fatal(v, e)
	}
	os.Chmod(p, 0644)
	if _, e := readSecret(p); e == nil {
		t.Fatal("public secret accepted")
	}
	os.Chmod(p, 0600)
	l := p + "-link"
	os.Symlink(p, l)
	if _, e := readSecret(l); e == nil {
		t.Fatal("credential symlink accepted")
	}
	root := t.TempDir()
	s := settings{Database: filepath.Join(root, "source", "legacy.sqlite"), Catalog: filepath.Join(root, "source", "catalog"), NotMigrated: filepath.Join(root, "not-migrated.jsonl"), TargetMetadata: filepath.Join(root, "target"), Journal: filepath.Join(root, "journal", "state.sqlite")}
	if e := rootsDisjoint(s); e == nil {
		t.Fatal("source/catalog overlap accepted")
	}
	s.Catalog = filepath.Join(root, "catalog")
	if e := rootsDisjoint(s); e != nil {
		t.Fatal(e)
	}
	s.NotMigrated = filepath.Join(root, "target", "not-migrated.jsonl")
	if e := rootsDisjoint(s); e == nil {
		t.Fatal("not-migrated list inside the target accepted")
	}
	s.NotMigrated = ""
	if e := rootsDisjoint(s); e == nil {
		t.Fatal("missing not-migrated list path accepted")
	}
}
