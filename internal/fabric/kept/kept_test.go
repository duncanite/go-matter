package kept_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"thingfabric.dev/go-fabric/endpoint"
	"thingfabric.dev/go-fabric/endpoint/endpointtest"
	"thingfabric.dev/go-fabric/store"
	"thingfabric.dev/go-fabric/store/storetest"

	"github.com/duncanite/go-matter/internal/fabric/kept"
)

func open(t *testing.T) *kept.Store {
	t.Helper()

	opened, err := kept.Open(filepath.Join(t.TempDir(), "kept.json"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = opened.Close() })

	return opened
}

// The library's own tests of what its credential store owes.
func TestCredentialsKeepTheLibrarysContract(t *testing.T) {
	t.Parallel()

	storetest.Run(t, func(t *testing.T) store.Port {
		t.Helper()

		return open(t)
	})
}

// The library's own tests of what its endpoint store owes.
func TestEndpointsKeepTheLibrarysContract(t *testing.T) {
	t.Parallel()

	// A range filled one write at a time rewrites a file that grows with
	// every one: the full range is the next test's, filled at once.
	endpointtest.RunStore(t, func(t *testing.T) endpoint.Store {
		t.Helper()

		return open(t).Endpoints()
	}, "exhausted")
}

func TestARangeThatIsFullGivesNoNumber(t *testing.T) {
	t.Parallel()

	var full strings.Builder

	full.WriteString(`{"endpoints":{`)

	for number := endpoint.FirstBridgedEndpoint; number <= endpoint.LastBridgedEndpoint; number++ {
		if number > endpoint.FirstBridgedEndpoint {
			full.WriteByte(',')
		}

		fmt.Fprintf(&full, `"source %d":{"number":%d,"type":256}`, number, number)
	}

	full.WriteString(`}}`)

	path := filepath.Join(t.TempDir(), "kept.json")
	if err := os.WriteFile(path, []byte(full.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	opened, err := kept.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = opened.Close() })

	endpoints := opened.Endpoints()

	_, err = endpoints.UpsertEndpointAssigning(t.Context(), endpoint.Record{Key: endpoint.StringKey("one more")})
	if !errors.Is(err, endpoint.ErrEndpointsExhausted) {
		t.Fatalf("one more than the range holds: %v", err)
	}

	// A source that has a number keeps it, and one that leaves frees its own.
	known := endpoint.StringKey("source 7")

	held, err := endpoints.UpsertEndpointAssigning(t.Context(), endpoint.Record{Key: known})
	if err != nil || held != 7 {
		t.Fatalf("a known source: %d, %v", held, err)
	}

	if err = endpoints.RemoveEndpoint(t.Context(), known); err != nil {
		t.Fatal(err)
	}

	number, err := endpoints.UpsertEndpointAssigning(t.Context(), endpoint.Record{Key: endpoint.StringKey("one more")})
	if err != nil || number != 7 {
		t.Fatalf("the one number that is free: %d, %v", number, err)
	}
}

func TestWhatIsKeptIsThereWhenTheFileIsOpenedAgain(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "kept.json")

	first, err := kept.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	ctx := t.Context()
	label := store.Setting("a.label")

	index, err := first.AddFabric(ctx, store.FabricRecord{
		FabricID: 7, NodeID: 9, RootPublicKey: []byte{4, 1, 2}, Label: "home", CompressedID: [8]byte{1, 2, 3},
	})
	if err != nil {
		t.Fatal(err)
	}

	identity := store.IdentityRecord{
		FabricIndex: index, NOC: []byte{1}, PrivateKey: []byte{2}, IPK: make([]byte, 16),
	}

	err = errors.Join(
		first.UpsertIdentity(ctx, identity),
		first.SetSetting(ctx, label, "not text: \xff\xfe"),
		first.SetMetadataCounter(ctx, "a.counter", 41),
	)
	if err != nil {
		t.Fatal(err)
	}

	number, err := first.Endpoints().UpsertEndpointAssigning(ctx, endpoint.Record{
		Key: endpoint.StringKey("lamp"), Scope: "home", DeviceType: 0x100,
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err = kept.Open(path); err == nil {
		t.Fatal("a file that is open was opened again")
	}

	if err = first.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := kept.Open(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { _ = again.Close() })

	fabric, err := again.GetFabric(ctx, index)
	if err != nil || fabric.FabricID != 7 || fabric.NodeID != 9 || fabric.Label != "home" ||
		fabric.CompressedID != [8]byte{1, 2, 3} || string(fabric.RootPublicKey) != "\x04\x01\x02" {
		t.Fatalf("the fabric: %+v, %v", fabric, err)
	}

	held, err := again.GetIdentity(ctx, index)
	if err != nil || string(held.NOC) != "\x01" || string(held.PrivateKey) != "\x02" || len(held.IPK) != 16 {
		t.Fatalf("the identity: %+v, %v", held, err)
	}

	// A setting's value is bytes, whatever they are.
	value, found, err := again.GetSetting(ctx, label)
	if err != nil || !found || value != "not text: \xff\xfe" {
		t.Fatalf("the setting: %q, %v, %v", value, found, err)
	}

	counted, found, err := again.GetMetadataCounter(ctx, "a.counter")
	if err != nil || !found || counted != 41 {
		t.Fatalf("the counter: %d, %v, %v", counted, found, err)
	}

	lamp, err := again.Endpoints().GetEndpoint(ctx, endpoint.StringKey("lamp"))
	if err != nil || lamp.EndpointID != number || lamp.Scope != "home" || lamp.DeviceType != 0x100 {
		t.Fatalf("the endpoint: %+v, %v", lamp, err)
	}

	// The counter is kept too: a number given up is not the next source's.
	if err = again.Endpoints().RemoveEndpoint(ctx, endpoint.StringKey("lamp")); err != nil {
		t.Fatal(err)
	}

	next, err := again.Endpoints().UpsertEndpointAssigning(ctx, endpoint.Record{Key: endpoint.StringKey("plug")})
	if err != nil || next != number+1 {
		t.Fatalf("the next source's number after %d: %d, %v", number, next, err)
	}

	// A name that is not text is refused, and not kept as other text.
	if err = again.UpdateFabricLabel(ctx, index, "\xff"); err == nil {
		t.Fatal("a label that is not text was kept")
	}
}
