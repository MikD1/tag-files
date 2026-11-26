package migrate

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"

	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/tools/migrate/progress"
)

type multipartDestination interface {
	CreateMultipart(context.Context, string, string, map[string]string) (string, error)
	ListMultipart(context.Context, string) ([]objectstore.Multipart, error)
	ListParts(context.Context, string, string) ([]objectstore.Part, error)
	UploadPart(context.Context, string, string, int, int64, string, io.Reader) (objectstore.Part, error)
	// Complete reports success only after HEAD and a full read-back of the
	// completed object (objectstore.Client.Complete); the returned SHA256 is
	// the digest of every stored byte.
	Complete(context.Context, string, string, []objectstore.Part) (objectstore.Verified, error)
}

func currentEpoch(d Destination) string {
	if bound, ok := d.(interface{ BoundEpoch() string }); ok {
		return bound.BoundEpoch()
	}
	return ""
}
func multipartPartSize(c ApplyConfig, p mapping) (int64, error) {
	partSize := c.PartSize
	if partSize == 0 {
		partSize = 16 << 20
	}
	if partSize < 5<<20 || partSize > 5<<30 || p.Size <= 0 || (p.Size-1)/partSize+1 > 10000 {
		return 0, fmt.Errorf("multipart geometry exceeds S3 limits")
	}
	if int64(len(p.Parts)) != (p.Size-1)/partSize+1 {
		return 0, fmt.Errorf("recorded part hashes of %s do not match the multipart geometry", p.Source.Name())
	}
	return partSize, nil
}

// sourceCursor streams one source object sequentially and reopens it with a
// Range request only when the next needed part is not the next byte, so
// parts already stored in the target are never read again.
type sourceCursor struct {
	ctx    context.Context
	source Source
	object SourceObject
	body   io.ReadCloser
	pos    int64
}

func (c *sourceCursor) read(offset int64, b []byte) error {
	if c.body == nil || c.pos != offset {
		c.Close()
		body, e := c.source.Open(c.ctx, c.object, offset)
		if e != nil {
			return fmt.Errorf("read %s: %w", c.object.Name(), e)
		}
		c.body, c.pos = body, offset
	}
	n, e := io.ReadFull(c.body, b)
	c.pos += int64(n)
	if e != nil {
		return fmt.Errorf("read %s: %w", c.object.Name(), e)
	}
	if c.pos == c.object.Size {
		return sourceEOF(c.body, c.object)
	}
	return nil
}
func (c *sourceCursor) Close() {
	if c.body != nil {
		c.body.Close()
		c.body = nil
	}
}

// copyMultipart uploads the parts the target lacks. Each part is read into
// one bounded buffer and proven against its hash-pass digest before upload.
// It returns the full read-back that Complete performs.
func copyMultipart(ctx context.Context, c ApplyConfig, j *journal, p mapping, s Source, d Destination, credit multipartCredit, buffer []byte, beforeComplete func() error) (objectstore.Verified, error) {
	var none objectstore.Verified
	remote, ok := d.(multipartDestination)
	if !ok {
		return none, fmt.Errorf("large object needs resumable multipart destination")
	}
	partSize, e := multipartPartSize(c, p)
	if e != nil {
		return none, e
	}
	var uploadID, state, epoch string
	var persistedSize int64
	e = j.db.QueryRowContext(ctx, `SELECT upload_id,state,epoch,part_size FROM multipart WHERE object_id=?`, p.ID).Scan(&uploadID, &state, &epoch, &persistedSize)
	fresh := errors.Is(e, sql.ErrNoRows)
	if e != nil && !fresh {
		return none, e
	}
	if fresh {
		epoch = currentEpoch(d)
		if _, e = j.db.ExecContext(ctx, `INSERT INTO multipart(object_id,state,epoch,part_size) VALUES(?,'creating',?,?)`, p.ID, epoch, partSize); e != nil {
			return none, e
		}
	} else if persistedSize != partSize {
		return none, fmt.Errorf("multipart geometry changed on resume")
	}
	if uploadID == "" {
		listed, e := remote.ListMultipart(ctx, p.Key)
		if e != nil {
			return none, e
		}
		matches := []string{}
		for _, m := range listed {
			if m.Key == p.Key || m.Key == "" {
				matches = append(matches, m.UploadID)
			}
		}
		if len(matches) > 1 {
			return none, fmt.Errorf("multiple owned multipart uploads require explicit reconciliation")
		}
		if len(matches) == 1 {
			uploadID = matches[0]
		} else {
			dispatchEpoch := currentEpoch(d)
			if !fresh && (epoch == "" || dispatchEpoch == "" || epoch == dispatchEpoch) {
				return none, fmt.Errorf("uncertain CreateMultipart cannot be repeated before a storage epoch change")
			}
			// Each request can become uncertain independently. Persist this
			// attempt's epoch under WAL/FULL before network dispatch, including
			// an allowed retry after storage has crossed an epoch barrier.
			result, err := j.db.ExecContext(ctx, `UPDATE multipart SET epoch=?,state='creating' WHERE object_id=? AND upload_id='' AND epoch=?`, dispatchEpoch, p.ID, epoch)
			if err != nil {
				return none, err
			}
			if rows, err := result.RowsAffected(); err != nil || rows != 1 {
				return none, fmt.Errorf("multipart attempt fence changed: rows=%d error=%v", rows, err)
			}
			uploadID, e = remote.CreateMultipart(ctx, p.Key, p.ContentType, p.Metadata)
			if e != nil {
				return none, e
			}
		}
		if _, e = j.db.ExecContext(ctx, `UPDATE multipart SET upload_id=?,state='copying' WHERE object_id=? AND upload_id=''`, uploadID, p.ID); e != nil {
			return none, e
		}
	}
	listed, e := remote.ListParts(ctx, p.Key, uploadID)
	if e != nil {
		return none, e
	}
	byNumber := map[int]objectstore.Part{}
	for _, part := range listed {
		if _, ok := byNumber[part.Number]; ok {
			return none, fmt.Errorf("duplicate multipart part")
		}
		byNumber[part.Number] = part
	}
	if len(credit.parts) > 0 && credit.uploadID != uploadID {
		return none, fmt.Errorf("%w: credited multipart identity changed", objectstore.ErrIntegrity)
	}
	for number, proven := range credit.parts {
		if current, ok := byNumber[number]; !ok || current != proven {
			return none, fmt.Errorf("%w: credited multipart part %d changed before dispatch", objectstore.ErrIntegrity, number)
		}
	}
	cursor := &sourceCursor{ctx: ctx, source: s, object: p.Source}
	defer cursor.Close()
	meter := progress.For(ctx, progress.Copy)
	var parts []objectstore.Part
	for offset, number := int64(0), 1; offset < p.Size; offset, number = offset+partSize, number+1 {
		n := partSize
		if p.Size-offset < n {
			n = p.Size - offset
		}
		sha := p.Parts[number-1]
		var oldSize int64
		var oldSHA string
		var etag sql.NullString
		e = j.db.QueryRowContext(ctx, `SELECT size,sha256,etag FROM parts WHERE object_id=? AND number=?`, p.ID, number).Scan(&oldSize, &oldSHA, &etag)
		bound := e == nil
		if errors.Is(e, sql.ErrNoRows) {
			if _, e = j.db.ExecContext(ctx, `INSERT INTO parts(object_id,number,size,sha256) VALUES(?,?,?,?)`, p.ID, number, n, sha); e != nil {
				return none, e
			}
		} else if e != nil {
			return none, e
		} else if oldSize != n || oldSHA != sha {
			return none, fmt.Errorf("recorded part hash no longer matches immutable part binding")
		}
		part, exists := byNumber[number]
		if exists {
			if !bound || part.Size != n || (part.SHA256 != "" && part.SHA256 != sha) || (etag.Valid && etag.String != part.ETag) || part.ETag == "" {
				return none, fmt.Errorf("listed part differs from immutable binding")
			}
			part.SHA256 = sha
			delete(byNumber, number)
		} else {
			body := buffer[:n]
			if e = cursor.read(offset, body); e != nil {
				return none, e
			}
			if partDigest(body) != sha {
				return none, fmt.Errorf("%w: %s part %d SHA-256 differs from the hash pass", ErrSourceChanged, p.Source.Name(), number)
			}
			part, e = remote.UploadPart(ctx, p.Key, uploadID, number, n, sha, bytes.NewReader(body))
			if e != nil {
				return none, e
			}
			if part.Number != number || part.Size != n || part.SHA256 != sha || part.ETag == "" {
				return none, fmt.Errorf("multipart acknowledgement differs from immutable binding")
			}
			if e = persistMultipartACK(ctx, j, p.ID, uploadID, part); e != nil {
				return none, e
			}
		}
		if _, e = j.db.ExecContext(ctx, `UPDATE parts SET etag=? WHERE object_id=? AND number=?`, part.ETag, p.ID, number); e != nil {
			return none, e
		}
		if !exists {
			meter.Add(0, n)
		} else if _, credited := credit.parts[number]; !credited {
			meter.Restore(0, n)
		}
		parts = append(parts, part)
	}
	cursor.Close()
	if len(byNumber) > 0 {
		return none, fmt.Errorf("destination has unbound multipart parts")
	}
	if e = beforeComplete(); e != nil {
		return none, e
	}
	if _, e = j.db.ExecContext(ctx, `UPDATE multipart SET state='completing' WHERE object_id=?`, p.ID); e != nil {
		return none, e
	}
	verified, e := remote.Complete(ctx, p.Key, uploadID, parts)
	if e != nil {
		return none, e
	}
	if verified.Size != p.Size || verified.SHA256 != p.SHA256 {
		return none, fmt.Errorf("%w: completed %s differs from the hash pass", objectstore.ErrIntegrity, p.Key)
	}
	return verified, nil
}
