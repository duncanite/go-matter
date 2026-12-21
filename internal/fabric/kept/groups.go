package kept

import (
	"bytes"
	"cmp"
	"context"
	"fmt"
	"slices"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/store"
)

// epochKeySize is the length of a group key set's epoch key.
const epochKeySize = 16

// UpsertGroupKeySet implements store.GroupKeys. A second or third epoch
// key that holds nothing is none, and its start with it.
func (s *Store) UpsertGroupKeySet(ctx context.Context, rec store.GroupKeySet) error {
	if len(rec.EpochKey0) != epochKeySize {
		return fmt.Errorf("%w: upsert group key set: a first epoch key of %d bytes", errRefused, len(rec.EpochKey0))
	}

	set := keySetIn(rec)

	for _, slot := range []struct {
		key   *[]byte
		start *uint64
	}{{&set.Key1, &set.Start1}, {&set.Key2, &set.Start2}} {
		switch len(*slot.key) {
		case 0:
			*slot.key, *slot.start = nil, 0
		case epochKeySize:
		default:
			return fmt.Errorf("%w: upsert group key set: an epoch key of %d bytes", errRefused, len(*slot.key))
		}
	}

	return s.update(ctx, func(kept *state) error {
		held, err := kept.of(rec.FabricIndex)
		if err != nil {
			return err
		}

		held.KeySets = put(held.KeySets, rec.GroupKeySetID, set)

		return nil
	})
}

// GetGroupKeySet implements store.GroupKeys.
func (s *Store) GetGroupKeySet(
	_ context.Context, index datatype.FabricIndex, keySetID uint16,
) (store.GroupKeySet, error) {
	var rec store.GroupKeySet

	err := s.view(func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			return store.ErrGroupKeySetNotFound
		}

		set, ok := held.KeySets[keySetID]
		if !ok {
			return store.ErrGroupKeySetNotFound
		}

		rec = set.out(uint8(index), keySetID)

		return nil
	})

	return rec, err
}

// ListGroupKeySets implements store.GroupKeys.
func (s *Store) ListGroupKeySets(_ context.Context, index datatype.FabricIndex) ([]store.GroupKeySet, error) {
	var recs []store.GroupKeySet

	err := s.view(func(kept *state) error {
		if held := kept.Fabrics[uint8(index)]; held != nil {
			for _, id := range sorted(held.KeySets) {
				recs = append(recs, held.KeySets[id].out(uint8(index), id))
			}
		}

		return nil
	})

	return recs, err
}

// held changes what a fabric owns, and nothing when the fabric is not
// held: a removal of what is not there is no error.
func (s *Store) held(ctx context.Context, index datatype.FabricIndex, change func(*fabric)) error {
	return s.update(ctx, func(kept *state) error {
		if held := kept.Fabrics[uint8(index)]; held != nil {
			change(held)
		}

		return nil
	})
}

// RemoveGroupKeySet implements store.GroupKeys.
func (s *Store) RemoveGroupKeySet(ctx context.Context, index datatype.FabricIndex, id uint16) error {
	return s.held(ctx, index, func(held *fabric) {
		held.KeyMap = slices.DeleteFunc(held.KeyMap, func(mapping keyMapping) bool { return mapping.KeySet == id })
		delete(held.KeySets, id)
	})
}

// SetGroupKeyMapping implements store.GroupKeys.
func (s *Store) SetGroupKeyMapping(ctx context.Context, given store.GroupKeyMapping) error {
	mapping := keyMapping{Group: uint16(given.GroupID), KeySet: given.GroupKeySetID}

	return s.update(ctx, func(kept *state) error {
		held, err := kept.of(given.FabricIndex)
		if err != nil {
			return err
		}

		at := slices.IndexFunc(held.KeyMap, func(other keyMapping) bool { return other.Group == mapping.Group })
		if at < 0 {
			held.KeyMap = append(held.KeyMap, mapping)
		} else {
			held.KeyMap[at] = mapping
		}

		return nil
	})
}

// RemoveGroupKeyMapping implements store.GroupKeys.
func (s *Store) RemoveGroupKeyMapping(ctx context.Context, index datatype.FabricIndex, id datatype.GroupID) error {
	return s.held(ctx, index, func(held *fabric) {
		held.KeyMap = slices.DeleteFunc(held.KeyMap, func(mapping keyMapping) bool {
			return mapping.Group == uint16(id)
		})
	})
}

// ReplaceGroupKeyMappings implements store.GroupKeys.
func (s *Store) ReplaceGroupKeyMappings(
	ctx context.Context, index datatype.FabricIndex, given []store.GroupKeyMapping,
) error {
	mappings := make([]keyMapping, 0, len(given))

	for position, mapping := range given {
		if slices.ContainsFunc(
			mappings,
			func(other keyMapping) bool { return other.Group == uint16(mapping.GroupID) },
		) {
			return fmt.Errorf(
				"%w: replace group key mappings: mapping %d: group %d twice",
				errRefused,
				position,
				mapping.GroupID,
			)
		}

		mappings = append(mappings, keyMapping{Group: uint16(mapping.GroupID), KeySet: mapping.GroupKeySetID})
	}

	return s.update(ctx, func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			if len(mappings) == 0 {
				return nil
			}

			return fmt.Errorf("%w: %d", errNoFabric, index)
		}

		held.KeyMap = mappings

		return nil
	})
}

// ListGroupKeyMappings implements store.GroupKeys.
func (s *Store) ListGroupKeyMappings(
	_ context.Context, index datatype.FabricIndex,
) ([]store.GroupKeyMapping, error) {
	var mappings []store.GroupKeyMapping

	err := s.view(func(kept *state) error {
		if held := kept.Fabrics[uint8(index)]; held != nil {
			for _, mapping := range held.KeyMap {
				mappings = append(mappings, store.GroupKeyMapping{
					FabricIndex: index, GroupID: datatype.GroupID(mapping.Group), GroupKeySetID: mapping.KeySet,
				})
			}
		}

		return nil
	})

	return mappings, err
}

// UpsertGroupTableEntry implements store.Groups.
func (s *Store) UpsertGroupTableEntry(ctx context.Context, entry store.GroupTableEntry) error {
	if len(entry.Endpoints) == 0 {
		return fmt.Errorf("%w: group %d of fabric %d has no endpoints", errRefused, entry.GroupID, entry.FabricIndex)
	}

	if err := text(entry.GroupName); err != nil {
		return err
	}

	endpoints := make([]uint16, 0, len(entry.Endpoints))
	for _, number := range entry.Endpoints {
		endpoints = append(endpoints, uint16(number))
	}

	return s.update(ctx, func(kept *state) error {
		held, err := kept.of(entry.FabricIndex)
		if err != nil {
			return err
		}

		held.Groups = put(held.Groups, uint16(entry.GroupID), group{Name: entry.GroupName, Endpoints: endpoints})

		return nil
	})
}

// RemoveGroupTableEntry implements store.Groups.
func (s *Store) RemoveGroupTableEntry(ctx context.Context, index datatype.FabricIndex, id datatype.GroupID) error {
	return s.held(ctx, index, func(held *fabric) { delete(held.Groups, uint16(id)) })
}

// ListGroupTable implements store.Groups.
func (s *Store) ListGroupTable(_ context.Context, index datatype.FabricIndex) ([]store.GroupTableEntry, error) {
	var entries []store.GroupTableEntry

	err := s.view(func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			return nil
		}

		for _, groupID := range sorted(held.Groups) {
			endpoints := make([]datatype.EndpointNumber, 0, len(held.Groups[groupID].Endpoints))
			for _, number := range held.Groups[groupID].Endpoints {
				endpoints = append(endpoints, datatype.EndpointNumber(number))
			}

			entries = append(entries, store.GroupTableEntry{
				FabricIndex: index, GroupID: datatype.GroupID(groupID),
				GroupName: held.Groups[groupID].Name, Endpoints: endpoints,
			})
		}

		return nil
	})

	return entries, err
}

// UpsertGroupcastGroup implements store.Groups.
func (s *Store) UpsertGroupcastGroup(ctx context.Context, given store.GroupcastGroup) error {
	return s.update(ctx, func(kept *state) error {
		held, err := kept.of(given.FabricIndex)
		if err != nil {
			return err
		}

		held.Groupcast = put(held.Groupcast, uint16(given.GroupID), groupcast{
			Policy: given.McastAddrPolicy, Auxiliary: given.HasAuxiliaryACL,
		})

		return nil
	})
}

// RemoveGroupcastGroup implements store.Groups.
func (s *Store) RemoveGroupcastGroup(ctx context.Context, index datatype.FabricIndex, id datatype.GroupID) error {
	return s.held(ctx, index, func(held *fabric) { delete(held.Groupcast, uint16(id)) })
}

// ListGroupcastGroups implements store.Groups.
func (s *Store) ListGroupcastGroups(_ context.Context, index datatype.FabricIndex) ([]store.GroupcastGroup, error) {
	var groups []store.GroupcastGroup

	err := s.view(func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			return nil
		}

		for _, id := range sorted(held.Groupcast) {
			groups = append(groups, store.GroupcastGroup{
				FabricIndex: index, GroupID: datatype.GroupID(id),
				McastAddrPolicy: held.Groupcast[id].Policy, HasAuxiliaryACL: held.Groupcast[id].Auxiliary,
			})
		}

		return nil
	})

	return groups, err
}

const (
	resumptionIDSize     = 16
	resumptionSecretSize = 32
	// A fabric keeps this many resumption records the node made as a
	// responder, and this many it made as an initiator.
	respondersPerFabric = 16
	initiatorsPerFabric = 1024
)

// UpsertResumption implements store.Resumption.
func (s *Store) UpsertResumption(ctx context.Context, rec store.ResumptionRecord) error {
	if len(rec.ResumptionID) != resumptionIDSize {
		return fmt.Errorf("%w: a resumption ID of %d bytes", errRefused, len(rec.ResumptionID))
	}

	if len(rec.SharedSecret) != resumptionSecretSize {
		return fmt.Errorf("%w: a resumption secret of %d bytes", errRefused, len(rec.SharedSecret))
	}

	return s.update(ctx, func(kept *state) error {
		held, err := kept.of(rec.FabricIndex)
		if err != nil {
			return err
		}

		for index, other := range kept.Fabrics {
			for peer, record := range other.Resumptions {
				mine := index == uint8(rec.FabricIndex) && peer == uint64(rec.PeerNodeID)
				if !mine && bytes.Equal(record.ID, rec.ResumptionID) {
					return fmt.Errorf("%w: upsert resumption: the resumption ID is another peer's", errRefused)
				}
			}
		}

		kept.Written++
		held.Resumptions = put(held.Resumptions, uint64(rec.PeerNodeID), resumptionIn(rec, kept.Written))
		held.evict(rec.Initiator)

		return nil
	})
}

// evict drops the records of a role beyond what a fabric keeps of it,
// the one written longest ago first.
func (f *fabric) evict(initiator bool) {
	limit := respondersPerFabric
	if initiator {
		limit = initiatorsPerFabric
	}

	var peers []uint64

	for peer, record := range f.Resumptions {
		if record.Initiator == initiator {
			peers = append(peers, peer)
		}
	}

	if len(peers) <= limit {
		return
	}

	slices.SortFunc(peers, func(one, other uint64) int {
		return cmp.Compare(f.Resumptions[one].Written, f.Resumptions[other].Written)
	})

	for _, peer := range peers[:len(peers)-limit] {
		delete(f.Resumptions, peer)
	}
}

// GetResumptionByID implements store.Resumption.
func (s *Store) GetResumptionByID(_ context.Context, resumptionID []byte) (store.ResumptionRecord, error) {
	if len(resumptionID) != resumptionIDSize {
		return store.ResumptionRecord{}, fmt.Errorf("%w: a resumption ID of %d bytes", errRefused, len(resumptionID))
	}

	var rec store.ResumptionRecord

	err := s.view(func(kept *state) error {
		for index, held := range kept.Fabrics {
			for peer, record := range held.Resumptions {
				if bytes.Equal(record.ID, resumptionID) {
					rec = record.out(index, peer)

					return nil
				}
			}
		}

		return store.ErrResumptionNotFound
	})

	return rec, err
}

// GetResumptionByPeer implements store.Resumption.
func (s *Store) GetResumptionByPeer(
	_ context.Context, index datatype.FabricIndex, peer datatype.NodeID,
) (store.ResumptionRecord, error) {
	var rec store.ResumptionRecord

	err := s.view(func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			return store.ErrResumptionNotFound
		}

		record, ok := held.Resumptions[uint64(peer)]
		if !ok {
			return store.ErrResumptionNotFound
		}

		rec = record.out(uint8(index), uint64(peer))

		return nil
	})

	return rec, err
}

// RemoveResumption implements store.Resumption.
func (s *Store) RemoveResumption(ctx context.Context, index datatype.FabricIndex, peer datatype.NodeID) error {
	return s.held(ctx, index, func(held *fabric) { delete(held.Resumptions, uint64(peer)) })
}

// RemoveResumptionsByFabric implements store.Resumption.
func (s *Store) RemoveResumptionsByFabric(ctx context.Context, index datatype.FabricIndex) error {
	return s.held(ctx, index, func(held *fabric) { held.Resumptions = nil })
}
