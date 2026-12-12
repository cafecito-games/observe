// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package storage

import (
	"context"
	"database/sql"

	sq "github.com/Masterminds/squirrel"
)

type rowQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func queryRows(ctx context.Context, db rowQueryer, query sq.SelectBuilder) (*sql.Rows, error) {
	statement, args, err := query.ToSql()
	if err != nil {
		return nil, err
	}
	return db.QueryContext(ctx, statement, args...)
}
