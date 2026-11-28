package event

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"regexp"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"
)

var idPattern = regexp.MustCompile(`^evt_[0-9a-z]{26}$`)

var base32Lower = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return base32Lower.EncodeToString(sum[:])
}

// DerivedID is the ID of an event that has a natural key, a tool_use_id or a
// prompt_id, so that ingesting it twice stores it once.
func DerivedID(provider, session string, kind Kind, key string) string {
	return "evt_" + hash(provider + "|" + session + "|" + string(kind) + "|" + key)[:26]
}

// TimeID is a ULID for an event with no natural key. Its random part is a hash
// of seed, normally the raw payload, which keeps callers pure: the same seed at
// the same millisecond gives the same ID.
func TimeID(t time.Time, seed []byte) string {
	sum := sha256.Sum256(seed)
	// New only fails for a time past the year 10889 or a short entropy source.
	id, err := ulid.New(ulid.Timestamp(t), bytes.NewReader(sum[:]))
	if err != nil {
		id = ulid.ULID(sum[:16])
	}
	return "evt_" + strings.ToLower(id.String())
}

// ProjectID identifies a project by its absolute root path.
func ProjectID(root string) string {
	return "prj_" + hash(root)[:16]
}
