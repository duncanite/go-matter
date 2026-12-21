package kept

import (
	"context"
	"fmt"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/endpoint"

	"github.com/duncanite/go-matter/internal/durable"
)

// Endpoints is the numbers of a node's endpoints, as the library's
// endpoint.Store: a source keeps the number it was first given.
type Endpoints struct {
	file *durable.File[state]
}

func (n numbered) out(key endpoint.SourceKey) endpoint.Record {
	return endpoint.Record{
		Key: key, Scope: n.Scope,
		EndpointID: datatype.EndpointNumber(n.Number), DeviceType: datatype.DeviceTypeID(n.Type),
	}
}

// GetEndpoint implements endpoint.Store.
func (e Endpoints) GetEndpoint(_ context.Context, key endpoint.SourceKey) (endpoint.Record, error) {
	var rec endpoint.Record

	err := view(e.file, func(kept *state) error {
		held, ok := kept.Endpoints[key.String()]
		if !ok {
			return endpoint.ErrNotFound
		}

		rec = held.out(key)

		return nil
	})

	return rec, err
}

// UpsertEndpointAssigning implements endpoint.Store.
func (e Endpoints) UpsertEndpointAssigning(
	ctx context.Context, rec endpoint.Record,
) (datatype.EndpointNumber, error) {
	name := rec.Key.String()
	if err := text(name, rec.Scope); err != nil {
		return 0, err
	}

	number := rec.EndpointID

	err := update(ctx, e.file, func(kept *state) error {
		if held, known := kept.Endpoints[name]; known {
			number = datatype.EndpointNumber(held.Number)
		} else if err := kept.assign(&number); err != nil {
			return err
		}

		kept.Endpoints = put(kept.Endpoints, name, numbered{
			Scope: rec.Scope, Number: uint16(number), Type: uint32(rec.DeviceType),
		})

		return nil
	})
	if err != nil {
		return 0, err
	}

	return number, nil
}

// assign gives a new source its number: the one asked for when it is
// free, and the next one when none is asked for. The counter only moves
// forward, so that a number a source gave up is not another's until every
// number was given once.
func (kept *state) assign(number *datatype.EndpointNumber) error {
	taken := make(map[datatype.EndpointNumber]string, len(kept.Endpoints))

	var highest datatype.EndpointNumber

	for name, held := range kept.Endpoints {
		taken[datatype.EndpointNumber(held.Number)] = name
		highest = max(highest, datatype.EndpointNumber(held.Number))
	}

	next := max(datatype.EndpointNumber(kept.NextEndpoint), endpoint.FirstBridgedEndpoint)

	if *number != 0 {
		if *number > endpoint.LastBridgedEndpoint {
			return fmt.Errorf("%w: endpoint %d is outside [1, %d]", errRefused, *number, endpoint.LastBridgedEndpoint)
		}

		if holder, held := taken[*number]; held {
			return fmt.Errorf("%w: endpoint %d is held by %q", errRefused, *number, holder)
		}

		kept.NextEndpoint = uint16(max(next, *number+1))

		return nil
	}

	free := func(low, high datatype.EndpointNumber) (datatype.EndpointNumber, error) {
		for candidate := uint32(low); candidate <= uint32(high); candidate++ {
			if _, held := taken[datatype.EndpointNumber(candidate)]; !held { // #nosec G115 -- at most high
				return datatype.EndpointNumber(candidate), nil // #nosec G115 -- at most high
			}
		}

		return 0, nil
	}

	drawn, err := endpoint.AllocateNumber(next, highest, free)
	if err != nil {
		return err //nolint:wrapcheck // the library's own error, which its callers tell by
	}

	*number, kept.NextEndpoint = drawn, uint16(drawn+1)

	return nil
}

// ListEndpoints implements endpoint.Store.
func (e Endpoints) ListEndpoints(_ context.Context, scope string) ([]endpoint.Record, error) {
	var recs []endpoint.Record

	err := view(e.file, func(kept *state) error {
		byNumber := make(map[uint16]string, len(kept.Endpoints))

		for name, held := range kept.Endpoints {
			if scope == "" || held.Scope == scope {
				byNumber[held.Number] = name
			}
		}

		for _, number := range sorted(byNumber) {
			name := byNumber[number]
			recs = append(recs, kept.Endpoints[name].out(endpoint.StringKey(name)))
		}

		return nil
	})

	return recs, err
}

// RemoveEndpoint implements endpoint.Store.
func (e Endpoints) RemoveEndpoint(ctx context.Context, key endpoint.SourceKey) error {
	return update(ctx, e.file, func(kept *state) error {
		delete(kept.Endpoints, key.String())

		return nil
	})
}

// EraseEndpoints implements endpoint.Store.
func (e Endpoints) EraseEndpoints(ctx context.Context) error {
	return update(ctx, e.file, func(kept *state) error {
		kept.Endpoints, kept.NextEndpoint = nil, 0

		return nil
	})
}
