package services

import (
	"errors"

	"github.com/washhome/api/internal/httpx"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Concurrency rules used across the services:
//   - State changes are compare-and-set updates ("... WHERE status = <what we
//     read>"): optimistic locking, with the status as the version. Zero rows
//     affected means someone else changed the record first.
//   - Flows that touch several rows and call Stripe (cancel with refund,
//     delivery updates) lock the order row first: pessimistic locking.
//   - Creating orders accepts an Idempotency-Key, and every Stripe call that
//     moves money sends one, so a retried request does the work once.

// errChanged answers a compare-and-set that lost the race.
var errChanged = httpx.Conflict("o pedido acabou de ser alterado por outra ação; atualize a página")

// forUpdate locks the selected rows until the transaction ends (SELECT ... FOR
// UPDATE). SQLite has no row locks, but its transactions already run one at a
// time (a single connection), so it needs none.
func forUpdate(tx *gorm.DB) *gorm.DB {
	if tx.Dialector.Name() == "postgres" {
		return tx.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return tx
}

// asHTTPError keeps an *httpx.Error returned from inside a transaction.
func asHTTPError(err error) error {
	var herr *httpx.Error
	if errors.As(err, &herr) {
		return herr
	}
	return httpx.Internal(err)
}

// idemKey is nil for an empty Idempotency-Key, so orders without one don't
// collide on the unique index (NULLs are distinct).
func idemKey(key string) *string {
	if key == "" {
		return nil
	}
	return &key
}
