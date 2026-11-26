package migrate

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"
	"text/tabwriter"
)

type CountRow struct {
	Name        string           `json:"name"`
	Old         int64            `json:"old"`
	NotMigrated map[string]int64 `json:"notMigrated"`
	New         int64            `json:"new"`
	Status      string           `json:"status"`
}

type CountReport struct {
	Rows              []CountRow              `json:"rows"`
	ProcessingFiles   int                     `json:"processingFiles"`
	NotMigratedGroups map[string]GroupSummary `json:"notMigratedGroups"`
	DeleteMarkers     int                     `json:"deleteMarkers"`
	Warnings          []string                `json:"warnings,omitempty"`
}

const (
	countItems = iota
	countWithoutMedia
	countTags
	countJoins
	countCollections
	countInCollections
	countCategories
	countPrimaries
	countPosters
	countBytes
)

var countNames = [...]string{
	"Items", "Items without media", "Tags", "Item-tag links", "Collections",
	"Items in collections", "Categories", "Primary media files", "Posters", "Media bytes",
}

const (
	archiveOnly = "archive_only"
	missingFile = "missing_in_old_storage"
	clearedRef  = "clear_reference"
)

func (r *CountRow) recordOld(n int64, reason string) {
	r.Old += n
	if reason != "" && n > 0 {
		r.NotMigrated[reason] += n
	}
}

// sourceCounts uses the frozen model's one record per legacy SQLite row,
// including invalid rows. Only a documented loss can reduce the expected count.
func sourceCounts(m *Manifest, decisions map[string]string) *CountReport {
	plan := Plan(m)
	counts := &CountReport{
		Rows:              make([]CountRow, len(countNames)),
		ProcessingFiles:   len(m.Model.Processing),
		NotMigratedGroups: plan.NotMigrated.Groups,
		DeleteMarkers:     plan.NotMigrated.DeleteMarkers,
	}
	rows := counts.Rows
	for i, name := range countNames {
		rows[i] = CountRow{Name: name, NotMigrated: map[string]int64{}}
	}

	archived := map[string]string{}
	for _, issue := range m.Issues {
		if issue.Blocking && decisions[issue.Code+"\x00"+issue.Entity] == archiveOnly {
			archived[issue.Entity] = archiveOnly
		}
	}
	for _, tag := range m.Model.Tags {
		rows[countTags].recordOld(1, archived[fmt.Sprintf("Tags:%d", tag.ID)])
	}
	for _, link := range m.Model.Joins {
		rows[countJoins].recordOld(1, archived[fmt.Sprintf("join:%d:%d", link.ItemID, link.TagID)])
	}
	for _, collection := range m.Model.Collections {
		rows[countCollections].recordOld(1, archived[fmt.Sprintf("Collections:%d", collection.ID)])
	}
	for _, category := range m.Model.Categories {
		rows[countCategories].recordOld(1, archived[fmt.Sprintf("category:%d", category.ID)])
	}

	latest := latestObjects(m.Objects)
	for _, item := range m.Model.Items {
		entity := fmt.Sprintf("item:%d", item.ID)
		reason := archived[entity]
		rows[countItems].recordOld(1, reason)
		if item.CollectionID != nil {
			collectionReason := reason
			if collectionReason == "" && decisions["dangling_collection\x00"+entity] == clearedRef {
				collectionReason = clearedRef
			}
			rows[countInCollections].recordOld(1, collectionReason)
		}

		primary, present := latest["library\x00"+item.FileName]
		if !present {
			rows[countWithoutMedia].recordOld(1, reason)
		}
		if item.FileName == "" {
			continue
		}
		primaryReason := reason
		if !present && reason == "" && decisions["missing_primary\x00"+entity] == "missing_media" {
			primaryReason = missingFile
		}
		rows[countPrimaries].recordOld(1, primaryReason)
		rows[countBytes].recordOld(primary.Size, reason)
		if item.ThumbnailStatus == "Generated" {
			poster, present := latest["thumbnail\x00"+posterKey(item.FileName)]
			posterReason := reason
			if !present && reason == "" {
				// Generated posters absent from the old inventory are a
				// non-blocking missing_poster issue.
				posterReason = missingFile
			}
			rows[countPosters].recordOld(1, posterReason)
			rows[countBytes].recordOld(poster.Size, reason)
		}
	}
	return counts
}

func (r *CountReport) readTarget(ctx context.Context, db *sql.DB) error {
	return db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM items),
		(SELECT count(*) FROM items WHERE primary_asset_id IS NULL),
		(SELECT count(*) FROM tags),
		(SELECT count(*) FROM item_tags),
		(SELECT count(*) FROM collections),
		(SELECT count(*) FROM items WHERE collection_id IS NOT NULL),
		(SELECT count(*) FROM saved_searches)`).Scan(
		&r.Rows[countItems].New, &r.Rows[countWithoutMedia].New, &r.Rows[countTags].New,
		&r.Rows[countJoins].New, &r.Rows[countCollections].New, &r.Rows[countInCollections].New,
		&r.Rows[countCategories].New,
	)
}

func (r *CountReport) compare() error {
	var mismatches []string
	for i := range r.Rows {
		row := &r.Rows[i]
		expected := row.Old
		for _, loss := range row.NotMigrated {
			expected -= loss
		}
		row.Status = "OK"
		if row.New != expected {
			row.Status = "MISMATCH"
			mismatches = append(mismatches, fmt.Sprintf("%s (new %d, expected %d)", row.Name, row.New, expected))
		}
	}
	if len(mismatches) != 0 {
		return fmt.Errorf("migration count MISMATCH: %s", strings.Join(mismatches, ", "))
	}
	return nil
}

// WriteText renders the same numeric evidence on initial verification and
// completed reruns. listPath is the location visible to the host operator.
func (r *CountReport) WriteText(w io.Writer, listPath string) error {
	var out strings.Builder
	out.WriteString("Migration count report\n")
	table := tabwriter.NewWriter(&out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(table, "Measure\tOld\tNot migrated (reason)\tNew\tStatus")
	for _, row := range r.Rows {
		var losses []string
		for _, reason := range slices.Sorted(maps.Keys(row.NotMigrated)) {
			losses = append(losses, fmt.Sprintf("%d (%s)", row.NotMigrated[reason], reason))
		}
		loss := strings.Join(losses, ", ")
		if loss == "" {
			loss = "0"
		}
		fmt.Fprintf(table, "%s\t%d\t%s\t%d\t%s\n", row.Name, row.Old, loss, row.New, row.Status)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	fmt.Fprintf(&out, "Legacy ProcessingFiles records: %d\n", r.ProcessingFiles)
	fmt.Fprintf(&out, "Objects left in old storage (list: %s)\n", listPath)
	for _, name := range slices.Sorted(maps.Keys(r.NotMigratedGroups)) {
		group := r.NotMigratedGroups[name]
		fmt.Fprintf(&out, "  %s: %d files, %d bytes\n", name, group.Objects, group.Bytes)
	}
	if len(r.NotMigratedGroups) == 0 {
		out.WriteString("  0 files, 0 bytes\n")
	}
	if r.DeleteMarkers > 0 {
		fmt.Fprintf(&out, "Delete markers excluded from the list: %d\n", r.DeleteMarkers)
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(&out, "Warning: %s\n", warning)
	}
	_, err := io.WriteString(w, out.String())
	return err
}
