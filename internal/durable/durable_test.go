package durable_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/duncanite/go-matter/internal/durable"
)

var errRefused = errors.New("refused")

type kept struct {
	Count int               `json:"count,omitempty"`
	Bytes []byte            `json:"bytes,omitempty"`
	Named map[string]string `json:"named,omitempty"`
}

func open(t *testing.T, path string) *durable.File[kept] {
	t.Helper()

	file, err := durable.Open[kept](path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = file.Close() })

	return file
}

func count(t *testing.T, file *durable.File[kept]) int {
	t.Helper()

	var seen int

	if err := file.View(func(value *kept) error {
		seen = value.Count

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	return seen
}

func TestAChangeIsThereWhenTheFileIsOpenedAgain(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "kept.json")

	first := open(t, path)
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a file nothing was written to: %v", err)
	}

	if err := first.Update(t.Context(), func(value *kept) error {
		value.Count = 3
		value.Named = map[string]string{"a": "b"}

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	again := open(t, path)
	if seen := count(t, again); seen != 3 {
		t.Fatalf("read back %d", seen)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if mode := info.Mode().Perm(); mode&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("the file is open to others: %v", mode)
	}
}

func TestAChangeThatFailsChangesNothing(t *testing.T) {
	t.Parallel()

	file := open(t, filepath.Join(t.TempDir(), "kept.json"))

	if err := file.Update(t.Context(), func(value *kept) error {
		value.Count = 9

		return errRefused
	}); !errors.Is(err, errRefused) {
		t.Fatalf("a change that fails: %v", err)
	}

	if seen := count(t, file); seen != 0 {
		t.Fatalf("a change that failed left %d", seen)
	}
}

func TestAChangeOfNothingWritesNothing(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "kept.json")
	file := open(t, path)

	// Of a file that is not there, it makes none.
	if err := file.Update(t.Context(), func(*kept) error { return nil }); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a change of nothing made the file: %v", err)
	}

	set := func(value *kept) error {
		value.Count = 1

		return nil
	}
	if err := file.Update(t.Context(), set); err != nil {
		t.Fatal(err)
	}

	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	if err = file.Update(t.Context(), set); err != nil {
		t.Fatal(err)
	}

	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	// A write is a new file under the name.
	if !os.SameFile(before, after) {
		t.Fatal("a change of nothing wrote the file again")
	}
}

func TestTheValueSharesNothingWithWhatAChangePutInIt(t *testing.T) {
	t.Parallel()

	file := open(t, filepath.Join(t.TempDir(), "kept.json"))
	mine := []byte{1, 2, 3}

	if err := file.Update(t.Context(), func(value *kept) error {
		value.Bytes = mine

		return nil
	}); err != nil {
		t.Fatal(err)
	}

	mine[0] = 9

	if err := file.View(func(value *kept) error {
		if value.Bytes[0] != 1 {
			t.Errorf("the value follows the caller's slice: %v", value.Bytes)
		}

		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestChangesAtOnceAllLand(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "kept.json")
	file := open(t, path)

	const writers = 40

	var group sync.WaitGroup
	for range writers {
		group.Go(func() {
			if err := file.Update(t.Context(), func(value *kept) error {
				value.Count++

				return nil
			}); err != nil {
				t.Error(err)
			}
		})
	}

	group.Wait()

	if seen := count(t, file); seen != writers {
		t.Fatalf("%d changes left %d", writers, seen)
	}

	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	if seen := count(t, open(t, path)); seen != writers {
		t.Fatalf("%d changes left %d in the file", writers, seen)
	}
}

func TestAChangeWaitsItsTurnAsLongAsItsContext(t *testing.T) {
	t.Parallel()

	file := open(t, filepath.Join(t.TempDir(), "kept.json"))

	inside, leave := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)

	go func() {
		done <- file.Update(t.Context(), func(value *kept) error {
			close(inside)
			<-leave

			value.Count = 1

			return nil
		})
	}()

	<-inside

	// A reader is not kept waiting, and sees nothing of what is not written.
	if seen := count(t, file); seen != 0 {
		t.Fatalf("a reader saw %d of a change in progress", seen)
	}

	short, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()

	err := file.Update(short, func(*kept) error {
		t.Error("a change ran beside another")

		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("a change whose context ended while it waited: %v", err)
	}

	close(leave)

	if err = <-done; err != nil {
		t.Fatal(err)
	}

	if seen := count(t, file); seen != 1 {
		t.Fatalf("the change that was in progress left %d", seen)
	}
}

func TestAFileIsOneHoldersAtATime(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "kept.json")
	first := open(t, path)

	if _, err := durable.Open[kept](path); !errors.Is(err, durable.ErrHeld) {
		t.Fatalf("a second open: %v", err)
	}

	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	if err := first.Close(); !errors.Is(err, durable.ErrClosed) {
		t.Fatalf("closed twice: %v", err)
	}

	if err := first.View(func(*kept) error { return nil }); !errors.Is(err, durable.ErrClosed) {
		t.Fatalf("read after close: %v", err)
	}

	if err := first.Update(t.Context(), func(*kept) error { return nil }); !errors.Is(err, durable.ErrClosed) {
		t.Fatalf("changed after close: %v", err)
	}

	open(t, path)
}

func TestAFileThatHoldsSomethingElseIsRefusedAndLeft(t *testing.T) {
	t.Parallel()

	for name, content := range map[string]string{
		"not the encoding":     "SQLite format 3\x00",
		"a field it has not":   `{"count":1,"other":2}`,
		"something after it":   `{"count":1}{"count":2}`,
		"another type's value": `{"count":"one"}`,
		"nothing":              "",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "kept.json")
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}

			if _, err := durable.Open[kept](path); !errors.Is(err, durable.ErrUnreadable) {
				t.Fatalf("opened: %v", err)
			}

			left, err := os.ReadFile(path)
			if err != nil || string(left) != content {
				t.Fatalf("the file was not left as it was: %q, %v", left, err)
			}

			// Refused, it is not held either.
			if err = os.WriteFile(path, []byte(`{"count":5}`), 0o600); err != nil {
				t.Fatal(err)
			}

			if seen := count(t, open(t, path)); seen != 5 {
				t.Fatalf("read %d", seen)
			}
		})
	}
}

func TestAWriteThatFailsLeavesTheValue(t *testing.T) {
	t.Parallel()

	dir := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	file := open(t, filepath.Join(dir, "kept.json"))

	if err := os.RemoveAll(dir); err != nil {
		t.Skipf("the directory of an open lock cannot be removed here: %v", err)
	}

	if err := file.Update(t.Context(), func(value *kept) error {
		value.Count = 4

		return nil
	}); err == nil {
		t.Fatal("a change was written to a directory that is gone")
	}

	if seen := count(t, file); seen != 0 {
		t.Fatalf("a change that was not written left %d", seen)
	}
}
