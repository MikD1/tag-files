package catalog

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"fmt"
	"sort"
	"strings"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/organization"
	"github.com/mikd1/tag-files/app/internal/search"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
)

type Sort string

const (
	UploadedDesc      Sort = "UploadedDesc"
	UploadedAsc       Sort = "UploadedAsc"
	VideoDurationDesc Sort = "VideoDurationDesc"
	VideoDurationAsc  Sort = "VideoDurationAsc"
	ViewCountDesc     Sort = "ViewCountDesc"
	ViewCountAsc      Sort = "ViewCountAsc"
	Random            Sort = "Random"
)

var sortSQL = map[Sort]string{
	UploadedDesc: "i.uploaded_at_utc DESC,i.id ASC", UploadedAsc: "i.uploaded_at_utc ASC,i.id ASC",
	VideoDurationDesc: "i.duration_ticks DESC,i.id ASC", VideoDurationAsc: "i.duration_ticks ASC,i.id ASC",
	ViewCountDesc: "i.view_count DESC,i.id ASC", ViewCountAsc: "i.view_count ASC,i.id ASC", Random: "i.id ASC",
}

type Filter struct {
	Query        *string
	Kind         *domain.MediaKind
	CategoryID   *int64
	CollectionID *int64
}
type ListOptions struct {
	Filter         Filter
	Sort           Sort
	Page, PageSize int
	Seed           string
}
type Page struct {
	Items                                  []Item
	TotalItems, Page, PageSize, TotalPages int
	Seed                                   string
}

func normalize(o ListOptions) (ListOptions, error) {
	if o.Sort == "" {
		o.Sort = UploadedDesc
	}
	if _, ok := sortSQL[o.Sort]; !ok {
		return o, domain.Invalid("sort", "Invalid sort order")
	}
	if o.Page == 0 {
		o.Page = 1
	}
	if o.PageSize == 0 {
		o.PageSize = 24
	}
	if o.Page < 1 || int64(o.Page) > domain.MaxSafeInteger || o.PageSize < 1 || o.PageSize > 300 {
		return o, domain.Invalid("page", "Invalid page or page size")
	}
	if len(o.Seed) > 128 {
		return o, domain.Invalid("seed", "Seed is too long")
	}
	if o.Sort == Random && o.Seed == "" {
		o.Seed = rand.Text()
	}
	return o, nil
}

func readyFilter(kind *domain.MediaKind) (string, []any, error) {
	if kind == nil {
		return "i.state='ready'", nil, nil
	}
	if err := kind.Validate(); err != nil {
		return "", nil, err
	}
	return "i.state='ready' AND i.media_kind=?", []any{string(*kind)}, nil
}

func predicate(ctx context.Context, q *dbgen.Queries, f Filter) (string, []any, error) {
	var ast *search.Expr
	var err error
	kind := f.Kind
	if f.CategoryID != nil {
		if f.Query != nil || f.Kind != nil {
			return "", nil, domain.Invalid("categoryId", "Choose a category or query and kind")
		}
		if err := domain.ValidateID(*f.CategoryID); err != nil {
			return "", nil, err
		}
		category, err := q.GetCategory(ctx, *f.CategoryID)
		if err != nil {
			return "", nil, notFound(err)
		}
		ast, err = organization.CategoryAST(category)
		if err != nil {
			return "", nil, err
		}
		if category.MediaKind.Valid {
			k := domain.MediaKind(category.MediaKind.String)
			kind = &k
		}
	} else {
		text := ""
		if f.Query != nil {
			text = *f.Query
		}
		ast, err = search.Parse(text)
		if err != nil {
			return "", nil, err
		}
		tags, err := q.ListTags(ctx)
		if err != nil {
			return "", nil, err
		}
		names := make([]search.NamedTag, len(tags))
		for i, tag := range tags {
			names[i] = search.NamedTag{ID: tag.ID, Name: tag.Name}
		}
		ast, err = search.Bind(ast, names)
		if err != nil {
			return "", nil, err
		}
	}
	tags, tagArgs, err := search.Compile(ast)
	if err != nil {
		return "", nil, err
	}
	filter, args, err := readyFilter(kind)
	if err != nil {
		return "", nil, err
	}
	filter += " AND (" + tags + ")"
	args = append(args, tagArgs...)
	if f.CollectionID != nil {
		if err := domain.ValidateID(*f.CollectionID); err != nil {
			return "", nil, err
		}
		filter += " AND i.collection_id=?"
		args = append(args, *f.CollectionID)
	}
	return filter, args, nil
}

func List(ctx context.Context, db *sql.DB, options ListOptions) (Page, error) {
	o, err := normalize(options)
	if err != nil {
		return Page{}, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	page, err := ListInTx(ctx, tx, o)
	if err != nil {
		return Page{}, err
	}
	return page, tx.Commit()
}

func ListInTx(ctx context.Context, tx *sql.Tx, options ListOptions) (Page, error) {
	o, err := normalize(options)
	if err != nil {
		return Page{}, err
	}
	filter, args, err := predicate(ctx, dbgen.New(tx), o.Filter)
	if err != nil {
		return Page{}, err
	}
	return selectPage(ctx, tx, filter, args, o)
}

func selectPage(ctx context.Context, tx *sql.Tx, filter string, args []any, o ListOptions) (Page, error) {
	p := Page{Items: []Item{}, Page: o.Page, PageSize: o.PageSize, Seed: o.Seed}
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM items i WHERE `+filter, args...).Scan(&p.TotalItems); err != nil {
		return p, err
	}
	p.TotalPages = (p.TotalItems + o.PageSize - 1) / o.PageSize
	if o.Page > p.TotalPages {
		return p, nil
	}
	query := `SELECT i.id FROM items i WHERE ` + filter + ` ORDER BY ` + sortSQL[o.Sort]
	ids, err := pageIDs(ctx, tx, query, args, o)
	if err != nil {
		return p, err
	}
	err = p.loadItems(ctx, dbgen.New(tx), ids)
	return p, err
}

func pageIDs(ctx context.Context, tx *sql.Tx, query string, args []any, o ListOptions) ([]int64, error) {
	queryArgs := append([]any(nil), args...)
	offset := (o.Page - 1) * o.PageSize
	if o.Sort != Random {
		query += " LIMIT ? OFFSET ?"
		queryArgs = append(queryArgs, o.PageSize, offset)
	}
	ids, err := readIDs(ctx, tx, query, queryArgs...)
	if err != nil {
		return nil, err
	}
	if o.Sort == Random {
		orderRandom(ids, o.Seed)
		ids = ids[offset:]
		ids = ids[:min(o.PageSize, len(ids))]
	}
	return ids, nil
}

func readIDs(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int64, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []int64{}
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (p *Page) loadItems(ctx context.Context, q *dbgen.Queries, ids []int64) error {
	for _, id := range ids {
		item, err := get(ctx, q, id)
		if err != nil {
			return err
		}
		p.Items = append(p.Items, item)
	}
	return nil
}

func orderRandom(ids []int64, seed string) {
	scores := make(map[int64][32]byte, len(ids))
	for _, id := range ids {
		input := make([]byte, len(seed)+8)
		copy(input, seed)
		binary.BigEndian.PutUint64(input[len(seed):], uint64(id))
		scores[id] = sha256.Sum256(input)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := scores[ids[i]], scores[ids[j]]
		c := bytes.Compare(a[:], b[:])
		if c == 0 {
			return ids[i] < ids[j]
		}
		return c < 0
	})
}

// Snapshot uses the caller's transaction so query binding, category version
// and order can be captured together. It rejects oversized contexts explicitly
// and never presents a truncated context as the complete search result.
func Snapshot(ctx context.Context, tx *sql.Tx, options ListOptions, limit int) ([]int64, string, error) {
	if err := validateSnapshotLimit(limit); err != nil {
		return nil, "", err
	}
	o, err := normalize(options)
	if err != nil {
		return nil, "", err
	}
	filter, args, err := predicate(ctx, dbgen.New(tx), o.Filter)
	if err != nil {
		return nil, "", err
	}
	return snapshotIDs(ctx, tx, filter, args, o, limit)
}

func snapshotIDs(ctx context.Context, tx *sql.Tx, filter string, args []any, o ListOptions, limit int) ([]int64, string, error) {
	args = append(args, limit+1)
	ids, err := readIDs(ctx, tx, `SELECT i.id FROM items i WHERE `+filter+` ORDER BY `+sortSQL[o.Sort]+` LIMIT ?`, args...)
	if err != nil {
		return nil, "", err
	}
	if err := checkSnapshotSize(len(ids), limit); err != nil {
		return nil, "", err
	}
	if o.Sort == Random {
		orderRandom(ids, o.Seed)
	}
	return ids, o.Seed, nil
}

func validateSnapshotLimit(limit int) error {
	if limit < 1 || limit > 20000 {
		return domain.Invalid("context", "Invalid snapshot limit")
	}
	return nil
}

func checkSnapshotSize(count, limit int) error {
	if count > limit {
		return domain.Invalid("context", "Navigation is limited to 20000 items; narrow the search")
	}
	return nil
}

func Similar(ctx context.Context, db *sql.DB, id int64, page, pageSize int) (Page, error) {
	if err := domain.ValidateID(id); err != nil {
		return Page{}, err
	}
	o, err := normalize(ListOptions{Page: page, PageSize: pageSize, Sort: UploadedDesc})
	if err != nil {
		return Page{}, err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Page{}, err
	}
	defer tx.Rollback()
	if _, err := dbgen.New(tx).GetItem(ctx, id); err != nil {
		return Page{}, notFound(err)
	}
	filter := strings.Join([]string{
		`i.state='ready' AND i.id<>?`,
		`EXISTS (SELECT 1 FROM item_tags source WHERE source.item_id=?)`,
		`NOT EXISTS (SELECT tag_id FROM item_tags WHERE item_id=i.id EXCEPT SELECT tag_id FROM item_tags WHERE item_id=?)`,
		`NOT EXISTS (SELECT tag_id FROM item_tags WHERE item_id=? EXCEPT SELECT tag_id FROM item_tags WHERE item_id=i.id)`,
	}, " AND ")
	result, err := selectPage(ctx, tx, filter, []any{id, id, id, id}, o)
	if err != nil {
		return Page{}, fmt.Errorf("similar items: %w", err)
	}
	return result, tx.Commit()
}
