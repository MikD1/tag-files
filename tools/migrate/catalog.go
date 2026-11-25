package migrate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	_ "github.com/mattn/go-sqlite3"
	"github.com/mikd1/tag-files/app/internal/diskspace"
	"github.com/mikd1/tag-files/app/internal/domain"
)

// stderr receives operator warnings; tests may replace it.
var stderr io.Writer = os.Stderr

func regular(path string) (os.FileInfo, error) {
	i, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() {
		return nil, fmt.Errorf("expected regular file: %s", path)
	}
	return i, nil
}
func hashFile(path string) (int64, string, error) {
	if _, e := regular(path); e != nil {
		return 0, "", e
	}
	f, e := os.Open(path)
	if e != nil {
		return 0, "", e
	}
	defer f.Close()
	return digestReader(f)
}
func syncDirectory(path string) error {
	f, e := os.Open(path)
	if e != nil {
		return e
	}
	defer f.Close()
	return f.Sync()
}
func writeAtomic(path string, b []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	return syncDirectory(filepath.Dir(path))
}
func saveJSON(path string, v any) error {
	b, e := json.MarshalIndent(v, "", "  ")
	if e != nil {
		return e
	}
	return writeAtomic(path, append(b, '\n'))
}
func safePath(root, path string) (string, error) {
	if filepath.IsAbs(path) || path == "" || filepath.Clean(path) != path || path == ".." || strings.HasPrefix(path, "../") {
		return "", fmt.Errorf("unsafe migration path %q", path)
	}
	p := root
	for _, part := range strings.Split(path, string(os.PathSeparator)) {
		p = filepath.Join(p, part)
		i, e := os.Lstat(p)
		if e != nil {
			return "", e
		}
		if i.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("migration state symlink refused: %s", p)
		}
	}
	return p, nil
}
func canonicalInventory(v Inventory) Inventory {
	v.Objects = append([]SourceObject(nil), v.Objects...)
	v.BucketConfiguration = maps.Clone(v.BucketConfiguration)
	sort.Slice(v.Objects, func(i, j int) bool { return v.Objects[i].Identity() < v.Objects[j].Identity() })
	for i := range v.Objects {
		v.Objects[i].Metadata = maps.Clone(v.Objects[i].Metadata)
		v.Objects[i].Tags = maps.Clone(v.Objects[i].Tags)
		v.Objects[i].SHA256 = ""
		v.Objects[i].PartSHA256 = nil
	}
	v.Multipart = append([]Multipart(nil), v.Multipart...)
	sort.Slice(v.Multipart, func(i, j int) bool {
		a, b := v.Multipart[i], v.Multipart[j]
		return a.Bucket+"\x00"+a.Key+"\x00"+a.UploadID < b.Bucket+"\x00"+b.Key+"\x00"+b.UploadID
	})
	for i := range v.Multipart {
		v.Multipart[i].Parts = append([]Part(nil), v.Multipart[i].Parts...)
		sort.Slice(v.Multipart[i].Parts, func(a, b int) bool { return v.Multipart[i].Parts[a].Number < v.Multipart[i].Parts[b].Number })
	}
	return v
}

// fingerprint covers what the copy depends on: the snapshot identity, the
// legacy DB files, the snapshot and raw rows, and the migrated objects with
// their listing identity, metadata, hashes and part size. Non-migrated
// objects and bucket configuration are deliberately outside it.
func fingerprint(m *Manifest) string {
	b, _ := json.Marshal(struct {
		Version                       int
		SnapshotID                    string
		NativeFiles                   []NativeFile
		SnapshotSHA256, RawRowsSHA256 string
		PartSize                      int64
		Migrated                      []SourceObject
	}{m.Version, m.SnapshotID, m.NativeFiles, m.SnapshotSHA256, m.RawRowsSHA256, m.PartSize, migratedObjects(m)})
	return digest(b)
}
func nativeFiles(path string) ([]NativeFile, error) {
	out := []NativeFile{}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		p := path + suffix
		_, e := os.Lstat(p)
		if errors.Is(e, os.ErrNotExist) && suffix != "" {
			continue
		}
		if e != nil {
			return nil, e
		}
		n, h, e := hashFile(p)
		if e != nil {
			return nil, e
		}
		out = append(out, NativeFile{Path: p, Size: n, SHA256: h})
	}
	return out, nil
}

// copyVerified copies one legacy DB file into the private working directory
// and proves that the copy has the recorded bytes.
func copyVerified(from, to string, want NativeFile) error {
	in, e := os.Open(from)
	if e != nil {
		return e
	}
	defer in.Close()
	f, e := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	h := newHash()
	n, e := io.CopyBuffer(io.MultiWriter(f, h), io.LimitReader(in, want.Size+1), make([]byte, 128<<10))
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	if n != want.Size || hexHash(h) != want.SHA256 {
		return fmt.Errorf("%w: legacy database file %s changed while it was read", ErrSourceChanged, from)
	}
	return nil
}

// CatalogConfig describes the catalog directory and the legacy database.
type CatalogConfig struct {
	Database, Catalog, SnapshotID, RollbackReference string
	// Warnings is the path of source-warnings.json; empty only prints them.
	Warnings string
	// Frozen is set once copying started: the catalog is then never rebuilt,
	// and a change of the DB files or of a migrated object refuses.
	Frozen *Manifest
}

var catalogEntries = map[string]bool{"snapshot.sqlite": true, "snapshot.sqlite-journal": true, "rows.jsonl": true, "manifest.json": true, "complete": true, "work": true}

// removeCatalog deletes a catalog or catalog stage directory that holds only
// the small files written by buildCatalog. Anything else is left untouched.
func removeCatalog(dir string) error { return catalogRemoval(dir, true) }

func catalogRemoval(dir string, remove bool) error {
	info, e := os.Lstat(dir)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if !info.IsDir() {
		return fmt.Errorf("catalog %s must be a real directory", dir)
	}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if !catalogEntries[entry.Name()] && !strings.HasPrefix(entry.Name(), ".") {
			return fmt.Errorf("catalog %s contains unexpected entry %q; left untouched", dir, entry.Name())
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("catalog %s contains a symlink; left untouched", dir)
		}
	}
	if !remove {
		return nil
	}
	return os.RemoveAll(dir)
}

// EnsureCatalog returns the complete catalog, building it when it is absent or
// incomplete. Before copying starts, a catalog whose DB files or migrated
// objects changed is rebuilt with a new run ID. No object bytes are read.
func EnsureCatalog(ctx context.Context, c CatalogConfig, s Source) (*Manifest, error) {
	if c.SnapshotID == "" || c.RollbackReference == "" || c.Catalog == "" || c.Database == "" {
		return nil, fmt.Errorf("explicit snapshot ID, rollback reference, database and catalog required")
	}
	database, e := filepath.Abs(c.Database)
	if e != nil {
		return nil, e
	}
	c.Database = database
	info, e := os.Lstat(c.Catalog)
	switch {
	case errors.Is(e, os.ErrNotExist):
		if c.Frozen != nil {
			return nil, fmt.Errorf("catalog %s disappeared after copying started; resume refused", c.Catalog)
		}
	case e != nil:
		return nil, e
	case !info.IsDir():
		return nil, fmt.Errorf("catalog %s must be a real directory", c.Catalog)
	default:
		if _, e = os.Lstat(filepath.Join(c.Catalog, "complete")); errors.Is(e, os.ErrNotExist) {
			if c.Frozen != nil {
				return nil, fmt.Errorf("catalog %s lost its completion marker after copying started; resume refused", c.Catalog)
			}
			break // An interrupted build is rebuilt.
		} else if e != nil {
			return nil, e
		}
		m, e := LoadCatalog(ctx, c.Catalog)
		if e != nil {
			return nil, fmt.Errorf("completed catalog failed verification; retained at %s: %w", c.Catalog, e)
		}
		reference := m
		if c.Frozen != nil {
			if m.RunID != c.Frozen.RunID || m.SnapshotSHA256 != c.Frozen.SnapshotSHA256 {
				return nil, fmt.Errorf("catalog run differs from the frozen manifest after copying started; resume refused")
			}
			reference = c.Frozen
		}
		if m.SnapshotID == c.SnapshotID && m.RollbackReference == c.RollbackReference && m.Database == c.Database {
			_, e = checkSource(ctx, reference, s, c.Warnings)
			if e == nil {
				return m, nil
			}
		} else {
			e = fmt.Errorf("%w: snapshot ID, rollback reference or database path differs from the catalog", ErrSourceChanged)
		}
		if c.Frozen != nil || !errors.Is(e, ErrSourceChanged) {
			return nil, e
		}
		fmt.Fprintf(stderr, "warning: the source changed since the catalog was built; rebuilding the catalog: %v\n", e)
	}
	if e = catalogRemoval(c.Catalog, false); e != nil {
		return nil, e
	}
	stage := c.Catalog + ".stage"
	if e = removeCatalog(stage); e != nil {
		return nil, e
	}
	if e = os.Mkdir(stage, 0700); e != nil {
		return nil, e
	}
	m, e := buildCatalog(ctx, c, stage, s)
	if e != nil {
		return nil, e
	}
	if e = removeCatalog(c.Catalog); e != nil {
		return nil, e
	}
	if e = os.Rename(stage, c.Catalog); e != nil {
		return nil, e
	}
	if e = syncDirectory(filepath.Dir(c.Catalog)); e != nil {
		return nil, e
	}
	return m, nil
}

func buildCatalog(ctx context.Context, c CatalogConfig, dir string, s Source) (*Manifest, error) {
	m := &Manifest{Version: ManifestVersion, RunID: domain.NewUUID(), CreatedAt: now(), SnapshotID: c.SnapshotID, RollbackReference: c.RollbackReference, Database: c.Database}
	var e error
	m.NativeFiles, e = nativeFiles(c.Database)
	if e != nil {
		return nil, e
	}
	if e = localBudget(dir, nativeBytes(m.NativeFiles), 64<<20); e != nil {
		return nil, fmt.Errorf("catalog working space: %w", e)
	}
	// SQLite may recover/create WAL indexes only in this private working copy.
	work := filepath.Join(dir, "work")
	if e = os.Mkdir(work, 0700); e != nil {
		return nil, e
	}
	for _, f := range m.NativeFiles {
		if strings.HasSuffix(f.Path, "-shm") {
			continue
		}
		if e = copyVerified(f.Path, filepath.Join(work, "legacy.sqlite"+strings.TrimPrefix(f.Path, c.Database)), f); e != nil {
			return nil, e
		}
	}
	u := url.URL{Scheme: "file", Path: filepath.Join(work, "legacy.sqlite"), RawQuery: "mode=rw&_synchronous=FULL"}
	db, e := sql.Open("sqlite3", u.String())
	if e != nil {
		return nil, e
	}
	defer db.Close()
	var integrity string
	if e = db.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); e != nil || integrity != "ok" {
		return nil, fmt.Errorf("legacy integrity_check: %s: %w", integrity, e)
	}
	m.SQLite.Integrity = integrity
	if e = db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&m.SQLite.UserVersion); e != nil {
		return nil, e
	}
	if e = db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&m.SQLite.JournalMode); e != nil {
		return nil, e
	}
	fk, e := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if e != nil {
		return nil, e
	}
	for fk.Next() {
		var table, parent string
		var rowid any
		var id int64
		if e = fk.Scan(&table, &rowid, &parent, &id); e != nil {
			fk.Close()
			return nil, e
		}
		m.SQLite.ForeignKeyViolations = append(m.SQLite.ForeignKeyViolations, []string{table, fmt.Sprint(rowid), parent, fmt.Sprint(id)})
	}
	e = fk.Err()
	fk.Close()
	if e != nil {
		return nil, e
	}
	// VACUUM INTO reads all committed WAL state while only writing an independent copy.
	snapshot, e := filepath.Abs(filepath.Join(dir, "snapshot.sqlite"))
	if e != nil {
		return nil, e
	}
	if _, e = db.ExecContext(ctx, `VACUUM INTO ?`, snapshot); e != nil {
		return nil, fmt.Errorf("create independent SQLite snapshot: %w", e)
	}
	db.Close()
	if e = os.RemoveAll(work); e != nil {
		return nil, e
	}
	if e = os.Chmod(snapshot, 0600); e != nil {
		return nil, e
	}
	snapshotFile, e := os.OpenFile(snapshot, os.O_RDWR, 0)
	if e != nil {
		return nil, e
	}
	e = snapshotFile.Sync()
	snapshotFile.Close()
	if e != nil {
		return nil, e
	}
	u = url.URL{Scheme: "file", Path: snapshot, RawQuery: "mode=ro&immutable=1&_query_only=true"}
	db, e = sql.Open("sqlite3", u.String())
	if e != nil {
		return nil, e
	}
	defer db.Close()
	if e = dumpRaw(ctx, db, filepath.Join(dir, "rows.jsonl")); e != nil {
		return nil, e
	}
	_, m.SnapshotSHA256, e = hashFile(snapshot)
	if e != nil {
		return nil, e
	}
	_, m.RawRowsSHA256, e = hashFile(filepath.Join(dir, "rows.jsonl"))
	if e != nil {
		return nil, e
	}
	m.Model, m.Issues, e = readModel(ctx, db)
	if e != nil {
		return nil, e
	}
	db.Close()
	inventory, e := s.Inventory(ctx)
	if e != nil {
		return nil, e
	}
	inventory = canonicalInventory(inventory)
	seen := map[string]bool{}
	for _, o := range inventory.Objects {
		if seen[o.Identity()] {
			return nil, fmt.Errorf("duplicate source inventory identity %s", o.Name())
		}
		if o.Size < 0 {
			return nil, fmt.Errorf("negative source object size %s", o.Name())
		}
		seen[o.Identity()] = true
	}
	m.Objects, m.Multipart, m.BucketConfiguration = inventory.Objects, inventory.Multipart, inventory.BucketConfiguration
	classify(m)
	m.Fingerprint = fingerprint(m)
	// The DB files must not have changed while the snapshot was taken.
	files, e := nativeFiles(c.Database)
	if e != nil {
		return nil, fmt.Errorf("%w: %v", ErrSourceChanged, e)
	}
	if e = compareNativeFiles(m.NativeFiles, files); e != nil {
		return nil, e
	}
	if e = saveJSON(filepath.Join(dir, "manifest.json"), m); e != nil {
		return nil, e
	}
	_, hash, e := hashFile(filepath.Join(dir, "manifest.json"))
	if e != nil {
		return nil, e
	}
	if e = writeAtomic(filepath.Join(dir, "complete"), []byte(hash+"\n")); e != nil {
		return nil, e
	}
	return m, nil
}

func nativeBytes(files []NativeFile) int64 {
	var n int64
	for _, f := range files {
		if f.Size > (maxInt-n)/3 {
			return maxInt
		}
		n += 3 * f.Size
	}
	return n
}

func readManifest(b []byte) (*Manifest, error) {
	var m Manifest
	d := json.NewDecoder(strings.NewReader(string(b)))
	d.DisallowUnknownFields()
	if e := d.Decode(&m); e != nil {
		return nil, e
	}
	if m.Version != ManifestVersion {
		return nil, fmt.Errorf("unsupported migration manifest version %d", m.Version)
	}
	if m.Fingerprint != fingerprint(&m) {
		return nil, fmt.Errorf("migration manifest fingerprint differs")
	}
	return &m, nil
}

// LoadCatalog reads a complete catalog and proves its snapshot and raw rows.
func LoadCatalog(ctx context.Context, root string) (*Manifest, error) {
	p, e := safePath(root, "complete")
	if e != nil {
		return nil, e
	}
	complete, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	p, e = safePath(root, "manifest.json")
	if e != nil {
		return nil, e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(string(complete)) != digest(b) {
		return nil, fmt.Errorf("catalog manifest hash mismatch")
	}
	m, e := readManifest(b)
	if e != nil {
		return nil, e
	}
	if m.PartSize != 0 {
		return nil, fmt.Errorf("catalog manifest must not contain hash pass results")
	}
	for _, f := range []NativeFile{{Path: "snapshot.sqlite", SHA256: m.SnapshotSHA256}, {Path: "rows.jsonl", SHA256: m.RawRowsSHA256}} {
		if e = ctx.Err(); e != nil {
			return nil, e
		}
		p, e := safePath(root, f.Path)
		if e != nil {
			return nil, e
		}
		_, h, e := hashFile(p)
		if e != nil || h != f.SHA256 {
			return nil, fmt.Errorf("catalog bytes mismatch %s: %v", f.Path, e)
		}
	}
	return m, nil
}

const maxInt = int64(^uint64(0) >> 1)

func localBudget(path string, need, reserve int64) error {
	if need < 0 || reserve < 0 || need > maxInt-reserve {
		return ErrBudget
	}
	observed, e := diskspace.Measure(path)
	if e != nil {
		return e
	}
	if observed.AvailableBytes < need+reserve || observed.AvailableInodes == nil || *observed.AvailableInodes < 2 {
		return fmt.Errorf("%w: need %d bytes in %s, available %d", ErrBudget, need+reserve, path, observed.AvailableBytes)
	}
	return nil
}
