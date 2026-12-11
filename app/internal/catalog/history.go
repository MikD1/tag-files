package catalog

import (
	"context"
	"database/sql"
	"slices"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
)

const HistoryPageSize = 300

func History(ctx context.Context, db *sql.DB, page, pageSize int) (Page, error) {
	o, err := normalize(ListOptions{Page: page, PageSize: pageSize})
	if err != nil {
		return Page{}, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	q := dbgen.New(tx)
	count, err := q.CountHistoryItems(ctx)
	if err != nil {
		return Page{}, err
	}
	result := Page{Page: o.Page, PageSize: o.PageSize, TotalItems: int(count), Items: []Item{}}
	result.TotalPages = (result.TotalItems + o.PageSize - 1) / o.PageSize
	if o.Page <= result.TotalPages {
		ids, err := q.ListHistoryItemIDs(ctx, dbgen.ListHistoryItemIDsParams{
			MaxItems: int64(o.PageSize),
			StartAt:  int64(o.Page-1) * int64(o.PageSize),
		})
		if err != nil {
			return Page{}, err
		}
		if err := result.loadItems(ctx, q, ids); err != nil {
			return Page{}, err
		}
	}
	return result, tx.Commit()
}

func SnapshotHistory(ctx context.Context, tx *sql.Tx, limit int, anchorID *int64) ([]int64, error) {
	if err := validateSnapshotLimit(limit); err != nil {
		return nil, err
	}
	if anchorID != nil {
		if err := domain.ValidateID(*anchorID); err != nil {
			return nil, err
		}
	}
	q := dbgen.New(tx)
	count, err := q.CountHistoryItems(ctx)
	if err != nil {
		return nil, err
	}
	page := dbgen.ListHistoryItemIDsParams{MaxItems: int64(limit)}
	if count > int64(limit) {
		if anchorID == nil {
			return nil, checkSnapshotSize(int(count), limit)
		}
		position, err := q.GetHistoryPosition(ctx, *anchorID)
		if err != nil {
			return nil, notFound(err)
		}
		page.MaxItems = HistoryPageSize
		page.StartAt = position / HistoryPageSize * HistoryPageSize
	}
	ids, err := q.ListHistoryItemIDs(ctx, page)
	if err != nil {
		return nil, err
	}
	if anchorID != nil && !slices.Contains(ids, *anchorID) {
		return nil, domain.ErrNotFound
	}
	return ids, nil
}
