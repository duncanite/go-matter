package kept

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/store"
)

// SaveServerSubscription implements store.ServerSubscriptions.
func (s *Store) SaveServerSubscription(
	ctx context.Context, id uint32, index datatype.FabricIndex, _ datatype.NodeID, payload []byte,
) error {
	return s.update(ctx, func(kept *state) error {
		kept.Subscribed++
		kept.Subscriptions = put(kept.Subscriptions, id, subscription{
			Fabric: uint8(index), Payload: bytes.Clone(payload), Saved: kept.Subscribed,
		})

		return nil
	})
}

// DeleteServerSubscription implements store.ServerSubscriptions.
func (s *Store) DeleteServerSubscription(ctx context.Context, id uint32) error {
	return s.update(ctx, func(kept *state) error {
		delete(kept.Subscriptions, id)

		return nil
	})
}

// DeleteServerSubscriptionsByFabric implements store.ServerSubscriptions.
func (s *Store) DeleteServerSubscriptionsByFabric(ctx context.Context, index datatype.FabricIndex) error {
	return s.update(ctx, func(kept *state) error {
		for id, saved := range kept.Subscriptions {
			if saved.Fabric == uint8(index) {
				delete(kept.Subscriptions, id)
			}
		}

		return nil
	})
}

// LoadServerSubscriptions implements store.ServerSubscriptions.
func (s *Store) LoadServerSubscriptions(context.Context) ([][]byte, error) {
	var payloads [][]byte

	err := s.view(func(kept *state) error {
		saved := make([]subscription, 0, len(kept.Subscriptions))
		for _, one := range kept.Subscriptions {
			saved = append(saved, one)
		}

		slices.SortFunc(saved, func(one, other subscription) int { return cmp.Compare(one.Saved, other.Saved) })

		for _, one := range saved {
			payloads = append(payloads, bytes.Clone(one.Payload))
		}

		return nil
	})

	return payloads, err
}

// ClearServerSubscriptions implements store.ServerSubscriptions.
func (s *Store) ClearServerSubscriptions(ctx context.Context) error {
	return s.update(ctx, func(kept *state) error {
		kept.Subscriptions = nil

		return nil
	})
}

// errNoKey is the error of a setting asked by no key.
var errNoKey = fmt.Errorf("%w: no setting key", errRefused)

// named is the names of keys, each text and given once.
func named(keys ...store.SettingKey) ([]string, error) {
	names := make([]string, 0, len(keys))

	for _, key := range keys {
		if key == nil {
			return nil, errNoKey
		}

		if err := text(key.Name()); err != nil {
			return nil, err
		}

		names = append(names, key.Name())
	}

	return names, nil
}

// GetSetting implements store.Settings. Nothing is sealed here: a secret
// setting is kept as any other, in a file that is its owner's alone.
func (s *Store) GetSetting(_ context.Context, key store.SettingKey) (string, bool, error) {
	names, err := named(key)
	if err != nil {
		return "", false, err
	}

	var (
		value string
		found bool
	)

	err = s.view(func(kept *state) error {
		held, ok := kept.Settings[names[0]]
		value, found = string(held), ok

		return nil
	})

	return value, found, err
}

// SetSetting implements store.Settings.
func (s *Store) SetSetting(ctx context.Context, key store.SettingKey, value string) error {
	return s.SetSettings(ctx, map[store.SettingKey]string{key: value})
}

// SetSettings implements store.Settings.
func (s *Store) SetSettings(ctx context.Context, values map[store.SettingKey]string) error {
	if len(values) == 0 {
		return nil
	}

	written := make(map[string][]byte, len(values))

	for key, value := range values {
		names, err := named(key)
		if err != nil {
			return err
		}

		if _, twice := written[names[0]]; twice {
			return fmt.Errorf("kept: set settings: %w: %q is given as both kinds", store.ErrSettingKind, names[0])
		}

		written[names[0]] = []byte(value)
	}

	return s.update(ctx, func(kept *state) error {
		for name, value := range written {
			kept.Settings = put(kept.Settings, name, value)
		}

		return nil
	})
}

// CreateSetting implements store.Settings.
func (s *Store) CreateSetting(ctx context.Context, key store.SettingKey, value string) (string, bool, error) {
	names, err := named(key)
	if err != nil {
		return "", false, err
	}

	stored, created := value, false

	err = s.update(ctx, func(kept *state) error {
		if held, ok := kept.Settings[names[0]]; ok {
			stored, created = string(held), false

			return nil
		}

		kept.Settings = put(kept.Settings, names[0], []byte(value))
		created = true

		return nil
	})
	if err != nil {
		return "", false, err
	}

	return stored, created, nil
}

// DeleteSettings implements store.Settings.
func (s *Store) DeleteSettings(ctx context.Context, keys ...store.SettingKey) error {
	names, err := named(keys...)
	if err != nil || len(names) == 0 {
		return err
	}

	return s.update(ctx, func(kept *state) error {
		for _, name := range names {
			delete(kept.Settings, name)
		}

		return nil
	})
}

// DeleteSettingsWithPrefix implements store.Settings.
func (s *Store) DeleteSettingsWithPrefix(ctx context.Context, prefix string) error {
	if !strings.HasSuffix(prefix, ".") {
		return fmt.Errorf("%w: delete settings with prefix %q: a prefix ends in a dot", errRefused, prefix)
	}

	return s.update(ctx, func(kept *state) error {
		for name := range kept.Settings {
			if strings.HasPrefix(name, prefix) {
				delete(kept.Settings, name)
			}
		}

		return nil
	})
}

// highestCounter is the most a counter holds.
const highestCounter = 1 << 62

// GetMetadataCounter implements store.Settings. The next fabric's index
// is 1 before any fabric.
func (s *Store) GetMetadataCounter(_ context.Context, key string) (uint64, bool, error) {
	var (
		value uint64
		found bool
	)

	err := s.view(func(kept *state) error {
		value, found = kept.Counters[key]
		if !found && key == nextFabric {
			value, found = 1, true
		}

		return nil
	})

	return value, found, err
}

// SetMetadataCounter implements store.Settings.
func (s *Store) SetMetadataCounter(ctx context.Context, key string, value uint64) error {
	if value > highestCounter {
		return fmt.Errorf("%w: counter %q: %d is more than a counter holds", errRefused, key, value)
	}

	if err := text(key); err != nil {
		return err
	}

	return s.update(ctx, func(kept *state) error {
		kept.Counters = put(kept.Counters, key, value)

		return nil
	})
}

// ListDefaultOTAProviders implements store.OTA.
func (s *Store) ListDefaultOTAProviders(context.Context) ([]store.OTAProviderLocation, error) {
	var locations []store.OTAProviderLocation

	err := s.view(func(kept *state) error {
		for _, index := range sorted(kept.Fabrics) {
			for _, one := range kept.Fabrics[index].Providers {
				locations = append(locations, store.OTAProviderLocation{
					FabricIndex:    datatype.FabricIndex(index),
					ProviderNodeID: datatype.NodeID(one.Node), Endpoint: datatype.EndpointNumber(one.Endpoint),
				})
			}
		}

		return nil
	})

	return locations, err
}

// owned replaces something a fabric owns: nothing, for a fabric that is
// not held, is no error.
func (s *Store) owned(ctx context.Context, index datatype.FabricIndex, none bool, replace func(*fabric)) error {
	return s.update(ctx, func(kept *state) error {
		held := kept.Fabrics[uint8(index)]
		if held == nil {
			if none {
				return nil
			}

			return fmt.Errorf("%w: %d", errNoFabric, index)
		}

		replace(held)

		return nil
	})
}

// ReplaceDefaultOTAProviders implements store.OTA.
func (s *Store) ReplaceDefaultOTAProviders(
	ctx context.Context, index datatype.FabricIndex, entries []store.OTAProviderLocation,
) error {
	var providers []provider
	for _, entry := range entries {
		providers = append(providers, provider{Node: uint64(entry.ProviderNodeID), Endpoint: uint16(entry.Endpoint)})
	}

	return s.owned(ctx, index, len(entries) == 0, func(held *fabric) { held.Providers = providers })
}

// LoadOTARequestorState implements store.OTA.
func (s *Store) LoadOTARequestorState(context.Context) ([]byte, bool, error) {
	var (
		saved []byte
		found bool
	)

	err := s.view(func(kept *state) error {
		if kept.Requestor != nil {
			saved, found = append([]byte{}, *kept.Requestor...), true
		}

		return nil
	})

	return saved, found, err
}

// SaveOTARequestorState implements store.OTA.
func (s *Store) SaveOTARequestorState(ctx context.Context, saved []byte) error {
	saved = append([]byte{}, saved...)

	return s.update(ctx, func(kept *state) error {
		kept.Requestor = &saved

		return nil
	})
}

// ListICDRegistrations implements store.ICD.
func (s *Store) ListICDRegistrations(context.Context) ([]store.ICDRegistration, error) {
	var registrations []store.ICDRegistration

	err := s.view(func(kept *state) error {
		for _, index := range sorted(kept.Fabrics) {
			for _, one := range kept.Fabrics[index].Clients {
				registrations = append(registrations, store.ICDRegistration{
					FabricIndex:   datatype.FabricIndex(index),
					CheckInNodeID: datatype.NodeID(one.Node), MonitoredSubject: one.Subject,
					Key: bytes.Clone(one.Key), ClientType: one.Type,
				})
			}
		}

		return nil
	})

	return registrations, err
}

// ReplaceICDRegistrations implements store.ICD.
func (s *Store) ReplaceICDRegistrations(
	ctx context.Context, index datatype.FabricIndex, registrations []store.ICDRegistration,
) error {
	var clients []client
	for _, one := range registrations {
		clients = append(clients, client{
			Node: uint64(one.CheckInNodeID), Subject: one.MonitoredSubject,
			Key: bytes.Clone(one.Key), Type: one.ClientType,
		})
	}

	return s.owned(ctx, index, len(registrations) == 0, func(held *fabric) { held.Clients = clients })
}

// icdCounter is the counter the check-in counter is kept as.
const icdCounter = "icd_management.counter"

// LoadICDCounter implements store.ICD.
func (s *Store) LoadICDCounter(ctx context.Context) (uint32, bool, error) {
	value, found, err := s.GetMetadataCounter(ctx, icdCounter)

	return uint32(value), found, err // #nosec G115 -- SaveICDCounter keeps a uint32
}

// SaveICDCounter implements store.ICD.
func (s *Store) SaveICDCounter(ctx context.Context, counter uint32) error {
	return s.SetMetadataCounter(ctx, icdCounter, uint64(counter))
}

// LoadThermostatPresets implements store.ThermostatPresets.
//
//revive:disable-next-line:function-result-limit // the library's method, as it declares it
func (s *Store) LoadThermostatPresets(
	_ context.Context, key string,
) (presets, active []byte, found bool, err error) {
	err = s.view(func(kept *state) error {
		var saved preset

		saved, found = kept.Presets[key]
		presets, active = bytes.Clone(saved.Presets), bytes.Clone(saved.Active)

		return nil
	})

	return presets, active, found, err
}

// SaveThermostatPresets implements store.ThermostatPresets. Presets that
// are nil are kept as empty, a handle that is nil as none.
func (s *Store) SaveThermostatPresets(ctx context.Context, key string, presets, active []byte) error {
	if err := text(key); err != nil {
		return err
	}

	saved := preset{Presets: append([]byte{}, presets...), Active: bytes.Clone(active)}

	return s.update(ctx, func(kept *state) error {
		kept.Presets = put(kept.Presets, key, saved)

		return nil
	})
}

// LoadDoorLockAuth implements store.DoorLocks.
func (s *Store) LoadDoorLockAuth(_ context.Context, key string) (store.DoorLockAuth, bool, error) {
	var (
		auth  store.DoorLockAuth
		saved bool
	)

	err := s.view(func(kept *state) error {
		held, ok := kept.Locks[key]
		if ok {
			auth, saved = held.out(), true
		}

		return nil
	})

	return auth, saved, err
}

// SaveDoorLockAuth implements store.DoorLocks. The records are kept in
// the order a load gives them, by index.
func (s *Store) SaveDoorLockAuth(ctx context.Context, key string, auth store.DoorLockAuth) error {
	if err := text(key); err != nil {
		return err
	}

	saved := lockIn(auth)

	for _, user := range saved.Users {
		if err := text(user.Name); err != nil {
			return err
		}
	}

	if err := saved.ordered(); err != nil {
		return err
	}

	return s.update(ctx, func(kept *state) error {
		kept.Locks = put(kept.Locks, key, saved)

		return nil
	})
}

// ordered sorts a lock's records by index and refuses an index given
// twice.
func (l *lock) ordered() error {
	return errors.Join(
		inOrder("user", l.Users, func(one, other lockUser) int { return cmp.Compare(one.Index, other.Index) }),
		inOrder("credential", l.Credentials, func(one, other lockCredential) int {
			return cmp.Or(cmp.Compare(one.Type, other.Type), cmp.Compare(one.Index, other.Index))
		}),
		inOrder("week day schedule", l.WeekDays, func(one, other lockWeekDay) int {
			return cmp.Or(cmp.Compare(one.User, other.User), cmp.Compare(one.Index, other.Index))
		}),
		inOrder("year day schedule", l.YearDays, func(one, other lockYearDay) int {
			return cmp.Or(cmp.Compare(one.User, other.User), cmp.Compare(one.Index, other.Index))
		}),
		inOrder("holiday schedule", l.Holidays, func(one, other lockHoliday) int {
			return cmp.Compare(one.Index, other.Index)
		}),
	)
}

func inOrder[R any](what string, records []R, compare func(R, R) int) error {
	slices.SortStableFunc(records, compare)

	for at := 1; at < len(records); at++ {
		if compare(records[at-1], records[at]) == 0 {
			return fmt.Errorf("%w: save door lock: a %s is given twice: %+v", errRefused, what, records[at])
		}
	}

	return nil
}
