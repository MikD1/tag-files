package catalog

import (
	"context"
	"database/sql"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
)

type LibraryPage struct {
	Entries                                  []LibraryEntry
	TotalResults, Page, PageSize, TotalPages int
	Seed                                     string
}

type LibraryEntry struct {
	Item       *Item
	Collection *dbgen.GetCollectionSummaryRow
}

func libraryFilter(f Filter) (string, []any, error) {
	if f.Query != nil || f.CollectionID != nil || f.CategoryID != nil {
		return "", nil, domain.Invalid("source", "Grouped library results only support a media kind filter")
	}
	return readyFilter(f.Kind)
}

// Item and collection IDs are positive. Negative collection keys keep the two
// spaces distinct, including when hashing the finished cards for Random.
const cardID = "COALESCE(-i.collection_id,i.id)"

func Library(ctx context.Context, db *sql.DB, options ListOptions) (LibraryPage, error) {
	o, err := normalize(options)
	if err != nil {
		return LibraryPage{}, err
	}
	filter, args, err := libraryFilter(o.Filter)
	if err != nil {
		return LibraryPage{}, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return LibraryPage{}, err
	}
	defer tx.Rollback()
	p := LibraryPage{Entries: []LibraryEntry{}, Page: o.Page, PageSize: o.PageSize, Seed: o.Seed}
	if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT `+cardID+`) FROM items i WHERE `+filter, args...).Scan(&p.TotalResults); err != nil {
		return LibraryPage{}, err
	}
	p.TotalPages = (p.TotalResults + o.PageSize - 1) / o.PageSize
	if o.Page > p.TotalPages {
		return p, tx.Commit()
	}

	query := `SELECT DISTINCT ` + cardID + ` FROM items i WHERE ` + filter
	if o.Sort != Random {
		// Rank the matches in the ordinary item order before keeping the
		// first position for each card. This preserves all ties and NULLs.
		query = `WITH ranked AS (
			SELECT ` + cardID + ` AS card, row_number() OVER (ORDER BY ` + sortSQL[o.Sort] + `) AS pos
			FROM items i WHERE ` + filter + `
		) SELECT card FROM ranked GROUP BY card ORDER BY min(pos)`
	}
	ids, err := pageIDs(ctx, tx, query, args, o)
	if err != nil {
		return LibraryPage{}, err
	}
	q := dbgen.New(tx)
	var kind sql.NullString
	if o.Filter.Kind != nil {
		kind = sql.NullString{String: string(*o.Filter.Kind), Valid: true}
	}
	for _, id := range ids {
		if id < 0 {
			collection, err := q.GetCollectionSummary(ctx, dbgen.GetCollectionSummaryParams{ID: -id, Kind: kind})
			if err != nil {
				return LibraryPage{}, err
			}
			p.Entries = append(p.Entries, LibraryEntry{Collection: &collection})
		} else {
			item, err := get(ctx, q, id)
			if err != nil {
				return LibraryPage{}, err
			}
			p.Entries = append(p.Entries, LibraryEntry{Item: &item})
		}
	}
	return p, tx.Commit()
}

// SnapshotLibrary skips collection cards before applying the navigation limit.
// Standalone IDs retain the same relative order under every sort, including
// Random, which assigns a score to each ID independently.
func SnapshotLibrary(ctx context.Context, tx *sql.Tx, options ListOptions, limit int) ([]int64, string, error) {
	if err := validateSnapshotLimit(limit); err != nil {
		return nil, "", err
	}
	o, err := normalize(options)
	if err != nil {
		return nil, "", err
	}
	filter, args, err := libraryFilter(o.Filter)
	if err != nil {
		return nil, "", err
	}
	return snapshotIDs(ctx, tx, filter+" AND i.collection_id IS NULL", args, o, limit)
}
