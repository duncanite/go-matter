package kept

import (
	"bytes"
	"slices"

	"thingfabric.dev/go-fabric/datatype"
	"thingfabric.dev/go-fabric/secure/sessionparams"
	"thingfabric.dev/go-fabric/store"
)

// state is everything a node keeps, as the file holds it. Its types are
// this package's own, field by field: the library's records are turned
// into them and back, so that a record the library changes fails to
// build here and never changes what a file on a disk means.
//
// A byte slice is kept as it was given, nil or empty; text is kept as
// text, and checked to be text before it is, since the encoding would
// otherwise rewrite what is not.
type state struct {
	// Fabrics holds each fabric with everything it owns: a fabric that
	// goes takes it all by going.
	Fabrics map[uint8]*fabric `json:"fabrics,omitempty"`
	// NextACL is the ID the next access entry takes: one is never given
	// twice.
	NextACL int64 `json:"nextAcl,omitempty"`
	// Written counts the resumption records written, each one's place in
	// the order they are evicted in.
	Written       uint64                  `json:"written,omitempty"`
	Subscriptions map[uint32]subscription `json:"subscriptions,omitempty"`
	Subscribed    uint64                  `json:"subscribed,omitempty"`
	Settings      map[string][]byte       `json:"settings,omitempty"`
	Counters      map[string]uint64       `json:"counters,omitempty"`
	Requestor     *[]byte                 `json:"requestor,omitempty"`
	Presets       map[string]preset       `json:"presets,omitempty"`
	Locks         map[string]lock         `json:"locks,omitempty"`
	Owed          []owed                  `json:"owed,omitempty"`
	// LastOwed is the last owed event's ID, which outlives an erase.
	LastOwed  uint64              `json:"lastOwed,omitempty"`
	Endpoints map[string]numbered `json:"endpoints,omitempty"`
	// NextEndpoint is the number the next endpoint takes, none before
	// the first.
	NextEndpoint uint16 `json:"nextEndpoint,omitempty"`
}

type fabric struct {
	ID         uint64 `json:"id"`
	Node       uint64 `json:"node"`
	RootKey    []byte `json:"rootKey"`
	RootCert   []byte `json:"rootCert"`
	Vendor     uint16 `json:"vendor"`
	Label      string `json:"label,omitempty"`
	Compressed []byte `json:"compressed"`
	Pending    uint8  `json:"pending,omitempty"`
	Statement  []byte `json:"statement"`
	VVSC       []byte `json:"vvsc"`

	Identity *identity `json:"identity,omitempty"`
	// Prior is what an update of the fabric's credentials replaced, kept
	// while the update can still be undone.
	Prior       *prior                `json:"prior,omitempty"`
	ACL         []access              `json:"acl,omitempty"`
	KeySets     map[uint16]keySet     `json:"keySets,omitempty"`
	KeyMap      []keyMapping          `json:"keyMap,omitempty"`
	Groups      map[uint16]group      `json:"groups,omitempty"`
	Groupcast   map[uint16]groupcast  `json:"groupcast,omitempty"`
	Resumptions map[uint64]resumption `json:"resumptions,omitempty"`
	Providers   []provider            `json:"providers,omitempty"`
	Clients     []client              `json:"clients,omitempty"`
}

type identity struct {
	NOC  []byte `json:"noc"`
	ICAC []byte `json:"icac"`
	Key  []byte `json:"key"`
	IPK  []byte `json:"ipk"`
}

type prior struct {
	Node      uint64 `json:"node"`
	Vendor    uint16 `json:"vendor"`
	Statement []byte `json:"statement"`
	VVSC      []byte `json:"vvsc"`
	NOC       []byte `json:"noc"`
	ICAC      []byte `json:"icac"`
	Key       []byte `json:"key"`
}

type access struct {
	ID        int64    `json:"id"`
	Privilege uint8    `json:"privilege"`
	AuthMode  uint8    `json:"authMode"`
	Subjects  []uint64 `json:"subjects"`
	Targets   []target `json:"targets"`
}

type target struct {
	Cluster    *uint32 `json:"cluster,omitempty"`
	Endpoint   *uint16 `json:"endpoint,omitempty"`
	DeviceType *uint32 `json:"deviceType,omitempty"`
}

type keySet struct {
	Policy uint8  `json:"policy"`
	Key0   []byte `json:"key0"`
	Start0 uint64 `json:"start0"`
	Key1   []byte `json:"key1"`
	Start1 uint64 `json:"start1"`
	Key2   []byte `json:"key2"`
	Start2 uint64 `json:"start2"`
}

type keyMapping struct {
	Group  uint16 `json:"group"`
	KeySet uint16 `json:"keySet"`
}

type group struct {
	Name      string   `json:"name,omitempty"`
	Endpoints []uint16 `json:"endpoints"`
}

type groupcast struct {
	Policy    uint8 `json:"policy"`
	Auxiliary bool  `json:"auxiliary,omitempty"`
}

type resumption struct {
	ID        []byte   `json:"id"`
	Secret    []byte   `json:"secret"`
	Tags      []uint32 `json:"tags"`
	Session   session  `json:"session"`
	Initiator bool     `json:"initiator,omitempty"`
	// Written is the record's place in the order records were written.
	Written uint64 `json:"written"`
}

type session struct {
	Idle            uint32 `json:"idle"`
	Active          uint32 `json:"active"`
	Threshold       uint16 `json:"threshold"`
	DataModel       uint16 `json:"dataModel"`
	Interaction     uint16 `json:"interaction"`
	Specification   uint32 `json:"specification"`
	PathsPerInvoke  uint16 `json:"pathsPerInvoke"`
	Transports      uint16 `json:"transports"`
	TCPMessageBytes uint32 `json:"tcpMessageBytes"`
}

type provider struct {
	Node     uint64 `json:"node"`
	Endpoint uint16 `json:"endpoint"`
}

type client struct {
	Node    uint64 `json:"node"`
	Subject uint64 `json:"subject"`
	Key     []byte `json:"key"`
	Type    uint8  `json:"type"`
}

type subscription struct {
	Fabric  uint8  `json:"fabric"`
	Payload []byte `json:"payload"`
	// Saved is the subscription's place in the order they were saved.
	Saved uint64 `json:"saved"`
}

type preset struct {
	Presets []byte `json:"presets"`
	Active  []byte `json:"active"`
}

type owed struct {
	ID         uint64 `json:"id"`
	Kind       uint8  `json:"kind"`
	Index      uint8  `json:"index"`
	Fabric     uint64 `json:"fabric"`
	Node       uint64 `json:"node"`
	RootKey    []byte `json:"rootKey"`
	Compressed []byte `json:"compressed"`
	Vendor     uint16 `json:"vendor"`
	Label      string `json:"label,omitempty"`
}

type numbered struct {
	Scope  string `json:"scope,omitempty"`
	Number uint16 `json:"number"`
	Type   uint32 `json:"type"`
}

type lock struct {
	Users       []lockUser       `json:"users"`
	Credentials []lockCredential `json:"credentials"`
	WeekDays    []lockWeekDay    `json:"weekDays"`
	YearDays    []lockYearDay    `json:"yearDays"`
	Holidays    []lockHoliday    `json:"holidays"`
}

type lockUser struct {
	Index          uint16    `json:"index"`
	Name           string    `json:"name,omitempty"`
	UniqueID       *uint32   `json:"uniqueId,omitempty"`
	Status         uint8     `json:"status"`
	Type           uint8     `json:"type"`
	Rule           uint8     `json:"rule"`
	Credentials    []lockRef `json:"credentials"`
	Creator        uint8     `json:"creator"`
	Modifier       uint8     `json:"modifier"`
	CreatedMatter  bool      `json:"createdMatter,omitempty"`
	ModifiedMatter bool      `json:"modifiedMatter,omitempty"`
	Expires        *int64    `json:"expires,omitempty"`
}

type lockRef struct {
	Type  uint8  `json:"type"`
	Index uint16 `json:"index"`
}

type lockCredential struct {
	Type           uint8  `json:"type"`
	Index          uint16 `json:"index"`
	Data           []byte `json:"data"`
	Creator        uint8  `json:"creator"`
	Modifier       uint8  `json:"modifier"`
	CreatedMatter  bool   `json:"createdMatter,omitempty"`
	ModifiedMatter bool   `json:"modifiedMatter,omitempty"`
}

type lockWeekDay struct {
	Index       uint8  `json:"index"`
	User        uint16 `json:"user"`
	Days        uint8  `json:"days"`
	StartHour   uint8  `json:"startHour"`
	StartMinute uint8  `json:"startMinute"`
	EndHour     uint8  `json:"endHour"`
	EndMinute   uint8  `json:"endMinute"`
}

type lockYearDay struct {
	Index uint8  `json:"index"`
	User  uint16 `json:"user"`
	Start uint32 `json:"start"`
	End   uint32 `json:"end"`
}

type lockHoliday struct {
	Index uint8  `json:"index"`
	Start uint32 `json:"start"`
	End   uint32 `json:"end"`
	Mode  uint8  `json:"mode"`
}

// fabricIn is the row of a record, with nothing the fabric owns.
func fabricIn(rec store.FabricRecord) *fabric {
	return &fabric{
		ID: uint64(rec.FabricID), Node: uint64(rec.NodeID),
		RootKey: bytes.Clone(rec.RootPublicKey), RootCert: bytes.Clone(rec.RootCert),
		Vendor: uint16(rec.VendorID), Label: rec.Label,
		Compressed: bytes.Clone(rec.CompressedID[:]), Pending: uint8(rec.Pending),
		Statement: noneIfEmpty(rec.VIDVerificationStatement), VVSC: noneIfEmpty(rec.VVSC),
	}
}

func (f *fabric) out(index uint8) store.FabricRecord {
	rec := store.FabricRecord{
		FabricIndex: datatype.FabricIndex(index),
		FabricID:    datatype.FabricID(f.ID), NodeID: datatype.NodeID(f.Node),
		RootPublicKey: bytes.Clone(f.RootKey), RootCert: bytes.Clone(f.RootCert),
		VendorID: datatype.VendorID(f.Vendor), Label: f.Label,
		Pending:                  store.FabricPending(f.Pending),
		VIDVerificationStatement: bytes.Clone(f.Statement), VVSC: bytes.Clone(f.VVSC),
	}
	copy(rec.CompressedID[:], f.Compressed)

	return rec
}

func (o *owed) out() store.OwedFabricEvent {
	event := store.OwedFabricEvent{
		ID: o.ID, Kind: store.FabricPending(o.Kind),
		Fabric: store.FabricRecord{
			FabricIndex: datatype.FabricIndex(o.Index),
			FabricID:    datatype.FabricID(o.Fabric), NodeID: datatype.NodeID(o.Node),
			RootPublicKey: bytes.Clone(o.RootKey),
			VendorID:      datatype.VendorID(o.Vendor), Label: o.Label,
		},
	}
	copy(event.Fabric.CompressedID[:], o.Compressed)

	return event
}

func (i *identity) out(index uint8) store.IdentityRecord {
	return store.IdentityRecord{
		FabricIndex: datatype.FabricIndex(index),
		NOC:         bytes.Clone(i.NOC), ICAC: bytes.Clone(i.ICAC),
		PrivateKey: bytes.Clone(i.Key), IPK: bytes.Clone(i.IPK),
	}
}

func accessIn(entry store.ACLEntry, id int64) access {
	kept := access{
		ID: id, Privilege: uint8(entry.Privilege), AuthMode: uint8(entry.AuthMode),
		Subjects: slices.Clone(entry.Subjects),
	}

	if entry.Targets != nil {
		kept.Targets = make([]target, 0, len(entry.Targets))
	}

	for _, aimed := range entry.Targets {
		kept.Targets = append(kept.Targets, target{
			Cluster:    as[uint32](aimed.Cluster),
			Endpoint:   as[uint16](aimed.Endpoint),
			DeviceType: as[uint32](aimed.DeviceType),
		})
	}

	return kept
}

func (a *access) out(index uint8, position int) store.ACLEntry {
	entry := store.ACLEntry{
		ID: a.ID, FabricIndex: datatype.FabricIndex(index),
		Privilege: datatype.Privilege(a.Privilege), AuthMode: datatype.AuthMode(a.AuthMode),
		Subjects: slices.Clone(a.Subjects),
		Position: uint16(position), // #nosec G115 -- a list's place, far below 65536
	}

	if a.Targets != nil {
		entry.Targets = make([]store.ACLTarget, 0, len(a.Targets))
	}

	for _, aimed := range a.Targets {
		entry.Targets = append(entry.Targets, store.ACLTarget{
			Cluster:    as[datatype.ClusterID](aimed.Cluster),
			Endpoint:   as[datatype.EndpointNumber](aimed.Endpoint),
			DeviceType: as[datatype.DeviceTypeID](aimed.DeviceType),
		})
	}

	return entry
}

// number is what the library's identifiers are made of.
type number interface {
	~uint8 | ~uint16 | ~uint32 | ~uint64 | ~int64
}

// as is a pointer to a copy of a number as another type of its size, or
// nil.
func as[To, From number](from *From) *To {
	if from == nil {
		return nil
	}

	to := To(*from)

	return &to
}

func keySetIn(rec store.GroupKeySet) keySet {
	return keySet{
		Policy: uint8(rec.SecurityPolicy),
		Key0:   bytes.Clone(rec.EpochKey0), Start0: rec.EpochStart0,
		Key1: bytes.Clone(rec.EpochKey1), Start1: rec.EpochStart1,
		Key2: bytes.Clone(rec.EpochKey2), Start2: rec.EpochStart2,
	}
}

func (k keySet) out(index uint8, id uint16) store.GroupKeySet {
	return store.GroupKeySet{
		FabricIndex: datatype.FabricIndex(index), GroupKeySetID: id,
		SecurityPolicy: store.SecurityPolicy(k.Policy),
		EpochKey0:      bytes.Clone(k.Key0), EpochStart0: k.Start0,
		EpochKey1: bytes.Clone(k.Key1), EpochStart1: k.Start1,
		EpochKey2: bytes.Clone(k.Key2), EpochStart2: k.Start2,
	}
}

func resumptionIn(rec store.ResumptionRecord, written uint64) resumption {
	tags := slices.Clone(rec.CASEAuthTags)
	if tags == nil {
		tags = []uint32{}
	}

	given := rec.SessionParameters

	return resumption{
		ID: bytes.Clone(rec.ResumptionID), Secret: bytes.Clone(rec.SharedSecret), Tags: tags,
		Session: session{
			Idle: given.SessionIdleInterval, Active: given.SessionActiveInterval,
			Threshold: given.SessionActiveThreshold, DataModel: given.DataModelRevision,
			Interaction: given.InteractionModelRevision, Specification: given.SpecificationVersion,
			PathsPerInvoke: given.MaxPathsPerInvoke, Transports: given.SupportedTransports,
			TCPMessageBytes: given.MaxTCPMessageSize,
		},
		Initiator: rec.Initiator, Written: written,
	}
}

func (r resumption) out(index uint8, peer uint64) store.ResumptionRecord {
	tags := slices.Clone(r.Tags)
	if tags == nil {
		tags = []uint32{}
	}

	return store.ResumptionRecord{
		FabricIndex: datatype.FabricIndex(index), PeerNodeID: datatype.NodeID(peer),
		ResumptionID: bytes.Clone(r.ID), SharedSecret: bytes.Clone(r.Secret), CASEAuthTags: tags,
		SessionParameters: sessionparams.Parameters{
			SessionIdleInterval: r.Session.Idle, SessionActiveInterval: r.Session.Active,
			SessionActiveThreshold: r.Session.Threshold, DataModelRevision: r.Session.DataModel,
			InteractionModelRevision: r.Session.Interaction, SpecificationVersion: r.Session.Specification,
			MaxPathsPerInvoke: r.Session.PathsPerInvoke, SupportedTransports: r.Session.Transports,
			MaxTCPMessageSize: r.Session.TCPMessageBytes,
		},
		Initiator: r.Initiator,
	}
}

func lockIn(auth store.DoorLockAuth) lock {
	kept := lock{
		Users:       make([]lockUser, 0, len(auth.Users)),
		Credentials: make([]lockCredential, 0, len(auth.Credentials)),
		WeekDays:    make([]lockWeekDay, 0, len(auth.WeekDaySchedules)),
		YearDays:    make([]lockYearDay, 0, len(auth.YearDaySchedules)),
		Holidays:    make([]lockHoliday, 0, len(auth.HolidaySchedules)),
	}

	for _, user := range auth.Users {
		refs := make([]lockRef, 0, len(user.Credentials))
		for _, ref := range user.Credentials {
			refs = append(refs, lockRef{Type: ref.Type, Index: ref.Index})
		}

		kept.Users = append(kept.Users, lockUser{
			Index: user.UserIndex, Name: user.UserName, UniqueID: as[uint32](user.UserUniqueID),
			Status: user.UserStatus, Type: user.UserType, Rule: user.CredentialRule, Credentials: refs,
			Creator: uint8(user.CreatorFabricIndex), Modifier: uint8(user.LastModifiedFabricIndex),
			CreatedMatter: user.CreatedThroughMatter, ModifiedMatter: user.ModifiedThroughMatter,
			Expires: as[int64](user.ExpiringUserExpiresAt),
		})
	}

	for _, credential := range auth.Credentials {
		kept.Credentials = append(kept.Credentials, lockCredential{
			Type: credential.Type, Index: credential.Index, Data: bytes.Clone(credential.Data),
			Creator:       uint8(credential.CreatorFabricIndex),
			Modifier:      uint8(credential.LastModifiedFabricIndex),
			CreatedMatter: credential.CreatedThroughMatter, ModifiedMatter: credential.ModifiedThroughMatter,
		})
	}

	for _, day := range auth.WeekDaySchedules {
		kept.WeekDays = append(kept.WeekDays, lockWeekDay{
			Index: day.WeekDayIndex, User: day.UserIndex, Days: day.DaysMask,
			StartHour: day.StartHour, StartMinute: day.StartMinute,
			EndHour: day.EndHour, EndMinute: day.EndMinute,
		})
	}

	for _, day := range auth.YearDaySchedules {
		kept.YearDays = append(kept.YearDays, lockYearDay{
			Index: day.YearDayIndex, User: day.UserIndex, Start: day.LocalStartTime, End: day.LocalEndTime,
		})
	}

	for _, day := range auth.HolidaySchedules {
		kept.Holidays = append(kept.Holidays, lockHoliday{
			Index: day.HolidayIndex, Start: day.LocalStartTime, End: day.LocalEndTime, Mode: day.OperatingMode,
		})
	}

	return kept
}

func (l *lock) out() store.DoorLockAuth {
	var auth store.DoorLockAuth

	for _, user := range l.Users {
		refs := make([]store.DoorLockCredentialRef, 0, len(user.Credentials))
		for _, ref := range user.Credentials {
			refs = append(refs, store.DoorLockCredentialRef{Type: ref.Type, Index: ref.Index})
		}

		auth.Users = append(auth.Users, store.DoorLockUser{
			UserIndex: user.Index, UserName: user.Name, UserUniqueID: as[uint32](user.UniqueID),
			UserStatus: user.Status, UserType: user.Type, CredentialRule: user.Rule, Credentials: refs,
			CreatorFabricIndex:      datatype.FabricIndex(user.Creator),
			LastModifiedFabricIndex: datatype.FabricIndex(user.Modifier),
			CreatedThroughMatter:    user.CreatedMatter, ModifiedThroughMatter: user.ModifiedMatter,
			ExpiringUserExpiresAt: as[int64](user.Expires),
		})
	}

	for _, credential := range l.Credentials {
		auth.Credentials = append(auth.Credentials, store.DoorLockCredential{
			Type: credential.Type, Index: credential.Index, Data: bytes.Clone(credential.Data),
			CreatorFabricIndex:      datatype.FabricIndex(credential.Creator),
			LastModifiedFabricIndex: datatype.FabricIndex(credential.Modifier),
			CreatedThroughMatter:    credential.CreatedMatter, ModifiedThroughMatter: credential.ModifiedMatter,
		})
	}

	for _, day := range l.WeekDays {
		auth.WeekDaySchedules = append(auth.WeekDaySchedules, store.DoorLockWeekDaySchedule{
			WeekDayIndex: day.Index, UserIndex: day.User, DaysMask: day.Days,
			StartHour: day.StartHour, StartMinute: day.StartMinute,
			EndHour: day.EndHour, EndMinute: day.EndMinute,
		})
	}

	for _, day := range l.YearDays {
		auth.YearDaySchedules = append(auth.YearDaySchedules, store.DoorLockYearDaySchedule{
			YearDayIndex: day.Index, UserIndex: day.User, LocalStartTime: day.Start, LocalEndTime: day.End,
		})
	}

	for _, day := range l.Holidays {
		auth.HolidaySchedules = append(auth.HolidaySchedules, store.DoorLockHolidaySchedule{
			HolidayIndex: day.Index, LocalStartTime: day.Start, LocalEndTime: day.End, OperatingMode: day.Mode,
		})
	}

	return auth
}
