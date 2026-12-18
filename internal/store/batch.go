package store

import (
	"context"
	"database/sql"
	"errors"
	"sync"
)

// conn is what statements run on: the database or a transaction.
type conn interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type batchKey struct{}

// batch is the transaction a Batch's writes share. It begins at the first
// write, taking the writer mutex until the batch ends.
type batch struct {
	s  *Store
	mu sync.Mutex
	tx *sql.Tx
}

// Batch runs fn with a context whose writes through this store (AddArticles,
// SaveEvent, Assign, Prune) share one transaction, committed when fn returns:
// one commit in place of one per statement. Reads with that context see the
// batch's writes. The transaction begins at the first write and holds the
// writer mutex from then on, so other writers wait for the batch's end and
// readers on other contexts still see the last commit (WAL).
//
// What fn wrote is committed even when fn fails, as it would have been without
// a batch: a caller keeping state in memory (the clusterer) stays in step with
// the store. fn must not use the store's other writers (storylines, watches)
// with the batch's context: they would wait for the batch's own end. A Batch
// inside a Batch of the same store joins it.
func (s *Store) Batch(ctx context.Context, fn func(context.Context) error) error {
	if s.batchOf(ctx) != nil {
		return fn(ctx)
	}
	b := &batch{s: s}
	err := fn(context.WithValue(ctx, batchKey{}, b))
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tx == nil {
		return err
	}
	cerr := b.tx.Commit()
	b.tx = nil
	s.mu.Unlock()
	if err == nil {
		err = cerr
	}
	return err
}

func (s *Store) batchOf(ctx context.Context) *batch {
	if b, ok := ctx.Value(batchKey{}).(*batch); ok && b.s == s {
		return b
	}
	return nil
}

// begin returns the batch's transaction, beginning it on the first call. It
// is begun without the context's cancellation: a cancelled caller would
// otherwise roll back what Batch is about to commit.
func (b *batch) begin(ctx context.Context) (*sql.Tx, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tx != nil {
		return b.tx, nil
	}
	b.s.mu.Lock()
	tx, err := b.s.db.BeginTx(context.WithoutCancel(ctx), nil)
	if err != nil {
		b.s.mu.Unlock()
		return nil, err
	}
	b.tx = tx
	return tx, nil
}

// write runs f on the connection writes go to: the batch's transaction when
// ctx carries one, else the database under the writer mutex.
func (s *Store) write(ctx context.Context, f func(conn) error) error {
	if b := s.batchOf(ctx); b != nil {
		tx, err := b.begin(ctx)
		if err != nil {
			return err
		}
		return f(tx)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return f(s.db)
}

// writeTx is write for several statements that must commit together: in a
// batch they join its transaction, else they get one of their own.
func (s *Store) writeTx(ctx context.Context, f func(conn) error) error {
	return s.write(ctx, func(c conn) error {
		db, ok := c.(*sql.DB)
		if !ok {
			return savepoint(ctx, c, f)
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := f(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// savepoint runs f inside the batch's transaction so that its statements
// stand or fall together without ending the batch.
func savepoint(ctx context.Context, c conn, f func(conn) error) error {
	if _, err := c.ExecContext(ctx, `SAVEPOINT store_write`); err != nil {
		return err
	}
	if err := f(c); err != nil {
		if _, rerr := c.ExecContext(context.WithoutCancel(ctx), `ROLLBACK TO store_write`); rerr != nil {
			return errors.Join(err, rerr)
		}
		c.ExecContext(context.WithoutCancel(ctx), `RELEASE store_write`)
		return err
	}
	_, err := c.ExecContext(ctx, `RELEASE store_write`)
	return err
}

// read is the connection reads go to: the batch's transaction once it has
// begun, so the batch reads its own writes, else the database.
func (s *Store) read(ctx context.Context) conn {
	if b := s.batchOf(ctx); b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.tx != nil {
			return b.tx
		}
	}
	return s.db
}
