package storageprofile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikd1/tag-files/app/internal/domain"
)

func format2Volume(t *testing.T) (string, StorageState) {
	t.Helper()
	root := t.TempDir()
	p := prepare(t, root)
	recordReadyFixture(t, p)
	s, err := p.BindLibrary(p.State.ID, domain.NewUUID())
	if err != nil {
		t.Fatal(err)
	}
	p.Close()
	s.FormatVersion = 2
	s.VolumeID = digest([]byte("previous boot"))
	s.RootBinding = ""
	if err := writeState(root, s); err != nil {
		t.Fatal(err)
	}
	return root, s
}

func readMarker(t *testing.T, root string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, StateFilename))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestFormat2SharedVolumeRetainsPairAcrossRemounts(t *testing.T) {
	root, old := format2Volume(t)
	before := readMarker(t, root)
	here := volumeLocation{physical: digest([]byte("second boot")), binding: digest([]byte("share path")), shared: true}
	if state, err := loadStateAt(root, here); err != nil || state != old || !bytes.Equal(before, readMarker(t, root)) {
		t.Fatalf("read-only format 2 check: %+v, %v", state, err)
	}
	observe := func(string) (volumeLocation, error) { return here, nil }
	p, err := prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), observe)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	want := old
	want.FormatVersion, want.RootBinding = StorageFormatVersion, here.binding
	if p.State != want || p.physicalRoot != here.physical {
		t.Fatalf("upgrade changed the paired library: %+v", p.State)
	}
	if q, err := prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), observe); !errors.Is(err, ErrStorageInUse) {
		if q != nil {
			q.Close()
		}
		t.Fatalf("second writer: %v", err)
	}
	p.Close()
	upgraded := readMarker(t, root)
	here.physical = digest([]byte("third boot"))
	p, err = prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), observe)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.State != want || p.physicalRoot != here.physical || !bytes.Equal(upgraded, readMarker(t, root)) {
		t.Fatal("restart rewrote or changed the existing pairing")
	}
	p.Close()
	here.binding = digest([]byte("different share path"))
	if q, err := prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), observe); !errors.Is(err, ErrStorageVolumeChanged) {
		if q != nil {
			q.Close()
		}
		t.Fatalf("copied volume was accepted: %v", err)
	}
}

func TestFormat2VolumeRefusesUnprovenRootBeforeUpgrade(t *testing.T) {
	for _, test := range []struct {
		name, remove string
	}{
		{"native root", ""},
		{"initialization", ""},
		{"missing lock", lockFilename},
		{"missing config", "config/s3.json"},
		{"missing master state", "master/raft.dat"},
		{"missing filer state", "filerldb2/CURRENT"},
		{"missing native chunks", "1.dat"},
		{"missing native index", "1.idx"},
		{"absent data and index", ""},
		{"missing proof format", proofDirectory + "/format.json"},
		{"different proof storage ID", ""},
		{"tampered config", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			root, old := format2Volume(t)
			switch test.name {
			case "initialization":
				old.Phase, old.LibraryID = "initializing", ""
				if err := writeState(root, old); err != nil {
					t.Fatal(err)
				}
			case "tampered config":
				if err := os.WriteFile(filepath.Join(root, "config", "s3.json"), []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			case "different proof storage ID":
				proofs := proofStore{root: filepath.Join(root, proofDirectory)}
				if err := proofs.write(filepath.Join(proofs.root, "format.json"), proofFormat{1, domain.NewUUID()}); err != nil {
					t.Fatal(err)
				}
			case "absent data and index":
				for _, path := range []string{"1.dat", "1.idx"} {
					if err := os.Remove(filepath.Join(root, path)); err != nil {
						t.Fatal(err)
					}
				}
			}
			if test.remove != "" {
				if err := os.Remove(filepath.Join(root, test.remove)); err != nil {
					t.Fatal(err)
				}
			}
			before := readMarker(t, root)
			location := volumeLocation{physical: digest([]byte("different fingerprint")), binding: digest([]byte("share")), shared: test.name != "native root"}
			observe := func(string) (volumeLocation, error) { return location, nil }
			q, err := prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), observe)
			if q != nil {
				q.Close()
			}
			if !errors.Is(err, ErrStorageVolumeChanged) || !bytes.Equal(before, readMarker(t, root)) {
				t.Fatalf("refusal changed the marker or gave wrong error: %v", err)
			}
			if test.remove != "" {
				if _, err := os.Lstat(filepath.Join(root, test.remove)); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("missing evidence recreated: %v", err)
				}
			}
		})
	}
}

func TestHealthyFormat2VolumeUpgradesDuringInitialization(t *testing.T) {
	root := t.TempDir()
	p := prepare(t, root)
	s := p.State
	p.Close()
	s.FormatVersion, s.RootBinding = 2, ""
	var err error
	s.VolumeID, err = VolumeIdentity(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeState(root, s); err != nil {
		t.Fatal(err)
	}
	p = prepare(t, root)
	if p.State.VolumeID != s.VolumeID || p.State.ID != s.ID || p.State.Phase != "initializing" || p.State.FormatVersion != StorageFormatVersion {
		t.Fatalf("healthy format 2 initialization lost its identity: %+v", p.State)
	}
}

func TestSharedVolumeRefusesIncompletePairedDirectoryAtRecordedPath(t *testing.T) {
	for _, missing := range []string{lockFilename, proofDirectory + "/format.json", "master/raft.dat", "1.idx", "short data file"} {
		t.Run(missing, func(t *testing.T) {
			root, state := format2Volume(t)
			here := volumeLocation{physical: digest([]byte("new inode")), binding: digest([]byte("same share path")), shared: true}
			state.FormatVersion, state.RootBinding = StorageFormatVersion, here.binding
			if err := writeState(root, state); err != nil {
				t.Fatal(err)
			}
			if missing == "short data file" {
				if err := os.Truncate(filepath.Join(root, "1.dat"), 7); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Remove(filepath.Join(root, missing)); err != nil {
				t.Fatal(err)
			}
			before := readMarker(t, root)
			p, err := prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), func(string) (volumeLocation, error) { return here, nil })
			if p != nil {
				p.Close()
			}
			if !errors.Is(err, ErrStorageVolumeChanged) || !bytes.Equal(before, readMarker(t, root)) {
				t.Fatalf("incomplete shared storage admitted or rewritten: %v", err)
			}
		})
	}
}

func TestPrepareRefusesReplacementOfLockedDirectory(t *testing.T) {
	parent := t.TempDir()
	root := filepath.Join(parent, "media")
	calls := 0
	observe := func(string) (volumeLocation, error) {
		calls++
		if calls == 2 {
			if err := os.Rename(root, filepath.Join(parent, "old")); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(root, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, lockFilename), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return volumeLocation{physical: "unchanged", binding: "unchanged"}, nil
	}
	p, err := prepareVolume(root, appCredentials(), os.Getuid(), os.Getgid(), observe)
	if p != nil {
		p.Close()
	}
	if !errors.Is(err, ErrStorageVolumeChanged) || calls != 2 {
		t.Fatalf("accepted a new directory without owning its lock: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, StateFilename)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("published a marker in the replacement directory: %v", err)
	}
}

func TestFormat2SharedVolumeRefusesNoncanonicalVolumeID(t *testing.T) {
	root, state := format2Volume(t)
	state.VolumeID = strings.ToUpper(state.VolumeID)
	if err := ValidateState(state); !errors.Is(err, ErrIncompatibleStorage) {
		t.Fatalf("accepted a volume ID the pairing protocol would refuse: %v", err)
	}
	if err := writeState(root, state); !errors.Is(err, ErrIncompatibleStorage) {
		t.Fatal("published noncanonical volume ID")
	}
}
