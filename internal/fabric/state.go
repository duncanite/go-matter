package fabric

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"math"
	"net/url"
	"os"
	"strconv"

	"go.farcloser.world/filesystem/flock"
	"go.farcloser.world/xos"
	"modernc.org/sqlite"
)

// What holds a bridge's state is its owner's alone: it holds the keys
// the bridge is known by.
const statePermissions = 0o600

// ErrStateHeld is a bridge's state that is open already, in this process
// or in another.
var ErrStateHeld = errors.New("the bridge's state is held already")

// OpenState opens the database a bridge keeps its state in, made when it
// is not there, for its caller to close. It is open once at a time: to
// a second opening, of this process or of another, it is ErrStateHeld.
//
// A reader and a writer do not wait for each other. A writer waits for
// another as long as the context of its call lets it: no time of the
// database's own ends the wait.
func OpenState(path string) (*sql.DB, error) {
	for _, made := range []string{path, path + ".lock"} {
		file, err := xos.OpenFile(made, os.O_RDWR|os.O_CREATE, statePermissions)
		if err != nil {
			return nil, fmt.Errorf("making %s: %w", made, err)
		}

		if err = file.Close(); err != nil {
			return nil, fmt.Errorf("making %s: %w", made, err)
		}
	}

	held, err := flock.TryExclusive(path + ".lock")
	if errors.Is(err, flock.ErrLockWouldBlock) {
		return nil, fmt.Errorf("%w: %s", ErrStateHeld, path)
	}

	if err != nil {
		return nil, fmt.Errorf("holding %s: %w", path, err)
	}

	// The settings are the driver's own keys, which it checks and gives
	// every connection of the pool. A transaction takes its turn to write
	// when it begins: one that began reading is refused the turn at once,
	// whatever the wait.
	source := url.URL{
		Scheme:   "file",
		OmitHost: true,
		Path:     path,
		RawQuery: url.Values{
			"_foreign_keys": {"1"},
			"_journal_mode": {"WAL"},
			"_busy_timeout": {strconv.Itoa(math.MaxInt32)},
			"_txlock":       {"immediate"},
		}.Encode(),
	}

	connector, err := sqlite.NewConnector(source.String())
	if err != nil {
		return nil, errors.Join(fmt.Errorf("opening %s: %w", path, err), held.Unlock())
	}

	return sql.OpenDB(stateConnector{Connector: connector, held: held}), nil
}

// stateConnector lets the state go to another process when its database
// is closed.
type stateConnector struct {
	driver.Connector

	held *flock.Lock
}

// Close is called by the database when it is closed.
func (c stateConnector) Close() error {
	if err := c.held.Unlock(); err != nil {
		return fmt.Errorf("letting the bridge's state go: %w", err)
	}

	return nil
}
