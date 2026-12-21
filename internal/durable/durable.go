// Package durable keeps one value in one file.
//
// The value is whole in memory and whole in the file: a change is made to
// a copy, written beside the file and renamed over it, and only then is it
// what a reader sees. A reader never waits, and never sees a change that
// is not in the file. One change is made at a time, and the next waits
// for its turn as long as its context lets it.
//
// It is for state that is small and changes now and then: a value is
// encoded whole at every change. Encoded as JSON, read back strictly: a
// file that holds anything but the value, a field the value does not
// have, is refused and left as it is.
package durable

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync/atomic"

	"go.farcloser.world/filesystem"
	"go.farcloser.world/filesystem/flock"
	"go.farcloser.world/xos"
)

var (
	// ErrHeld is the error of opening a file another has open: a process,
	// or this one a second time.
	ErrHeld = errors.New("durable: the file is held by another")
	// ErrClosed is the error of asking a file that was closed.
	ErrClosed = errors.New("durable: closed")
	// ErrUnreadable is the error of a file that does not hold the value.
	ErrUnreadable = errors.New("durable: the file does not hold the value")
)

// errFollowed is the error of a file that holds more than the value.
var errFollowed = errors.New("decoding: something follows the value")

// private is the mode of the file: its owner's alone.
const private os.FileMode = 0o600

// File is a value of type T kept in a file. T is a type encoding/json
// writes and reads back to the same value.
type File[T any] struct {
	path string
	lock *flock.Lock
	// turn is the writer's: one change at a time, and Close after the
	// last.
	turn chan struct{}
	held atomic.Pointer[version[T]]
	shut atomic.Bool
}

// version is a value and the bytes of it the file holds, or would hold
// before the first change of a file that was not there.
type version[T any] struct {
	value   *T
	encoded []byte
}

// Open opens the file at path, which holds T's zero value while it does
// not exist: the first change creates it. The file is the caller's alone
// until Close, by a lock on a file beside it, path with ".lock" added: a
// second Open of it is ErrHeld, from any process.
func Open[T any](path string) (*File[T], error) {
	lock, err := locked(path + ".lock")
	if errors.Is(err, flock.ErrLockWouldBlock) {
		return nil, fmt.Errorf("%w: %s", ErrHeld, path)
	}

	if err != nil {
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}

	read, err := load[T](path)
	if err != nil {
		_ = lock.Unlock()

		return nil, err
	}

	file := &File[T]{path: path, lock: lock, turn: make(chan struct{}, 1)}
	file.held.Store(read)

	return file, nil
}

// locked takes the lock file at path, made when it is not there. It is
// never removed: a lock file that goes stops excluding who holds it.
func locked(path string) (*flock.Lock, error) {
	made, err := xos.OpenFile(path, os.O_RDWR|os.O_CREATE, private)
	if err != nil {
		return nil, fmt.Errorf("making the lock file: %w", err)
	}

	if err = made.Close(); err != nil {
		return nil, fmt.Errorf("making the lock file: %w", err)
	}

	lock, err := flock.TryExclusive(path)
	if err != nil {
		return nil, fmt.Errorf("taking the lock: %w", err)
	}

	return lock, nil
}

// load is what the file at path holds.
func load[T any](path string) (*version[T], error) {
	encoded, err := xos.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		// Its zero value, as it would be written: a change that leaves it
		// so writes nothing.
		zero, failed := json.Marshal(new(T))
		if failed != nil {
			return nil, fmt.Errorf("encoding: %w", failed)
		}

		return &version[T]{value: new(T), encoded: zero}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	value, err := decode[T](encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: %s: %w", ErrUnreadable, path, err)
	}

	return &version[T]{value: value, encoded: encoded}, nil
}

// decode reads a value and nothing else: no field the value does not
// have, and nothing after it.
func decode[T any](encoded []byte) (*T, error) {
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	decoder.DisallowUnknownFields()

	value := new(T)
	if err := decoder.Decode(value); err != nil {
		return nil, fmt.Errorf("decoding: %w", err)
	}

	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errFollowed
	}

	return value, nil
}

// View calls read with the value as the file holds it. It does not wait
// for a change in progress: it is given the value before it.
//
// The value is every reader's: read must not change it, and must copy
// what it keeps of it.
func (f *File[T]) View(read func(*T) error) error {
	if f.shut.Load() {
		return ErrClosed
	}

	return read(f.held.Load().value)
}

// Update calls change with a copy of the value and, when it returns nil,
// makes the copy the value: written to the file whole, flushed, and only
// then given to readers. It returns once that is done. An error of change
// is returned as it is and nothing changes. An error of the write leaves
// readers the value as it was; the file holds it too, but when what
// failed is the flush of the directory after the rename: the file then
// holds the change, which the next change replaces.
//
// One Update runs at a time. Another waits for its turn until ctx ends,
// which is then its error. A change that leaves the value as it was
// writes nothing.
//
// What change puts in the value stays the caller's: the value keeps a
// copy.
func (f *File[T]) Update(ctx context.Context, change func(*T) error) error {
	if err := f.take(ctx); err != nil {
		return err
	}

	defer f.give()

	current := f.held.Load()

	next, err := current.copied()
	if err != nil {
		return err
	}

	if err = change(next); err != nil {
		return err
	}

	encoded, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encoding: %w", err)
	}

	if bytes.Equal(encoded, current.encoded) {
		return nil
	}

	// What readers are given is read back from what is written: it shares
	// nothing with what change was handed or put in.
	written, err := decode[T](encoded)
	if err != nil {
		return fmt.Errorf("encoding: the value does not read back: %w", err)
	}

	if err = filesystem.WriteFile(f.path, encoded, private); err != nil {
		return fmt.Errorf("writing %s: %w", f.path, err)
	}

	f.held.Store(&version[T]{value: written, encoded: encoded})

	return nil
}

// copied is a copy of the value that shares nothing with it.
func (v *version[T]) copied() (*T, error) {
	return decode[T](v.encoded)
}

// take waits for the writer's turn. A context that has ended is given
// none, free or not.
func (f *File[T]) take(ctx context.Context) error {
	if ctx.Err() != nil {
		return fmt.Errorf("waiting to change %s: %w", f.path, context.Cause(ctx))
	}

	select {
	case f.turn <- struct{}{}:
	case <-ctx.Done():
		return fmt.Errorf("waiting to change %s: %w", f.path, context.Cause(ctx))
	}

	if f.shut.Load() {
		f.give()

		return ErrClosed
	}

	return nil
}

func (f *File[T]) give() { <-f.turn }

// Close waits for a change in progress and gives the file up: another may
// open it. Every call after it is ErrClosed, a second Close too.
func (f *File[T]) Close() error {
	f.turn <- struct{}{}
	defer f.give()

	if f.shut.Swap(true) {
		return ErrClosed
	}

	if err := f.lock.Unlock(); err != nil {
		return fmt.Errorf("unlocking %s: %w", f.path, err)
	}

	return nil
}
