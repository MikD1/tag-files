package migrate

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/mikd1/tag-files/app/tools/migrate/progress"
)

// FreezeConfig configures the hash pass and the frozen manifest.
type FreezeConfig struct {
	// Dir is the journal directory. It holds hashes.jsonl, manifest.json,
	// manifest.sha256, source-warnings.json and the one probe temporary file.
	Dir      string
	PartSize int64
	FFprobe  string
}

type probeOutcome struct {
	Openable bool            `json:"openable"`
	Error    string          `json:"error,omitempty"`
	Streams  json.RawMessage `json:"streams,omitempty"`
}

// hashRecord is one hashes.jsonl line, keyed by listing identity and part size.
type hashRecord struct {
	Bucket       string        `json:"bucket"`
	Key          string        `json:"key"`
	VersionID    string        `json:"versionId"`
	Size         int64         `json:"size"`
	ETag         string        `json:"etag"`
	LastModified string        `json:"lastModified"`
	PartSize     int64         `json:"partSize"`
	SHA256       string        `json:"sha256"`
	Parts        []string      `json:"parts"`
	Probe        *probeOutcome `json:"probe,omitempty"`
}

func hashKey(o SourceObject, partSize int64) string {
	return fmt.Sprintf("%s\x00%d", o.ListingIdentity(), partSize)
}
func (r hashRecord) key() string {
	return hashKey(SourceObject{Bucket: r.Bucket, Key: r.Key, VersionID: r.VersionID, Size: r.Size, ETag: r.ETag, LastModified: r.LastModified}, r.PartSize)
}
func (r hashRecord) valid() bool {
	if r.PartSize <= 0 || r.Size < 0 || len(r.SHA256) != 64 {
		return false
	}
	want := int64(0)
	if r.Size > 0 {
		want = (r.Size-1)/r.PartSize + 1
	}
	if int64(len(r.Parts)) != want {
		return false
	}
	for _, p := range r.Parts {
		if b, e := base64.StdEncoding.Strict().DecodeString(p); e != nil || len(b) != 32 {
			return false
		}
	}
	return true
}

type hashCheckpoint struct {
	file    *os.File
	records map[string]hashRecord
}

// openHashCheckpoint reads hashes.jsonl. A torn last line (a crash during an
// append) is dropped; any other damaged line refuses.
func openHashCheckpoint(path string) (*hashCheckpoint, error) {
	f, e := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return nil, e
	}
	c := &hashCheckpoint{file: f, records: map[string]hashRecord{}}
	fail := func(e error) (*hashCheckpoint, error) { f.Close(); return nil, e }
	info, e := f.Stat()
	if e != nil {
		return fail(e)
	}
	if !info.Mode().IsRegular() {
		return fail(fmt.Errorf("hash checkpoint must be a regular file"))
	}
	b, e := io.ReadAll(f)
	if e != nil {
		return fail(e)
	}
	complete := bytes.LastIndexByte(b, '\n') + 1
	for n, line := range bytes.Split(b[:complete], []byte{'\n'}) {
		if len(line) == 0 {
			continue
		}
		var r hashRecord
		d := json.NewDecoder(bytes.NewReader(line))
		d.DisallowUnknownFields()
		if e = d.Decode(&r); e != nil || !r.valid() {
			return fail(fmt.Errorf("hash checkpoint %s line %d is damaged; delete the file to hash again", path, n+1))
		}
		c.records[r.key()] = r
	}
	if complete != len(b) {
		if e = f.Truncate(int64(complete)); e == nil {
			e = f.Sync()
		}
		if e != nil {
			return fail(e)
		}
	}
	if _, e = f.Seek(0, io.SeekEnd); e != nil {
		return fail(e)
	}
	return c, nil
}
func (c *hashCheckpoint) append(r hashRecord) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	if _, e = c.file.Write(append(b, '\n')); e != nil {
		return e
	}
	if e = c.file.Sync(); e != nil {
		return e
	}
	c.records[r.key()] = r
	return nil
}
func (c *hashCheckpoint) Close() error { return c.file.Close() }

// partHasher computes the whole-object SHA-256 and the SHA-256 of every
// partSize part from one sequential stream.
type partHasher struct {
	size        int64
	whole, part hash.Hash
	inPart      int64
	parts       []string
}

func newPartHasher(size int64) *partHasher {
	return &partHasher{size: size, whole: newHash(), part: newHash()}
}
func (h *partHasher) Write(b []byte) (int, error) {
	n := len(b)
	h.whole.Write(b)
	for len(b) > 0 {
		take := min(int64(len(b)), h.size-h.inPart)
		h.part.Write(b[:take])
		h.inPart += take
		b = b[take:]
		if h.inPart == h.size {
			h.closePart()
		}
	}
	return n, nil
}
func (h *partHasher) closePart() {
	h.parts = append(h.parts, base64.StdEncoding.EncodeToString(h.part.Sum(nil)))
	h.part.Reset()
	h.inPart = 0
}
func (h *partHasher) finish() (string, []string) {
	if h.inPart > 0 {
		h.closePart()
	}
	return hexHash(h.whole), h.parts
}

func partDigest(b []byte) string {
	h := newHash()
	h.Write(b)
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

func validPartSize(n int64) error {
	if n < 5<<20 || n > 5<<30 {
		return fmt.Errorf("part size must be between 5 MiB and 5 GiB")
	}
	return nil
}

// probeObjects returns the migrated objects that are the primary of a valid
// Image or Video item; the hash pass probes them with ffprobe.
func probeObjects(m *Manifest) map[string]bool {
	latest := latestObjects(m.Objects)
	out := map[string]bool{}
	for _, i := range m.Model.Items {
		if !i.Valid || (i.Kind != "Image" && i.Kind != "Video") {
			continue
		}
		if o, ok := latest["library\x00"+i.FileName]; ok {
			out[o.Identity()] = true
		}
	}
	return out
}

const probePrefix = ".probe-object-"

// Freeze runs the hash pass over the catalog and writes the frozen manifest.
// Each unique migrated object is read once: the whole and part SHA-256 come
// from the same read, and Image/Video primaries are written to one temporary
// file for ffprobe, deleted before the next object. Every result is appended
// and fsynced to hashes.jsonl, so a rerun reads only objects without a
// matching line. The frozen manifest is written after CheckSource and before
// any target write; the caller validates the returned probe report.
func Freeze(ctx context.Context, c FreezeConfig, catalog *Manifest, s Source) (*Manifest, ProbeReport, error) {
	report := ProbeReport{Version: 2, RunID: catalog.RunID}
	if c.Dir == "" {
		return nil, report, fmt.Errorf("explicit journal directory required")
	}
	if catalog.PartSize != 0 {
		return nil, report, fmt.Errorf("hash pass requires a catalog manifest")
	}
	partSize := partSizeOrDefault(c.PartSize)
	if e := validPartSize(partSize); e != nil {
		return nil, report, e
	}
	m := *catalog
	m.Objects = append([]SourceObject(nil), catalog.Objects...)
	needProbe := probeObjects(&m)
	checkpoint, e := openHashCheckpoint(filepath.Join(c.Dir, "hashes.jsonl"))
	if e != nil {
		return nil, report, e
	}
	defer checkpoint.Close()
	if e = removeProbeFiles(c.Dir); e != nil {
		return nil, report, e
	}
	var tool *ffprobe
	if len(needProbe) > 0 {
		if tool, e = newFFprobe(ctx, c.FFprobe); e != nil {
			return nil, report, e
		}
		report.Tool = tool.version
	}
	results := map[string]hashRecord{}
	objects := migratedObjects(&m)
	meter := progress.For(ctx, progress.Hash)
	var totalBytes int64
	for _, o := range objects {
		totalBytes += o.Size
		// A failed probe is not reused: a rerun reads that object again, so a
		// one-off ffprobe failure does not repeat on every rerun.
		if r, ok := checkpoint.records[hashKey(o, partSize)]; ok && (!needProbe[o.Identity()] || r.Probe != nil && r.Probe.Openable) {
			results[o.Identity()] = r
			meter.Restore(1, o.Size)
		}
	}
	meter.SetTotal(int64(len(objects)), totalBytes)
	buffer := make([]byte, 128<<10)
	for _, o := range objects {
		if e = ctx.Err(); e != nil {
			return nil, report, e
		}
		if _, ok := results[o.Identity()]; ok {
			continue
		}
		r, e := hashObject(ctx, c.Dir, o, partSize, tool, needProbe[o.Identity()], s, buffer)
		if e != nil {
			return nil, report, e
		}
		if e = checkpoint.append(r); e != nil {
			return nil, report, e
		}
		results[o.Identity()] = r
		meter.Add(1, 0)
	}
	for i, o := range m.Objects {
		if r, ok := results[o.Identity()]; ok {
			m.Objects[i].SHA256, m.Objects[i].PartSHA256 = r.SHA256, append([]string(nil), r.Parts...)
		}
	}
	m.PartSize = partSize
	m.Fingerprint = fingerprint(&m)
	report = probeReport(&m, results, report)
	if _, e = checkSource(ctx, &m, s, filepath.Join(c.Dir, "source-warnings.json")); e != nil {
		return nil, report, e
	}
	if e = saveJSON(filepath.Join(c.Dir, "manifest.json"), &m); e != nil {
		return nil, report, e
	}
	_, sum, e := hashFile(filepath.Join(c.Dir, "manifest.json"))
	if e != nil {
		return nil, report, e
	}
	if e = writeAtomic(filepath.Join(c.Dir, "manifest.sha256"), []byte(sum+"\n")); e != nil {
		return nil, report, e
	}
	return &m, report, nil
}

func removeProbeFiles(dir string) error {
	entries, e := os.ReadDir(dir)
	if e != nil {
		return e
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), probePrefix) && entry.Type().IsRegular() {
			if e = os.Remove(filepath.Join(dir, entry.Name())); e != nil {
				return e
			}
		}
	}
	return nil
}

func hashObject(ctx context.Context, dir string, o SourceObject, partSize int64, tool *ffprobe, probe bool, s Source, buffer []byte) (hashRecord, error) {
	r := hashRecord{Bucket: o.Bucket, Key: o.Key, VersionID: o.VersionID, Size: o.Size, ETag: o.ETag, LastModified: o.LastModified, PartSize: partSize}
	body, e := s.Open(ctx, o, 0)
	if e != nil {
		return r, fmt.Errorf("read %s: %w", o.Name(), e)
	}
	defer body.Close()
	hasher := newPartHasher(partSize)
	var sink io.Writer = hasher
	var temp *os.File
	if probe {
		if temp, e = os.CreateTemp(dir, probePrefix); e != nil {
			return r, e
		}
		defer func() { temp.Close(); os.Remove(temp.Name()) }()
		sink = io.MultiWriter(hasher, temp)
	}
	n, e := io.CopyBuffer(progress.For(ctx, progress.Hash).TrackBytes(sink), io.LimitReader(body, o.Size+1), buffer)
	if e != nil {
		return r, fmt.Errorf("read %s: %w", o.Name(), e)
	}
	if n != o.Size {
		return r, fmt.Errorf("%w: %s returned %d bytes, listed %d", ErrSourceChanged, o.Name(), n, o.Size)
	}
	r.SHA256, r.Parts = hasher.finish()
	if r.Parts == nil {
		r.Parts = []string{}
	}
	if probe {
		if e = temp.Close(); e != nil {
			return r, e
		}
		outcome := tool.inspect(ctx, temp.Name())
		if e = ctx.Err(); e != nil {
			return r, e // An interrupted probe is not a probe result.
		}
		r.Probe = &outcome
		if e = os.Remove(temp.Name()); e != nil {
			return r, e
		}
	}
	return r, nil
}

func probeReport(m *Manifest, results map[string]hashRecord, report ProbeReport) ProbeReport {
	report.RunID, report.CheckedAt, report.Complete = m.RunID, now(), true
	latest := latestObjects(m.Objects)
	for _, i := range m.Model.Items {
		if !i.Valid || (i.Kind != "Image" && i.Kind != "Video") {
			continue
		}
		result := ProbeResult{ItemID: i.ID}
		if o, ok := latest["library\x00"+i.FileName]; !ok {
			result.Error = "missing primary"
		} else if r, ok := results[o.Identity()]; !ok || r.Probe == nil {
			result.SourceID, result.Error = o.Identity(), "not inspected"
		} else {
			result.SourceID, result.SHA256 = o.Identity(), r.SHA256
			result.Openable, result.Error, result.Streams = r.Probe.Openable, r.Probe.Error, r.Probe.Streams
		}
		report.Complete = report.Complete && result.Openable
		report.Results = append(report.Results, result)
	}
	sort.Slice(report.Results, func(a, b int) bool { return report.Results[a].ItemID < report.Results[b].ItemID })
	return report
}

// validateFrozen checks that a frozen manifest has the hashes the copy needs.
func validateFrozen(m *Manifest) error {
	if m.Version != ManifestVersion || m.PartSize == 0 || validPartSize(m.PartSize) != nil {
		return fmt.Errorf("manifest is not frozen by the hash pass")
	}
	if m.Fingerprint != fingerprint(m) {
		return fmt.Errorf("%w: frozen manifest fingerprint differs", ErrSourceChanged)
	}
	for _, o := range migratedObjects(m) {
		r := hashRecord{Size: o.Size, PartSize: m.PartSize, SHA256: o.SHA256, Parts: o.PartSHA256}
		if !r.valid() {
			return fmt.Errorf("frozen manifest lacks hashes for %s", o.Name())
		}
	}
	return nil
}

// LoadFrozen reads journal/manifest.json and proves it by manifest.sha256.
func LoadFrozen(dir string) (*Manifest, error) {
	p, e := safePath(dir, "manifest.sha256")
	if e != nil {
		return nil, e
	}
	sum, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	p, e = safePath(dir, "manifest.json")
	if e != nil {
		return nil, e
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(string(sum)) != digest(b) {
		return nil, fmt.Errorf("frozen manifest hash mismatch")
	}
	m, e := readManifest(b)
	if e != nil {
		return nil, e
	}
	if e = validateFrozen(m); e != nil {
		return nil, e
	}
	return m, nil
}
