// Package register is the part-load booking office's book: every booking,
// correction, trip, loading, arrival, delivery and to-pay collection, kept as
// an append-only log. Nothing in it is ever edited or deleted. Every figure the
// office reads — what is on a truck, what each branch booked, what to-pay
// freight is still to be collected — is worked out by replaying that log.
package register

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// EntryVersion is the canonical form an entry is hashed under. If a field is
// ever added to Entry, new entries get a new tag and old entries keep hashing
// under the tag they were written with.
const EntryVersion = "plbr-entry-v1"

// Kinds of entry. These are the only things that can happen to the book.
const (
	KindBranch   = "branch"   // a branch office is added
	KindBook     = "book"     // a consignment is booked at its origin branch
	KindCorrect  = "correct"  // a booking's particulars are corrected; supersedes, never edits
	KindCancel   = "cancel"   // a booking is called off before it is loaded
	KindTrip     = "trip"     // a truck trip is opened between two branches
	KindLoad     = "load"     // a consignment is put on an open trip's loading sheet
	KindUnload   = "unload"   // taken back off a trip that has not left
	KindDispatch = "dispatch" // the truck leaves; nothing more is loaded or taken off
	KindArrive   = "arrive"   // the truck reaches the destination branch; articles counted in
	KindDeliver  = "deliver"  // the consignee takes delivery at the destination branch
	KindCollect  = "collect"  // to-pay freight is collected at the destination branch
)

// Modes of freight payment.
const (
	ModePaid  = "paid"  // freight paid by the consignor at booking, at the origin branch
	ModeToPay = "topay" // freight to be collected from the consignee at the destination branch
)

// Branch is one booking or delivery office.
type Branch struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Booking is the particulars of one consignment, as booked or as corrected.
type Booking struct {
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	LRNo        string `json:"lrNo"` // the number on the paper or electronic bilty, if any
	Consignor   string `json:"consignor"`
	Consignee   string `json:"consignee"`
	Goods       string `json:"goods"`   // said to contain
	Packing     string `json:"packing"` // bags, cartons, bundles
	Articles    int    `json:"articles"`
	WeightG     int64  `json:"weightG"`
	Mode        string `json:"mode"`
	FreightP    int64  `json:"freightP"`
	DeclaredP   int64  `json:"declaredP"` // value declared by the consignor; 0 if none was declared
}

// TripInfo is the truck and route a loading sheet is for.
type TripInfo struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Vehicle string `json:"vehicle"`
	Driver  string `json:"driver"`
}

// Received is how many articles of one consignment were counted off the truck.
type Received struct {
	CN       string `json:"cn"`
	Articles int    `json:"articles"`
}

// Entry is one line of the book. RecordedAt is when this tool wrote it; On is
// the date the person says the event happened. They are different facts and
// both are kept.
type Entry struct {
	V          string     `json:"v"`
	Seq        int        `json:"seq"`
	Kind       string     `json:"kind"`
	RecordedAt string     `json:"recordedAt"`
	On         string     `json:"on"`
	CN         string     `json:"cn,omitempty"`
	Trip       string     `json:"trip,omitempty"`
	Branch     *Branch    `json:"branch,omitempty"`
	Booking    *Booking   `json:"booking,omitempty"`
	TripInfo   *TripInfo  `json:"tripInfo,omitempty"`
	Received   []Received `json:"received,omitempty"`
	Articles   int        `json:"articles,omitempty"`
	Receiver   string     `json:"receiver,omitempty"`
	// ReleaseUnpaid is the operator's own statement that goods were handed
	// over while to-pay freight was still owed. Delivery is refused without it.
	ReleaseUnpaid bool   `json:"releaseUnpaid,omitempty"`
	AmountP       int64  `json:"amountP,omitempty"`
	Note          string `json:"note,omitempty"`
	Prev          string `json:"prev"`
	Hash          string `json:"hash"`
}

// hashOf is the entry's hash under its own version tag: SHA-256 of the
// previous hash and the entry's canonical JSON with its own hash left out.
func hashOf(e Entry) (string, error) {
	switch e.V {
	case EntryVersion:
		e.Hash = ""
		raw, err := json.Marshal(e)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(append([]byte(e.Prev+"\n"), raw...))
		return hex.EncodeToString(sum[:]), nil
	default:
		return "", fmt.Errorf("entry version %q is not one this build knows", e.V)
	}
}

// ChainCheck is the result of re-walking the hash chain.
type ChainCheck struct {
	OK      bool   `json:"ok"`
	Entries int    `json:"entries"`
	BreakAt int    `json:"breakAt"` // index of the first entry that fails; -1 when OK
	Reason  string `json:"reason"`
}

// VerifyChain re-walks every entry from the first, and names the first one
// whose link or content does not match. A file edited by hand, an entry
// removed or two swapped all show up here.
func VerifyChain(entries []Entry) ChainCheck {
	prev := ""
	for i, e := range entries {
		if e.Seq != i+1 {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d carries sequence number %d", i+1, e.Seq)}
		}
		if e.Prev != prev {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d does not link to the entry before it", i+1)}
		}
		want, err := hashOf(e)
		if err != nil {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d: %v", i+1, err)}
		}
		if want != e.Hash {
			return ChainCheck{Entries: len(entries), BreakAt: i, Reason: fmt.Sprintf("entry %d has been changed since it was written", i+1)}
		}
		prev = e.Hash
	}
	return ChainCheck{OK: true, Entries: len(entries), BreakAt: -1}
}
