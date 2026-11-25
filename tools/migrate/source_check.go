package migrate

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// maxNamed bounds how many changed objects one refusal names.
const maxNamed = 20

func compareNativeFiles(recorded, current []NativeFile) error {
	byPath := map[string]NativeFile{}
	for _, f := range current {
		byPath[f.Path] = f
	}
	var changes []string
	for _, f := range recorded {
		c, ok := byPath[f.Path]
		switch {
		case !ok:
			changes = append(changes, f.Path+" disappeared")
		case c.Size != f.Size || c.SHA256 != f.SHA256:
			changes = append(changes, f.Path+" changed")
		}
		delete(byPath, f.Path)
	}
	for path := range byPath {
		changes = append(changes, path+" appeared")
	}
	if len(changes) > 0 {
		sort.Strings(changes)
		return fmt.Errorf("%w: legacy database file %s", ErrSourceChanged, strings.Join(changes, "; "))
	}
	return nil
}

// CheckSource compares the legacy DB files and a fresh listing with the
// manifest without reading object bytes. A changed DB file or a changed,
// missing or superseded migrated object refuses with ErrSourceChanged and
// names it. Changes to non-migrated objects, multipart uploads or bucket
// configuration are returned as warnings.
func CheckSource(ctx context.Context, m *Manifest, s Source) ([]string, error) {
	files, e := nativeFiles(m.Database)
	if e != nil {
		return nil, fmt.Errorf("%w: legacy database files: %v", ErrSourceChanged, e)
	}
	if e = compareNativeFiles(m.NativeFiles, files); e != nil {
		return nil, e
	}
	listing, e := s.Listing(ctx)
	if e != nil {
		return nil, e
	}
	listing = canonicalInventory(listing)
	current := map[string]SourceObject{}
	for _, o := range listing.Objects {
		current[o.Identity()] = o
	}
	migrated := map[string]bool{}
	var refused []string
	for _, o := range migratedObjects(m) {
		migrated[o.Identity()] = true
		c, ok := current[o.Identity()]
		switch {
		case !ok:
			refused = append(refused, o.Name()+" is missing")
		case c.ListingIdentity() != o.ListingIdentity():
			refused = append(refused, fmt.Sprintf("%s changed (size %d→%d, ETag %s→%s, last-modified %s→%s)", o.Name(), o.Size, c.Size, o.ETag, c.ETag, o.LastModified, c.LastModified))
		case !c.Latest:
			refused = append(refused, o.Name()+" is no longer the latest version")
		}
	}
	if len(refused) > 0 {
		more := ""
		if len(refused) > maxNamed {
			more = fmt.Sprintf("; and %d more", len(refused)-maxNamed)
			refused = refused[:maxNamed]
		}
		return nil, fmt.Errorf("%w: migrated object %s%s", ErrSourceChanged, strings.Join(refused, "; "), more)
	}
	warnings := []string{}
	recorded := map[string]bool{}
	for _, o := range m.Objects {
		if migrated[o.Identity()] {
			continue
		}
		recorded[o.Identity()] = true
		c, ok := current[o.Identity()]
		switch {
		case !ok:
			warnings = append(warnings, "not-migrated object "+o.Name()+" disappeared")
		case c.ListingIdentity() != o.ListingIdentity() || c.Latest != o.Latest:
			warnings = append(warnings, "not-migrated object "+o.Name()+" changed")
		}
	}
	for _, o := range listing.Objects {
		if !migrated[o.Identity()] && !recorded[o.Identity()] {
			warnings = append(warnings, "new object "+o.Name()+" appeared; it is not migrated")
		}
	}
	before, _ := json.Marshal(canonicalInventory(Inventory{Multipart: m.Multipart}).Multipart)
	after, _ := json.Marshal(listing.Multipart)
	if string(before) != string(after) {
		warnings = append(warnings, "source multipart uploads changed")
	}
	keys := map[string]bool{}
	for k := range m.BucketConfiguration {
		keys[k] = true
	}
	for k := range listing.BucketConfiguration {
		keys[k] = true
	}
	names := make([]string, 0, len(keys))
	for k := range keys {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		was, wasOK := m.BucketConfiguration[k]
		is, isOK := listing.BucketConfiguration[k]
		if was != is || wasOK != isOK {
			warnings = append(warnings, "bucket configuration "+k+" changed")
		}
	}
	return warnings, nil
}

// checkSource runs CheckSource and records its warnings.
func checkSource(ctx context.Context, m *Manifest, s Source, warningsPath string) ([]string, error) {
	warnings, e := CheckSource(ctx, m, s)
	if e != nil {
		return nil, e
	}
	return warnings, RecordSourceWarnings(warningsPath, warnings)
}

// RecordSourceWarnings prints each warning to stderr and replaces
// source-warnings.json with the current list when path is set.
func RecordSourceWarnings(path string, warnings []string) error {
	if warnings == nil {
		warnings = []string{}
	}
	for _, w := range warnings {
		fmt.Fprintln(stderr, "warning: source changed: "+w)
	}
	if path == "" {
		return nil
	}
	return saveJSON(path, map[string]any{"version": 1, "checkedAt": now(), "warnings": warnings})
}
