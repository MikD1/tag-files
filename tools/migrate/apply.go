package migrate

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/search"
	"github.com/mikd1/tag-files/app/internal/store"
	"github.com/mikd1/tag-files/app/tools/migrate/progress"
)

type mapping struct {
	ID, SourceID, AssetID, Role, Key, SHA256, ContentType string
	ItemID                                                int64
	Size                                                  int64
	Metadata                                              map[string]string
	// Source and Parts are not journaled: the frozen manifest, bound by the
	// journal fingerprint, supplies them.
	Source SourceObject
	Parts  []string
}

// journaled is the immutable part of a mapping stored in the journal.
func (p mapping) journaled() []any {
	meta, _ := json.Marshal(p.Metadata)
	return []any{p.ID, p.SourceID, p.AssetID, p.ItemID, p.Role, p.Key, p.Size, p.SHA256, p.ContentType, string(meta)}
}

type journal struct {
	db   *sql.DB
	lock *os.File
}

// Journal format: application ID 0x54464d4a, user_version 2. Version 1
// journals belong to the archive-based release and are refused untouched.
const (
	journalApplicationID = 0x54464d4a
	journalVersion       = 2
)

func (j *journal) Close() { j.db.Close(); j.lock.Close() }

// recordedETag returns the ETag recorded when the object was verified.
func (j *journal) recordedETag(ctx context.Context, id string) (sql.NullString, error) {
	var etag sql.NullString
	e := j.db.QueryRowContext(ctx, `SELECT etag FROM objects WHERE id=?`, id).Scan(&etag)
	return etag, e
}

// markVerified records a full read-back and the ETag it observed.
func (j *journal) markVerified(ctx context.Context, id, etag string) error {
	if _, e := j.db.ExecContext(ctx, `UPDATE multipart SET state='verified' WHERE object_id=?`, id); e != nil {
		return e
	}
	var value any
	if etag != "" {
		value = etag
	}
	_, e := j.db.ExecContext(ctx, `UPDATE objects SET state=CASE WHEN state='imported' THEN 'imported' ELSE 'verified' END,etag=coalesce(etag,?),last_error=NULL,updated_at=? WHERE id=?`, value, now(), id)
	return e
}

func openJournal(ctx context.Context, c ApplyConfig, m *Manifest, db *store.Store, plans []mapping) (*journal, error) {
	if c.TargetID == "" || c.Journal == "" {
		return nil, fmt.Errorf("stable explicit target identity and journal required")
	}
	var libraryID string
	if e := db.Reader().QueryRowContext(ctx, `SELECT library_id FROM library_meta WHERE singleton=1`).Scan(&libraryID); e != nil {
		return nil, e
	}
	for _, p := range plans {
		if !domain.OwnedObjectKey(libraryID, p.AssetID, p.Role, p.Key) {
			return nil, fmt.Errorf("published migration object key is not owned by its runtime asset")
		}
	}
	if e := os.MkdirAll(filepath.Dir(c.Journal), 0700); e != nil {
		return nil, e
	}
	if _, e := os.Lstat(c.Journal); e == nil {
		if _, e = regular(c.Journal); e != nil {
			return nil, e
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	lock, e := os.OpenFile(c.Journal+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		lock.Close()
		return nil, fmt.Errorf("migration journal already owned: %w", e)
	}
	if info, statErr := os.Stat(c.Journal); statErr == nil && info.Size() > 0 {
		// Inspect an existing journal read-only before any writer opens it:
		// a refused journal and its published descriptors stay untouched.
		u := url.URL{Scheme: "file", Path: c.Journal, RawQuery: "mode=ro&_query_only=true"}
		probe, probeErr := sql.Open("sqlite3", u.String())
		if probeErr != nil {
			lock.Close()
			return nil, probeErr
		}
		var appID, version int
		probeErr = probe.QueryRowContext(ctx, `PRAGMA application_id`).Scan(&appID)
		if probeErr == nil {
			probeErr = probe.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version)
		}
		if probeErr == nil && appID == journalApplicationID && version == journalVersion {
			var started bool
			probeErr = probe.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM run)`).Scan(&started)
			if probeErr == nil && started {
				for _, p := range plans {
					var key string
					probeErr = probe.QueryRowContext(ctx, `SELECT object_key FROM objects WHERE id=?`, p.ID).Scan(&key)
					if probeErr != nil || key != p.Key {
						probe.Close()
						lock.Close()
						return nil, fmt.Errorf("journal immutable object mapping differs; resume refused without changing published descriptors")
					}
				}
			}
		}
		probe.Close()
		if probeErr == nil && appID == journalApplicationID && version == 1 {
			lock.Close()
			return nil, fmt.Errorf("migration journal was written by an older migration release (journal version 1); left untouched")
		}
		if probeErr != nil || appID != journalApplicationID || version != journalVersion {
			lock.Close()
			return nil, fmt.Errorf("unrecognized/incompatible migration journal; left untouched")
		}
	}
	file, e := os.OpenFile(c.Journal, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		lock.Close()
		return nil, e
	}
	file.Close()
	u := url.URL{Scheme: "file", Path: c.Journal, RawQuery: "_journal_mode=WAL&_synchronous=FULL&_foreign_keys=on&_txlock=immediate&_busy_timeout=5000"}
	sqlDB, e := sql.Open("sqlite3", u.String())
	if e != nil {
		lock.Close()
		return nil, e
	}
	j := &journal{sqlDB, lock}
	sqlDB.SetMaxOpenConns(1)
	fail := func(err error) (*journal, error) { j.Close(); return nil, err }
	_, e = sqlDB.ExecContext(ctx, `BEGIN IMMEDIATE; PRAGMA application_id=1413893450; PRAGMA user_version=2; CREATE TABLE IF NOT EXISTS run(singleton INTEGER PRIMARY KEY CHECK(singleton=1),version INTEGER NOT NULL,fingerprint TEXT NOT NULL,target_id TEXT NOT NULL,library_id TEXT NOT NULL,exception_json TEXT NOT NULL,created_at TEXT NOT NULL,target_schema INTEGER NOT NULL,library_format INTEGER NOT NULL,transfer_json TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS objects(id TEXT PRIMARY KEY,source_id TEXT NOT NULL,asset_id TEXT NOT NULL,item_id INTEGER NOT NULL,role TEXT NOT NULL,object_key TEXT NOT NULL UNIQUE,size INTEGER NOT NULL,sha256 TEXT NOT NULL,content_type TEXT NOT NULL,metadata_json TEXT NOT NULL,etag TEXT,state TEXT NOT NULL CHECK(state IN ('planned','copying','verified','imported','error')),attempts INTEGER NOT NULL DEFAULT 0,last_error TEXT,updated_at TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS multipart(object_id TEXT PRIMARY KEY REFERENCES objects(id),upload_id TEXT NOT NULL DEFAULT '',state TEXT NOT NULL,epoch TEXT NOT NULL,part_size INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS parts(object_id TEXT NOT NULL REFERENCES objects(id),number INTEGER NOT NULL,size INTEGER NOT NULL,sha256 TEXT NOT NULL,etag TEXT,PRIMARY KEY(object_id,number));
 CREATE TABLE IF NOT EXISTS part_acknowledgements(object_id TEXT NOT NULL,number INTEGER NOT NULL,upload_id TEXT NOT NULL,size INTEGER NOT NULL,sha256 TEXT NOT NULL,etag TEXT NOT NULL,PRIMARY KEY(object_id,number),FOREIGN KEY(object_id,number) REFERENCES parts(object_id,number));
 CREATE TRIGGER IF NOT EXISTS immutable_migration_ack BEFORE UPDATE ON part_acknowledgements BEGIN SELECT RAISE(ABORT,'immutable migration acknowledgement'); END;
 CREATE TRIGGER IF NOT EXISTS immutable_migration_part BEFORE UPDATE OF size,sha256 ON parts BEGIN SELECT RAISE(ABORT,'immutable migration part'); END;
 CREATE TABLE IF NOT EXISTS row_mapping(source_table TEXT NOT NULL,source_id TEXT NOT NULL,target_table TEXT,target_id TEXT,state TEXT NOT NULL,PRIMARY KEY(source_table,source_id));
 CREATE TRIGGER IF NOT EXISTS immutable_mapping BEFORE UPDATE OF source_id,asset_id,item_id,role,object_key,size,sha256,content_type,metadata_json ON objects BEGIN SELECT RAISE(ABORT,'immutable migration mapping'); END;
 CREATE TRIGGER IF NOT EXISTS immutable_verified_etag BEFORE UPDATE OF etag ON objects WHEN OLD.etag IS NOT NULL AND NEW.etag IS NOT OLD.etag BEGIN SELECT RAISE(ABORT,'immutable verified ETag'); END; COMMIT;`)
	if e != nil {
		return fail(e)
	}
	exceptionJSON, _ := json.Marshal(c.Exceptions)
	tx, e := sqlDB.BeginTx(ctx, nil)
	if e != nil {
		return fail(e)
	}
	defer tx.Rollback()
	var version, targetSchema, libraryFormat int
	var f, t, l, x, transfer string
	transferJSON := fmt.Sprintf("%d/%d", c.PartSize, c.SinglePutLimit)
	e = tx.QueryRowContext(ctx, `SELECT version,fingerprint,target_id,library_id,exception_json,target_schema,library_format,transfer_json FROM run WHERE singleton=1`).Scan(&version, &f, &t, &l, &x, &targetSchema, &libraryFormat, &transfer)
	if errors.Is(e, sql.ErrNoRows) {
		var count int
		if e = db.Reader().QueryRowContext(ctx, `SELECT (SELECT count(*) FROM items)+(SELECT count(*) FROM tags)+(SELECT count(*) FROM collections)+(SELECT count(*) FROM saved_searches)+(SELECT count(*) FROM assets)+(SELECT count(*) FROM upload_sessions)+(SELECT count(*) FROM jobs)+(SELECT count(*) FROM cleanup_receipts)+(SELECT count(*) FROM object_write_intents)+(SELECT count(*) FROM operation_results)+(SELECT count(*) FROM operation_targets)+(SELECT count(*) FROM navigation_contexts)+(SELECT count(*) FROM view_events)+(SELECT count(*) FROM deletion_assets)+(SELECT count(*) FROM upload_parts)`).Scan(&count); e != nil {
			return fail(e)
		}
		if count != 0 {
			return fail(fmt.Errorf("initial migration requires empty target library"))
		}
		if _, e = tx.ExecContext(ctx, `INSERT INTO run VALUES(1,?,?,?,?,?,?,?,?,?)`, journalVersion, m.Fingerprint, c.TargetID, libraryID, string(exceptionJSON), now(), store.SchemaVersion, store.FormatVersion, transferJSON); e != nil {
			return fail(e)
		}
		for _, p := range plans {
			if _, e = tx.ExecContext(ctx, `INSERT INTO objects(id,source_id,asset_id,item_id,role,object_key,size,sha256,content_type,metadata_json,state,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,'planned',?)`, append(p.journaled(), now())...); e != nil {
				return fail(e)
			}
		}
	} else if e != nil {
		return fail(e)
	} else if version != journalVersion || f != m.Fingerprint || t != c.TargetID || l != libraryID || x != string(exceptionJSON) || targetSchema != store.SchemaVersion || libraryFormat != store.FormatVersion || transfer != transferJSON {
		return fail(fmt.Errorf("journal source/target/exception identity differs; resume refused"))
	}
	if e = tx.Commit(); e != nil {
		return fail(e)
	}
	var count int
	if e = sqlDB.QueryRowContext(ctx, `SELECT count(*) FROM objects`).Scan(&count); e != nil {
		return fail(e)
	}
	if count != len(plans) {
		return fail(fmt.Errorf("journal mapping count mismatch"))
	}
	for _, p := range plans {
		want := p.journaled()
		got := make([]any, len(want))
		ptr := make([]any, len(got))
		for i := range got {
			ptr[i] = &got[i]
		}
		e = sqlDB.QueryRowContext(ctx, `SELECT id,source_id,asset_id,item_id,role,object_key,size,sha256,content_type,metadata_json FROM objects WHERE id=?`, p.ID).Scan(ptr...)
		if e != nil {
			return fail(e)
		}
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			return fail(fmt.Errorf("journal immutable mapping differs"))
		}
	}
	return j, nil
}
func stableUUID(s string) string {
	b, _ := hex.DecodeString(digest([]byte(s))[:32])
	b[6] = (b[6] & 15) | 80
	b[8] = (b[8] & 63) | 128
	h := hex.EncodeToString(b)
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}
func resolve(m *Manifest, exceptions []Exception) (map[string]string, error) {
	out := map[string]string{}
	seen := map[string]bool{}
	known := map[string]Issue{}
	for _, i := range m.Issues {
		known[i.ID] = i
	}
	for _, x := range exceptions {
		i, ok := known[x.IssueID]
		if !ok || seen[x.IssueID] || strings.TrimSpace(x.Owner) == "" || strings.TrimSpace(x.Reason) == "" {
			return nil, fmt.Errorf("unknown/duplicate/incomplete named exception")
		}
		allowed := "archive_only"
		switch i.Code {
		case "missing_primary":
			allowed = "missing_media"
		case "dangling_collection":
			allowed = "clear_reference"
		case "dangling_join":
			allowed = "archive_only"
		}
		if x.Decision != allowed {
			return nil, fmt.Errorf("issue %s requires decision %s", x.IssueID, allowed)
		}
		seen[x.IssueID] = true
		out[i.Code+"\x00"+i.Entity] = x.Decision
	}
	for _, i := range m.Issues {
		if i.Blocking && !seen[i.ID] {
			return nil, fmt.Errorf("%w: %s %s (%s)", ErrUnresolved, i.Code, i.Entity, i.ID)
		}
	}
	return out, nil
}
func makePlans(m *Manifest, library string) []mapping {
	out := []mapping{}
	for _, u := range objectUses(m) {
		o := u.Object
		for _, ref := range u.Plans {
			id := stableUUID(m.RunID + "\x00" + ref.Role + "\x00" + strconv.FormatInt(ref.Item, 10) + "\x00" + o.Identity())
			key := "primary/" + library + "/" + id + "/media.bin"
			if ref.Role == "poster" {
				key = "previews/" + library + "/" + id + "/" + m.RunID + "/poster.jpg"
			}
			ct := o.ContentType
			if ct == "" {
				ct = "application/octet-stream"
			}
			out = append(out, mapping{ID: id, SourceID: o.Identity(), AssetID: id, ItemID: ref.Item, Role: ref.Role, Key: key, Size: o.Size, SHA256: o.SHA256, ContentType: ct, Metadata: o.Metadata, Source: o, Parts: o.PartSHA256})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}
func budgetGate(ctx context.Context, c ApplyConfig, remaining int64, objects int) error {
	if c.Capacity == nil {
		return fmt.Errorf("measured destination capacity is required")
	}
	b := c.Budget
	if b.WritePeakBytes < 0 || b.MetadataBytes < 0 || b.ReserveBytes < 0 {
		return ErrBudget
	}
	reserve := b.ReserveBytes
	if reserve == 0 {
		reserve = 10000000000
		if remaining/10 > reserve {
			reserve = remaining / 10
		}
	}
	need := remaining
	for _, v := range []int64{b.WritePeakBytes, b.MetadataBytes, reserve} {
		if v > maxInt-need {
			return ErrBudget
		}
		need += v
	}
	available, inodes, e := c.Capacity(ctx)
	if e != nil {
		return e
	}
	if available < need || inodes < int64(objects+8) {
		return fmt.Errorf("%w: need %d bytes and %d inodes, available %d/%d", ErrBudget, need, objects+8, available, inodes)
	}
	return nil
}

// checkedManifest refuses a manifest the copy cannot use: one that is not
// frozen, has a different part size or unresolved issues.
func checkedManifest(c ApplyConfig, m *Manifest) error {
	if e := validateFrozen(m); e != nil {
		return e
	}
	if partSizeOrDefault(c.PartSize) != m.PartSize {
		return fmt.Errorf("copy part size %d differs from the hash pass part size %d", partSizeOrDefault(c.PartSize), m.PartSize)
	}
	if _, e := singlePutLimit(c, m); e != nil {
		return e
	}
	if _, e := resolve(m, c.Exceptions); e != nil {
		return e
	}
	return refuseUnknownSchema(m)
}

// singlePutLimit bounds the one buffer a single put is read into by the part
// size, which also sizes the multipart buffer.
func singlePutLimit(c ApplyConfig, m *Manifest) (int64, error) {
	limit := c.SinglePutLimit
	if limit == 0 {
		limit = min(16<<20, m.PartSize)
	}
	if limit < 1 || limit > m.PartSize {
		return 0, fmt.Errorf("single put limit %d must be between 1 byte and the part size %d", limit, m.PartSize)
	}
	return limit, nil
}

func warningsPath(c ApplyConfig) string {
	return filepath.Join(filepath.Dir(c.Journal), "source-warnings.json")
}

// Apply copies every migrated object from the legacy source straight into the
// target, then imports the catalog. m must be the frozen manifest.
func Apply(ctx context.Context, c ApplyConfig, m *Manifest, s Source, db *store.Store, d Destination) error {
	if e := checkedManifest(c, m); e != nil {
		return e
	}
	if _, e := checkSource(ctx, m, s, warningsPath(c)); e != nil {
		return e
	}
	var library string
	if e := db.Reader().QueryRowContext(ctx, `SELECT library_id FROM library_meta WHERE singleton=1`).Scan(&library); e != nil {
		return e
	}
	plans := makePlans(m, library)
	var remaining int64
	for _, p := range plans {
		if p.Size > maxInt-remaining {
			return ErrBudget
		}
		remaining += p.Size
	}
	meter := progress.For(ctx, progress.Copy)
	meter.SetTotal(int64(len(plans)), remaining)
	if c.Budget.ReserveBytes == 0 {
		c.Budget.ReserveBytes = 10000000000
		if remaining/10 > c.Budget.ReserveBytes {
			c.Budget.ReserveBytes = remaining / 10
		}
	}
	j, e := openJournal(ctx, c, m, db, plans)
	if e != nil {
		return e
	}
	defer j.Close()
	// A resume pays only for missing bytes. A key verified earlier is checked
	// by HEAD against the ETag recorded at its full read-back; any other
	// existing key gets a full read-back. Unfinished parts require
	// source-bound checksum/validated-ACK evidence and authoritative
	// ListParts; journal state/ETag alone never earns multipart credit.
	existing := map[string]bool{}
	partial := map[string]multipartCredit{}
	var missingProof string
	pending := len(plans)
	for _, p := range plans {
		info, headErr := d.Head(ctx, p.Key)
		if notFound(headErr) {
			credit, err := preflightMultipartCredit(ctx, c, j, p, d)
			if err != nil {
				return err
			}
			partial[p.ID] = credit
			remaining -= credit.bytes
			meter.Restore(0, credit.bytes)
			if missingProof == "" {
				missingProof = credit.missingProof
			}
			continue
		}
		if headErr != nil {
			return headErr
		}
		if e = checkExisting(ctx, j, d, p, info); e != nil {
			return e
		}
		existing[p.ID] = true
		meter.Restore(1, p.Size)
		remaining -= p.Size
		pending--
	}
	gate := func(remaining int64, pending int) error {
		err := budgetGate(ctx, c, remaining, pending)
		if errors.Is(err, ErrBudget) && missingProof != "" {
			return fmt.Errorf("%w; %s", err, missingProof)
		}
		return err
	}
	if e = gate(remaining, pending); e != nil {
		return e
	}
	limit, e := singlePutLimit(c, m)
	if e != nil {
		return e
	}
	var buffer []byte // One bounded part or single-put buffer, reused.
	for _, p := range plans {
		if e = ctx.Err(); e != nil {
			return e
		}
		if e = gate(remaining, pending); e != nil {
			return e
		}
		if e = localBudget(filepath.Dir(c.Journal), c.Budget.MetadataBytes, 1); e != nil {
			return e
		}
		if existing[p.ID] {
			if _, e = j.db.ExecContext(ctx, `UPDATE multipart SET state='verified' WHERE object_id=?`, p.ID); e != nil {
				return e
			}
			if _, e = j.db.ExecContext(ctx, `UPDATE objects SET state=CASE WHEN state='imported' THEN 'imported' ELSE 'verified' END,last_error=NULL,updated_at=? WHERE id=?`, now(), p.ID); e != nil {
				return e
			}
			continue
		}
		if _, e = j.db.ExecContext(ctx, `UPDATE objects SET state='copying',attempts=attempts+1,last_error=NULL,updated_at=? WHERE id=?`, now(), p.ID); e != nil {
			return e
		}
		var verified objectstore.Verified
		var copiedMultipart bool
		info, headErr := d.Head(ctx, p.Key)
		switch {
		case headErr == nil:
			e = checkExisting(ctx, j, d, p, info)
		case notFound(headErr):
			if p.Size > limit {
				partSize, sizeErr := multipartPartSize(c, p)
				if sizeErr != nil {
					return sizeErr
				}
				if int64(len(buffer)) < partSize {
					buffer = make([]byte, partSize)
				}
				// Complete reads the whole object back; that is its check.
				copiedMultipart = true
				verified, e = copyMultipart(ctx, c, j, p, s, d, partial[p.ID], buffer, func() error {
					// All source parts now exist. Preserve the full working,
					// metadata and reserve budget while Complete is in flight.
					return gate(remaining-(p.Size-partial[p.ID].bytes), pending)
				})
			} else {
				if int64(len(buffer)) < p.Size {
					buffer = make([]byte, max(p.Size, min(limit, 1<<20)))
				}
				if e = copySingle(ctx, p, s, d, buffer[:p.Size]); e == nil {
					verified, e = d.Verify(ctx, p.Key, p.Size, p.SHA256)
				}
			}
			if e == nil && (verified.ContentType != p.ContentType || !equalMetadata(verified.Metadata, p.Metadata)) {
				e = fmt.Errorf("target Content-Type/metadata mismatch")
			}
			if e == nil {
				e = j.markVerified(ctx, p.ID, verified.ETag)
			}
		default:
			e = headErr
		}
		if e != nil {
			_, recordErr := j.db.ExecContext(context.WithoutCancel(ctx), `UPDATE objects SET state='error',last_error=?,updated_at=? WHERE id=?`, e.Error(), now(), p.ID)
			return errors.Join(e, recordErr)
		}
		if copiedMultipart {
			// Each part already contributed its bytes as it was acknowledged.
			meter.Add(1, 0)
		} else {
			meter.Add(1, p.Size-partial[p.ID].bytes)
		}
		remaining -= p.Size - partial[p.ID].bytes
		pending--
	}
	if _, e = checkSource(ctx, m, s, warningsPath(c)); e != nil {
		return e
	}
	if e = importCatalog(ctx, c, m, plans, db); e != nil {
		return e
	}
	tx, e := j.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.ExecContext(ctx, `UPDATE objects SET state='imported',updated_at=?`, now()); e != nil {
		return e
	}
	for _, v := range rowMappings(m) {
		if _, e = tx.ExecContext(ctx, `INSERT OR IGNORE INTO row_mapping VALUES(?,?,?,?,?)`, v[0], v[1], v[2], v[3], v[4]); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// checkExisting proves an existing immutable target key. A key verified
// earlier needs only HEAD with its recorded ETag; otherwise the whole object
// is read back and its ETag recorded.
func checkExisting(ctx context.Context, j *journal, d Destination, p mapping, info objectstore.Object) error {
	if info.Size != p.Size || info.ContentType != p.ContentType || !equalMetadata(info.Metadata, p.Metadata) {
		return fmt.Errorf("immutable target key differs: %s", p.Key)
	}
	recorded, e := j.recordedETag(ctx, p.ID)
	if e != nil {
		return e
	}
	if recorded.Valid {
		if info.ETag != recorded.String {
			return fmt.Errorf("%w: target %s changed after its verification (ETag %s, recorded %s)", objectstore.ErrIntegrity, p.Key, info.ETag, recorded.String)
		}
		return nil
	}
	verified, e := d.Verify(ctx, p.Key, p.Size, p.SHA256)
	if e != nil {
		return e
	}
	if verified.ContentType != p.ContentType || !equalMetadata(verified.Metadata, p.Metadata) {
		return fmt.Errorf("target Content-Type/metadata mismatch")
	}
	return j.markVerified(ctx, p.ID, verified.ETag)
}

// copySingle reads one object into a bounded buffer, proves it against the
// hash pass, then uploads it.
func copySingle(ctx context.Context, p mapping, s Source, d Destination, buffer []byte) error {
	body, e := s.Open(ctx, p.Source, 0)
	if e != nil {
		return fmt.Errorf("read %s: %w", p.Source.Name(), e)
	}
	defer body.Close()
	if _, e = io.ReadFull(body, buffer); e != nil {
		return fmt.Errorf("read %s: %w", p.Source.Name(), e)
	}
	if e = sourceEOF(body, p.Source); e != nil {
		return e
	}
	if digest(buffer) != p.SHA256 {
		return fmt.Errorf("%w: %s SHA-256 differs from the hash pass", ErrSourceChanged, p.Source.Name())
	}
	return d.Put(ctx, p.Key, bytes.NewReader(buffer), p.Size, p.SHA256, p.ContentType, p.Metadata)
}

func sourceEOF(r io.Reader, o SourceObject) error {
	var extra [1]byte
	if n, e := io.ReadFull(r, extra[:]); n != 0 || e != io.EOF {
		return fmt.Errorf("%w: %s is longer than listed", ErrSourceChanged, o.Name())
	}
	return nil
}
func notFound(e error) bool {
	if errors.Is(e, ErrNotFound) {
		return true
	}
	var s3err *objectstore.Error
	return errors.As(e, &s3err) && (s3err.Status == 404 || s3err.Code == "NoSuchKey")
}
func equalMetadata(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}
func rowMappings(m *Manifest) [][5]string {
	out := [][5]string{}
	add := func(table string, id int64, target string, valid bool) {
		state := "imported"
		if !valid {
			state = "not_migrated"
			target = ""
		}
		s := strconv.FormatInt(id, 10)
		out = append(out, [5]string{table, s, target, s, state})
	}
	for _, v := range m.Model.Tags {
		add("Tags", v.ID, "tags", v.Valid)
	}
	for _, v := range m.Model.Collections {
		add("Collections", v.ID, "collections", v.Valid)
	}
	for _, v := range m.Model.Items {
		add("LibraryItems", v.ID, "items", v.Valid)
	}
	for _, v := range m.Model.Categories {
		add("Categories", v.ID, "saved_searches", v.Valid)
	}
	for _, v := range m.Model.Processing {
		add("ProcessingFiles", v.ID, "", false)
	}
	for _, v := range m.Model.Joins {
		state := "imported"
		if !v.Valid {
			state = "not_migrated"
		}
		id := fmt.Sprintf("%d:%d", v.ItemID, v.TagID)
		out = append(out, [5]string{"LibraryItemTag", id, "item_tags", id, state})
	}
	return out
}
func importCatalog(ctx context.Context, c ApplyConfig, m *Manifest, plans []mapping, db *store.Store) error {
	decisions, _ := resolve(m, c.Exceptions)
	var existing int
	if e := db.Reader().QueryRowContext(ctx, `SELECT (SELECT count(*) FROM items)+(SELECT count(*) FROM tags)+(SELECT count(*) FROM collections)+(SELECT count(*) FROM saved_searches)+(SELECT count(*) FROM assets)`).Scan(&existing); e != nil {
		return e
	}
	if existing > 0 {
		return verifyCatalog(ctx, m, plans, decisions, db, nil)
	}
	return db.Write(ctx, func(tx *sql.Tx) error {
		for _, v := range m.Model.Collections {
			if !v.Valid {
				continue
			}
			if _, e := tx.ExecContext(ctx, `INSERT INTO collections(id,name) VALUES(?,?)`, v.ID, v.Name); e != nil {
				return e
			}
		}
		for _, v := range m.Model.Tags {
			if !v.Valid {
				continue
			}
			if _, e := tx.ExecContext(ctx, `INSERT INTO tags(id,name) VALUES(?,?)`, v.ID, v.Name); e != nil {
				return e
			}
		}
		for _, v := range m.Model.Items {
			if !v.Valid {
				continue
			}
			collection := v.CollectionID
			if decisions["dangling_collection\x00"+fmt.Sprintf("item:%d", v.ID)] == "clear_reference" {
				collection = nil
			}
			if _, e := tx.ExecContext(ctx, `INSERT INTO items(id,description,media_kind,uploaded_at_utc,collection_id,is_favorite,view_count,last_view_at_utc,duration_ticks,state) VALUES(?,?,?,?,?,?,?,?,?,'importing')`, v.ID, v.Description, v.Kind, v.UploadedUTC, collection, v.Favorite, v.ViewCount, v.LastViewUTC, v.DurationTicks); e != nil {
				return e
			}
		}
		for _, p := range plans {
			if _, e := tx.ExecContext(ctx, `INSERT INTO assets(id,item_id,role,bucket,object_key,size_bytes,sha256,content_type,provenance,state) VALUES(?,?,?,'tag-files',?,?,?,?,?,'published')`, p.AssetID, p.ItemID, p.Role, p.Key, p.Size, p.SHA256, p.ContentType, assetProvenance(m, p)); e != nil {
				return e
			}
		}
		for _, v := range m.Model.Items {
			if !v.Valid {
				continue
			}
			primary := ""
			for _, p := range plans {
				if p.ItemID == v.ID && p.Role == "primary" {
					primary = p.AssetID
					break
				}
			}
			if primary == "" {
				if _, e := tx.ExecContext(ctx, `UPDATE items SET state='missing' WHERE id=?`, v.ID); e != nil {
					return e
				}
			} else {
				if _, e := tx.ExecContext(ctx, `UPDATE items SET primary_asset_id=?,state='ready' WHERE id=?`, primary, v.ID); e != nil {
					return e
				}
			}
		}
		for _, j := range m.Model.Joins {
			if !j.Valid {
				continue
			}
			if _, e := tx.ExecContext(ctx, `INSERT INTO item_tags VALUES(?,?)`, j.ItemID, j.TagID); e != nil {
				return e
			}
		}
		for _, v := range m.Model.Categories {
			if !v.Valid {
				continue
			}
			q := ""
			if v.Query != nil {
				q = *v.Query
			}
			ast, _ := json.Marshal(v.AST)
			if _, e := tx.ExecContext(ctx, `INSERT INTO saved_searches(id,name,query_text,legacy_source_text,query_ast_json,parser_version,media_kind,validation_state) VALUES(?,?,?,?,?,?,?,?)`, v.ID, v.Name, q, v.Query, string(ast), search.ParserVersion, v.Kind, search.ValidationState(v.AST)); e != nil {
				return e
			}
		}
		return nil
	})
}

func assetProvenance(m *Manifest, p mapping) string {
	if p.Role == "poster" {
		return "legacy_derived"
	}
	for _, i := range m.Model.Items {
		if i.ID == p.ItemID {
			return i.Provenance
		}
	}
	return "legacy_unknown"
}
