package organization

import (
	"context"
	"database/sql"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
)

type CollectionPatch struct {
	Name      *string
	ParentID  *int64
	SetParent bool // An explicit null moves the collection to the top level.
}

func collectionParent(ctx context.Context, q *dbgen.Queries, movingID int64, parentID *int64) (sql.NullInt64, error) {
	if parentID == nil {
		return sql.NullInt64{}, nil
	}
	if err := domain.ValidateID(*parentID); err != nil {
		return sql.NullInt64{}, err
	}
	ancestors, err := q.CollectionAncestry(ctx, *parentID)
	if err != nil {
		return sql.NullInt64{}, err
	}
	if len(ancestors) == 0 {
		return sql.NullInt64{}, domain.ErrNotFound
	}
	// UNION bounds the walk even if the stored parent chain is already cyclic.
	rooted := false
	for _, ancestor := range ancestors {
		if ancestor.ID == movingID {
			return sql.NullInt64{}, domain.Invalid("parentId", "A collection cannot be moved into itself or a descendant")
		}
		if !ancestor.ParentID.Valid {
			rooted = true
		}
	}
	if !rooted {
		return sql.NullInt64{}, domain.Invalid("parentId", "The destination has no root")
	}
	return sql.NullInt64{Int64: *parentID, Valid: true}, nil
}

func CreateCollection(ctx context.Context, tx *sql.Tx, name string, parentID *int64) (dbgen.Collection, error) {
	if err := domain.ValidateName(name); err != nil {
		return dbgen.Collection{}, err
	}
	q := dbgen.New(tx)
	parent, err := collectionParent(ctx, q, 0, parentID)
	if err != nil {
		return dbgen.Collection{}, err
	}
	row, err := q.CreateCollection(ctx, dbgen.CreateCollectionParams{Name: name, ParentID: parent})
	if err != nil {
		return row, err
	}
	return row, q.AdvanceSearchGeneration(ctx)
}

func PatchCollection(ctx context.Context, tx *sql.Tx, id, version int64, patch CollectionPatch) (dbgen.Collection, error) {
	if err := domain.ValidateID(id); err != nil {
		return dbgen.Collection{}, err
	}
	if patch.Name == nil && !patch.SetParent {
		return dbgen.Collection{}, domain.Invalid("collection", "Specify a name or parent")
	}
	q := dbgen.New(tx)
	row, err := q.GetCollection(ctx, id)
	if err != nil {
		return row, notFound(err)
	}
	if row.Version != version {
		return row, domain.ErrStaleVersion
	}
	if patch.Name != nil {
		if err := domain.ValidateName(*patch.Name); err != nil {
			return row, err
		}
		row.Name = *patch.Name
	}
	if patch.SetParent {
		row.ParentID, err = collectionParent(ctx, q, id, patch.ParentID)
		if err != nil {
			return row, err
		}
	}
	row, err = q.UpdateCollection(ctx, dbgen.UpdateCollectionParams{ID: id, Version: version, Name: row.Name, ParentID: row.ParentID})
	if err != nil {
		return row, err
	}
	return row, q.AdvanceSearchGeneration(ctx)
}

func DeleteCollection(ctx context.Context, tx *sql.Tx, id, version int64) error {
	if err := domain.ValidateID(id); err != nil {
		return err
	}
	q := dbgen.New(tx)
	row, err := q.GetCollection(ctx, id)
	if err != nil {
		return notFound(err)
	}
	if row.Version != version {
		return domain.ErrStaleVersion
	}
	removed := sql.NullInt64{Int64: id, Valid: true}
	if err := q.PromoteCollectionChildren(ctx, dbgen.PromoteCollectionChildrenParams{RemovedID: removed, Destination: row.ParentID}); err != nil {
		return err
	}
	if err := q.ClearCollectionItems(ctx, removed); err != nil {
		return err
	}
	if err := q.ClearCollectionUploads(ctx, removed); err != nil {
		return err
	}
	n, err := q.DeleteCollection(ctx, dbgen.DeleteCollectionParams{ID: id, Version: version})
	if err != nil {
		return err
	}
	if n != 1 {
		return domain.ErrStaleVersion
	}
	return q.AdvanceSearchGeneration(ctx)
}
