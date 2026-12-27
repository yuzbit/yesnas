package tasks

import (
	"context"
	"database/sql"
	"time"

	"github.com/lib/pq"
)

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db} }

func (s *Store) Save(ctx context.Context, t Task) error {
	end := sql.NullTime{Time: time.UnixMilli(t.End), Valid: t.End > 0}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tasks (id, key, source, name, detail, state, error, started_at, ended_at, by_name)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (id) DO UPDATE SET name = $4, detail = $5, state = $6, error = $7, ended_at = $9`,
		t.ID, t.key, t.Source, t.Name, t.Detail, t.State, t.Error, time.UnixMilli(t.Start), end, t.By)
	return err
}

func (s *Store) Delete(ctx context.Context, ids []int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ANY($1)`, pq.Array(ids))
	return err
}

// Clear deletes all finished or all failed records.
func (s *Store) Clear(ctx context.Context, state State) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE state = $1`, state)
	return err
}

// Prune deletes all but the most recent n records; running ones stay.
func (s *Store) Prune(ctx context.Context, n int) error {
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM tasks WHERE state <> 'run' AND id <= (SELECT id FROM tasks ORDER BY id DESC OFFSET $1 LIMIT 1)`, n)
	return err
}

// List returns the most recent n records and everything still running, newest first.
func (s *Store) List(ctx context.Context, n int) ([]Task, error) {
	return s.read(ctx, `
		WHERE state = 'run' OR id >= COALESCE((SELECT id FROM tasks ORDER BY id DESC OFFSET $1 LIMIT 1), 0) ORDER BY id DESC`, n-1)
}

// Ended returns the n finished or failed records that ended last, and how many there are of each.
func (s *Store) Ended(ctx context.Context, state State, n int) (list []Task, done, failed int, err error) {
	err = s.db.QueryRowContext(ctx, `
		SELECT count(*) FILTER (WHERE state = 'done'), count(*) FILTER (WHERE state = 'fail') FROM tasks`).Scan(&done, &failed)
	if err != nil {
		return nil, 0, 0, err
	}
	list, err = s.read(ctx, `WHERE state = $1 ORDER BY ended_at DESC, id DESC LIMIT $2`, state, n)
	return list, done, failed, err
}

func (s *Store) read(ctx context.Context, where string, args ...any) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, key, source, name, detail, state, error, started_at, ended_at, by_name FROM tasks `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t := Task{Pct: -1, Left: -1}
		var start time.Time
		var end sql.NullTime
		if err := rows.Scan(&t.ID, &t.key, &t.Source, &t.Name, &t.Detail, &t.State, &t.Error, &start, &end, &t.By); err != nil {
			return nil, err
		}
		t.Start = start.UnixMilli()
		if end.Valid {
			t.End = end.Time.UnixMilli()
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
