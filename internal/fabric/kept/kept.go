// Package kept is what a node of the library keeps between two runs, in
// one file of this module's own: the library's two stores, its
// credentials and its endpoints' numbers, over package durable.
//
// It is the library's contract and nothing more: what each method owes is
// said where the library declares it, and the library's own tests of that
// contract are run against this package. What is kept, and how a file is
// read, written and held, is package durable's.
package kept

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"

	"thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/store"

	"github.com/duncanite/go-matter/internal/durable"
)

// Store is a node's credentials, as the library's store.Port.
type Store struct {
	file *durable.File[state]
}

var (
	_ store.Port     = (*Store)(nil)
	_ endpoint.Store = Endpoints{}
)

// errNotText is the error of a name, a label or a key that is not UTF-8:
// kept as text it would come back as other text.
var errNotText = errors.New("kept: not UTF-8 text")

// errRefused is the error of what the library's contract has refused: a
// record that cannot be, or one that names what another holds.
var errRefused = errors.New("kept: refused")

// Open opens the file at path, made by the first thing kept. It is this
// store's alone until Close.
func Open(path string) (*Store, error) {
	file, err := durable.Open[state](path)
	if err != nil {
		return nil, fmt.Errorf("kept: %w", err)
	}

	return &Store{file: file}, nil
}

// Close gives the file up, after a write in progress.
func (s *Store) Close() error {
	if err := s.file.Close(); err != nil {
		return fmt.Errorf("kept: %w", err)
	}

	return nil
}

// Endpoints is the numbers of the node's endpoints, kept in the same file.
func (s *Store) Endpoints() Endpoints { return Endpoints{file: s.file} }

// Erase leaves nothing of the credentials. The endpoints' numbers are
// erased through their own store, and the last owed event's ID stays: an
// ID is never given twice.
func (s *Store) Erase(ctx context.Context) error {
	return s.update(ctx, func(kept *state) error {
		*kept = state{
			LastOwed:  kept.LastOwed,
			Endpoints: kept.Endpoints, NextEndpoint: kept.NextEndpoint,
		}

		return nil
	})
}

func (s *Store) view(read func(*state) error) error {
	return view(s.file, read)
}

func (s *Store) update(ctx context.Context, change func(*state) error) error {
	return update(ctx, s.file, change)
}

func view(file *durable.File[state], read func(*state) error) error {
	if err := file.View(read); err != nil {
		return fmt.Errorf("kept: %w", err)
	}

	return nil
}

func update(ctx context.Context, file *durable.File[state], change func(*state) error) error {
	if err := file.Update(ctx, change); err != nil {
		return fmt.Errorf("kept: %w", err)
	}

	return nil
}

// text refuses what is not UTF-8.
func text(values ...string) error {
	for _, value := range values {
		if !utf8.ValidString(value) {
			return fmt.Errorf("%w: %q", errNotText, value)
		}
	}

	return nil
}

// sorted is a map's keys in order.
func sorted[K interface {
	~uint8 | ~uint16 | ~uint32 | ~uint64 | ~string
}, V any](held map[K]V,
) []K {
	return slices.Sorted(maps.Keys(held))
}

// put is a map with a value in it, made when it was nil.
func put[K comparable, V any](held map[K]V, key K, value V) map[K]V {
	if held == nil {
		held = map[K]V{}
	}

	held[key] = value

	return held
}
