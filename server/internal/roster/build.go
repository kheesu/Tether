package roster

import (
	"crypto/ecdsa"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	rosterv1 "github.com/kheesu/tether/server/gen/tether/roster/v1"
)

// NewEpoch signs the statement that starts epoch with members. Only the root
// key's epochs count (S8.5).
func NewEpoch(root *ecdsa.PrivateKey, epoch uint64, members []*rosterv1.Member, now time.Time) (*rosterv1.Signed, error) {
	st := statement(epoch, now)
	st.Kind = &rosterv1.Statement_EpochStart{EpochStart: &rosterv1.Epoch{Members: members}}
	return Sign(root, st)
}

// NewAdd signs the statement that admits m in epoch. It counts while key is
// the root or an effective entry.
func NewAdd(key *ecdsa.PrivateKey, epoch uint64, m *rosterv1.Member, now time.Time) (*rosterv1.Signed, error) {
	st := statement(epoch, now)
	st.Kind = &rosterv1.Statement_Add{Add: &rosterv1.Add{Member: m}}
	return Sign(key, st)
}

// NewRemove signs the statement that takes out the members admitted under
// tags in epoch. To remove a member, list all of its Member.Tags; see also
// Roster.Remove.
func NewRemove(key *ecdsa.PrivateKey, epoch uint64, tags []Tag, now time.Time) (*rosterv1.Signed, error) {
	return Sign(key, removeStatement(epoch, tags, now))
}

func removeStatement(epoch uint64, tags []Tag, now time.Time) *rosterv1.Statement {
	raw := make([][]byte, len(tags))
	for i := range tags {
		raw[i] = tags[i][:]
	}
	st := statement(epoch, now)
	st.Kind = &rosterv1.Statement_Remove{Remove: &rosterv1.Remove{Tags: raw}}
	return st
}

func statement(epoch uint64, now time.Time) *rosterv1.Statement {
	return &rosterv1.Statement{Version: Version, Epoch: epoch, CreateTime: timestamppb.New(now)}
}
