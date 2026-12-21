package kept

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/store"
)

const (
	// lastFabric is the highest index a fabric takes.
	lastFabric = 254
	// nextFabric is the counter the next fabric's index comes from, read
	// through the counters as any other.
	nextFabric = "next_fabric_index"
)

// errNoFabric is the refusal of what names a fabric that is not held.
var errNoFabric = fmt.Errorf("%w: no such fabric", errRefused)

// of is a fabric that is held, for something of its own to be written.
func (kept *state) of(index datatype.FabricIndex) (*fabric, error) {
	held, ok := kept.Fabrics[uint8(index)]
	if !ok {
		return nil, fmt.Errorf("%w: %d", errNoFabric, index)
	}

	return held, nil
}

// row is a fabric that is held, for its own row to be read or changed.
func (kept *state) row(index datatype.FabricIndex) (*fabric, error) {
	held, ok := kept.Fabrics[uint8(index)]
	if !ok {
		return nil, store.ErrFabricNotFound
	}

	return held, nil
}

// counter is the index the next fabric is tried at.
func (kept *state) counter() uint8 {
	next := kept.Counters[nextFabric]
	if next < 1 || next > lastFabric {
		return 1
	}

	return uint8(next)
}

func after(index uint8) uint8 {
	if index >= lastFabric {
		return 1
	}

	return index + 1
}

// AddFabric implements store.Fabrics.
func (s *Store) AddFabric(ctx context.Context, rec store.FabricRecord) (datatype.FabricIndex, error) {
	if rec.Pending != store.FabricCommitted && rec.Pending != store.FabricPendingAdd {
		return 0, fmt.Errorf("%w: add fabric: a fabric is not added as %v", errRefused, rec.Pending)
	}

	if err := text(rec.Label); err != nil {
		return 0, err
	}

	index := uint8(rec.FabricIndex)

	err := s.update(ctx, func(kept *state) error { return kept.add(rec, &index) })
	if err != nil {
		return 0, err
	}

	return datatype.FabricIndex(index), nil
}

// add holds a fabric at the index given, or at the next one free when
// none is given, which it then says.
func (kept *state) add(rec store.FabricRecord, index *uint8) error {
	drawn := *index == 0
	if drawn {
		if len(kept.Fabrics) >= lastFabric {
			return store.ErrFabricExhausted
		}

		*index = kept.free(kept.counter())
	}

	if *index < 1 || *index > lastFabric {
		return fmt.Errorf("%w: add fabric: index %d is outside [1, %d]", errRefused, *index, lastFabric)
	}

	if kept.Fabrics[*index] != nil {
		return fmt.Errorf("%w: add fabric: index %d is taken", errRefused, *index)
	}

	for other, held := range kept.Fabrics {
		if held.ID == uint64(rec.FabricID) && bytes.Equal(held.RootKey, rec.RootPublicKey) {
			return fmt.Errorf(
				"%w: add fabric: fabric %#x under this root is index %d", errRefused, rec.FabricID, other,
			)
		}
	}

	kept.Fabrics = put(kept.Fabrics, *index, fabricIn(rec))

	// The counter moves past an index it gave, and stays where it is
	// when every index is taken.
	if drawn && len(kept.Fabrics) < lastFabric {
		kept.Counters = put(kept.Counters, nextFabric, uint64(kept.free(after(kept.counter()))))
	}

	return nil
}

// free is the first index no fabric has, from one on and around: there
// is one.
func (kept *state) free(from uint8) uint8 {
	for kept.Fabrics[from] != nil {
		from = after(from)
	}

	return from
}

// GetFabric implements store.Fabrics.
func (s *Store) GetFabric(_ context.Context, index datatype.FabricIndex) (store.FabricRecord, error) {
	var rec store.FabricRecord

	err := s.view(func(kept *state) error {
		held, err := kept.row(index)
		if err != nil {
			return err
		}

		rec = held.out(uint8(index))

		return nil
	})

	return rec, err
}

// ListFabrics implements store.Fabrics.
func (s *Store) ListFabrics(context.Context) ([]store.FabricRecord, error) {
	var recs []store.FabricRecord

	err := s.view(func(kept *state) error {
		for _, index := range sorted(kept.Fabrics) {
			recs = append(recs, kept.Fabrics[index].out(index))
		}

		return nil
	})

	return recs, err
}

// change changes a fabric's row.
func (s *Store) change(ctx context.Context, index datatype.FabricIndex, change func(*fabric)) error {
	return s.update(ctx, func(kept *state) error {
		held, err := kept.row(index)
		if err != nil {
			return err
		}

		change(held)

		return nil
	})
}

// UpdateFabricLabel implements store.Fabrics.
func (s *Store) UpdateFabricLabel(ctx context.Context, index datatype.FabricIndex, label string) error {
	if err := text(label); err != nil {
		return err
	}

	return s.change(ctx, index, func(held *fabric) { held.Label = label })
}

// UpdateFabricNodeID implements store.Fabrics.
func (s *Store) UpdateFabricNodeID(ctx context.Context, index datatype.FabricIndex, node datatype.NodeID) error {
	return s.change(ctx, index, func(held *fabric) { held.Node = uint64(node) })
}

// UpdateFabricVendorVerification implements store.Fabrics.
func (s *Store) UpdateFabricVendorVerification(
	ctx context.Context, index datatype.FabricIndex, update store.FabricVendorUpdate,
) error {
	return s.change(ctx, index, func(held *fabric) {
		if update.VendorID != nil {
			held.Vendor = uint16(*update.VendorID)
		}

		if update.SetVIDData {
			held.Statement, held.VVSC = noneIfEmpty(update.Statement), noneIfEmpty(update.VVSC)
		}
	})
}

// noneIfEmpty is a copy, and nil for what holds nothing.
func noneIfEmpty(given []byte) []byte {
	if len(given) == 0 {
		return nil
	}

	return bytes.Clone(given)
}

// UpdateFabricCredentials implements store.Fabrics.
func (s *Store) UpdateFabricCredentials(
	ctx context.Context, index datatype.FabricIndex, given store.FabricCredentials,
) error {
	if len(given.NOC) == 0 {
		return fmt.Errorf("%w: update fabric credentials: a NOC is required", errRefused)
	}

	return s.update(ctx, func(kept *state) error {
		held, err := kept.row(index)
		if err != nil {
			return err
		}

		if held.Identity == nil {
			return store.ErrIdentityNotFound
		}

		if store.FabricPending(held.Pending) == store.FabricCommitted {
			held.Prior = &prior{
				Node: held.Node, Vendor: held.Vendor, Statement: held.Statement, VVSC: held.VVSC,
				NOC: held.Identity.NOC, ICAC: held.Identity.ICAC, Key: held.Identity.Key,
			}
			held.Pending = uint8(store.FabricPendingUpdate)
		}

		held.Node = uint64(given.NodeID)
		held.Identity.NOC = bytes.Clone(given.NOC)
		held.Identity.ICAC = bytes.Clone(given.ICAC)
		held.Identity.Key = bytes.Clone(given.PrivateKey)

		return nil
	})
}

// CommitFabric implements store.Fabrics.
func (s *Store) CommitFabric(ctx context.Context, index datatype.FabricIndex) error {
	return s.change(ctx, index, func(held *fabric) {
		held.Pending, held.Prior = uint8(store.FabricCommitted), nil
	})
}

// RollbackFabric implements store.Fabrics.
func (s *Store) RollbackFabric(ctx context.Context, index datatype.FabricIndex) (store.FabricPending, error) {
	found := store.FabricCommitted

	err := s.update(ctx, func(kept *state) error {
		held, err := kept.row(index)
		if err != nil {
			return err
		}

		found = store.FabricPending(held.Pending)
		if found == store.FabricCommitted {
			return nil
		}

		kept.LastOwed++
		kept.Owed = append(kept.Owed, owed{
			ID: kept.LastOwed, Kind: held.Pending, Index: uint8(index),
			Fabric: held.ID, Node: held.Node, RootKey: held.RootKey, Compressed: held.Compressed,
			Vendor: held.Vendor, Label: held.Label,
		})

		if found == store.FabricPendingAdd {
			delete(kept.Fabrics, uint8(index))

			return nil
		}

		// Made under the identity the rollback drops.
		held.Resumptions = nil

		if before := held.Prior; before != nil {
			held.Node, held.Vendor = before.Node, before.Vendor
			held.Statement, held.VVSC = before.Statement, before.VVSC

			if held.Identity != nil {
				held.Identity.NOC, held.Identity.ICAC, held.Identity.Key = before.NOC, before.ICAC, before.Key
			}
		}

		held.Pending, held.Prior = uint8(store.FabricCommitted), nil

		return nil
	})
	if err != nil {
		return store.FabricCommitted, err
	}

	return found, nil
}

// OwedFabricEvents implements store.Fabrics.
func (s *Store) OwedFabricEvents(context.Context) ([]store.OwedFabricEvent, error) {
	var events []store.OwedFabricEvent

	err := s.view(func(kept *state) error {
		for i := range kept.Owed {
			events = append(events, kept.Owed[i].out())
		}

		return nil
	})

	return events, err
}

// AckOwedFabricEvent implements store.Fabrics.
func (s *Store) AckOwedFabricEvent(ctx context.Context, id uint64) error {
	return s.update(ctx, func(kept *state) error {
		kept.Owed = slices.DeleteFunc(kept.Owed, func(event owed) bool { return event.ID == id })

		return nil
	})
}

// RemoveFabric implements store.Fabrics. What a fabric owns is kept in
// it, and goes with it.
func (s *Store) RemoveFabric(ctx context.Context, index datatype.FabricIndex) error {
	return s.update(ctx, func(kept *state) error {
		if _, err := kept.row(index); err != nil {
			return err
		}

		delete(kept.Fabrics, uint8(index))

		return nil
	})
}

// ipkSize is the length of an identity protection key.
const ipkSize = 16

// UpsertIdentity implements store.Identity.
func (s *Store) UpsertIdentity(ctx context.Context, rec store.IdentityRecord) error {
	if len(rec.IPK) != ipkSize {
		return fmt.Errorf("%w: upsert identity: an IPK of %d bytes, not %d", errRefused, len(rec.IPK), ipkSize)
	}

	return s.update(ctx, func(kept *state) error {
		held, err := kept.of(rec.FabricIndex)
		if err != nil {
			return err
		}

		held.Identity = &identity{
			NOC: bytes.Clone(rec.NOC), ICAC: bytes.Clone(rec.ICAC),
			Key: bytes.Clone(rec.PrivateKey), IPK: bytes.Clone(rec.IPK),
		}

		return nil
	})
}

// GetIdentity implements store.Identity.
func (s *Store) GetIdentity(_ context.Context, index datatype.FabricIndex) (store.IdentityRecord, error) {
	var rec store.IdentityRecord

	err := s.view(func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil || held.Identity == nil {
			return store.ErrIdentityNotFound
		}

		rec = held.Identity.out(uint8(index))

		return nil
	})

	return rec, err
}

// ListACL implements store.ACL.
func (s *Store) ListACL(_ context.Context, index datatype.FabricIndex) ([]store.ACLEntry, error) {
	var entries []store.ACLEntry

	err := s.view(func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			return nil
		}

		for position := range held.ACL {
			entries = append(entries, held.ACL[position].out(uint8(index), position))
		}

		return nil
	})

	return entries, err
}

// ReplaceACL implements store.ACL.
func (s *Store) ReplaceACL(ctx context.Context, index datatype.FabricIndex, entries []store.ACLEntry) error {
	for position, entry := range entries {
		if !entry.Privilege.IsValid() {
			return fmt.Errorf("%w: replace acl: entry %d: privilege %d", errRefused, position, entry.Privilege)
		}

		if !entry.AuthMode.IsEntry() {
			return fmt.Errorf("%w: replace acl: entry %d: auth mode %d", errRefused, position, entry.AuthMode)
		}
	}

	return s.update(ctx, func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			if len(entries) == 0 {
				return nil
			}

			return fmt.Errorf("%w: %d", errNoFabric, index)
		}

		held.ACL = nil

		for _, entry := range entries {
			kept.NextACL++
			held.ACL = append(held.ACL, accessIn(entry, kept.NextACL))
		}

		return nil
	})
}
