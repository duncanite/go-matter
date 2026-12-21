package fabric_test

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/duncanite/go-matter/internal/fabric"
)

// opened is a bridge's database in a directory of the test's, with one
// table to write.
func opened(t *testing.T) *sql.DB {
	t.Helper()

	state, err := fabric.OpenState(filepath.Join(t.TempDir(), "bridge.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = state.Close() })

	if _, err = state.ExecContext(t.Context(), "CREATE TABLE kept (said TEXT)"); err != nil {
		t.Fatal(err)
	}

	return state
}

// Every connection of the pool is set alike, not the first one alone.
func TestEveryConnectionOfTheStateIsSetAlike(t *testing.T) {
	t.Parallel()

	state := opened(t)

	for range 4 {
		conn, err := state.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		// Kept until the test ends, so that the next is another.
		t.Cleanup(func() { _ = conn.Close() })

		var (
			journal       string
			wait, foreign int
		)

		for pragma, into := range map[string]any{
			"PRAGMA journal_mode": &journal, "PRAGMA busy_timeout": &wait, "PRAGMA foreign_keys": &foreign,
		} {
			if err = conn.QueryRowContext(t.Context(), pragma).Scan(into); err != nil {
				t.Fatal(pragma, err)
			}
		}

		if journal != "wal" || wait != math.MaxInt32 || foreign != 1 {
			t.Fatalf("journal %q, wait %d, foreign keys %d", journal, wait, foreign)
		}
	}
}

func TestAWriterWaitsForAnotherAsLongAsItsContextLets(t *testing.T) {
	t.Parallel()

	state := opened(t)

	writing, err := state.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = writing.ExecContext(t.Context(), "INSERT INTO kept VALUES ('first')"); err != nil {
		t.Fatal(err)
	}

	// One that reads is not kept waiting by the one that writes.
	var count int
	if err = state.QueryRowContext(t.Context(), "SELECT count(*) FROM kept").Scan(&count); err != nil || count != 0 {
		t.Fatalf("reading beside a writer: %d rows, %v", count, err)
	}

	// One that writes waits, and is let go when its context ends.
	const patience = 300 * time.Millisecond

	short, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()

	asked := time.Now()

	_, err = state.ExecContext(short, "INSERT INTO kept VALUES ('refused')")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a writer whose context ended: %v", err)
	}

	if waited := time.Since(asked); waited < patience {
		t.Fatalf("a writer waited %s of the %s it was given", waited, patience)
	}

	// One with no end to its context has its turn when the other is done.
	done := make(chan error, 1)

	go func() {
		_, failed := state.ExecContext(context.WithoutCancel(t.Context()), "INSERT INTO kept VALUES ('second')")
		done <- failed
	}()

	select {
	case err = <-done:
		t.Fatalf("a writer did not wait for the one before it: %v", err)
	case <-time.After(patience):
	}

	if err = writing.Commit(); err != nil {
		t.Fatal(err)
	}

	if err = <-done; err != nil {
		t.Fatal(err)
	}

	if err = state.QueryRowContext(t.Context(), "SELECT count(*) FROM kept").Scan(&count); err != nil || count != 2 {
		t.Fatalf("after both wrote: %d rows, %v", count, err)
	}
}

func TestTheStateIsOneHoldersAtATime(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "bridge.db")

	first, err := fabric.OpenState(path)
	if err != nil {
		t.Fatal(err)
	}

	if _, err = fabric.OpenState(path); !errors.Is(err, fabric.ErrStateHeld) {
		t.Fatalf("opening a state that is held: %v", err)
	}

	if err = first.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := fabric.OpenState(path)
	if err != nil {
		t.Fatalf("opening a state that was let go: %v", err)
	}

	if err = again.Close(); err != nil {
		t.Fatal(err)
	}
}
