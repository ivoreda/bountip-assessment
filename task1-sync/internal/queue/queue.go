package queue

import (
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite"

	"github.com/bountip/task1-sync/internal/models"
)

// Queue is a SQLite-backed local operation queue simulating an offline POS client.
type Queue struct {
	db *sql.DB
}

func Open(path string) (*Queue, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	q := &Queue{db: db}
	if err := q.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return q, nil
}

func (q *Queue) Close() error {
	return q.db.Close()
}

func (q *Queue) migrate() error {
	_, err := q.db.Exec(`
		CREATE TABLE IF NOT EXISTS operations (
			id TEXT PRIMARY KEY,
			type TEXT NOT NULL,
			item_id TEXT NOT NULL,
			delta INTEGER NOT NULL,
			seq INTEGER NOT NULL,
			timestamp TEXT NOT NULL,
			base_version INTEGER NOT NULL DEFAULT 0,
			synced INTEGER NOT NULL DEFAULT 0
		);
		CREATE INDEX IF NOT EXISTS idx_operations_unsynced ON operations(synced, seq);
	`)
	return err
}

func (q *Queue) Enqueue(op models.Operation) error {
	if op.Timestamp.IsZero() {
		op.Timestamp = time.Now().UTC()
	}
	seq, err := q.nextSeq()
	if err != nil {
		return err
	}
	op.Seq = seq

	_, err = q.db.Exec(`
		INSERT INTO operations (id, type, item_id, delta, seq, timestamp, base_version, synced)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0)
	`, op.ID, op.Type, op.ItemID, op.Delta, op.Seq, op.Timestamp.Format(time.RFC3339Nano), op.BaseVersion)
	return err
}

func (q *Queue) nextSeq() (int64, error) {
	var maxSeq sql.NullInt64
	err := q.db.QueryRow(`SELECT MAX(seq) FROM operations`).Scan(&maxSeq)
	if err != nil {
		return 0, err
	}
	if !maxSeq.Valid {
		return 1, nil
	}
	return maxSeq.Int64 + 1, nil
}

func (q *Queue) PendingBatch(limit int) ([]models.Operation, error) {
	rows, err := q.db.Query(`
		SELECT id, type, item_id, delta, seq, timestamp, base_version
		FROM operations WHERE synced = 0 ORDER BY seq ASC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ops []models.Operation
	for rows.Next() {
		var op models.Operation
		var ts string
		if err := rows.Scan(&op.ID, &op.Type, &op.ItemID, &op.Delta, &op.Seq, &ts, &op.BaseVersion); err != nil {
			return nil, err
		}
		op.Timestamp, err = time.Parse(time.RFC3339Nano, ts)
		if err != nil {
			return nil, fmt.Errorf("parse timestamp: %w", err)
		}
		ops = append(ops, op)
	}
	return ops, rows.Err()
}

func (q *Queue) MarkSynced(ids []string) error {
	tx, err := q.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`UPDATE operations SET synced = 1 WHERE id = ?`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, id := range ids {
		if _, err := stmt.Exec(id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
