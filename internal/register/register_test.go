package register

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, time.December, 20, 10, 0, 0, 0, time.UTC)

type book struct {
	t   *testing.T
	log *Log
}

func newBook(t *testing.T) *book {
	b := &book{t: t, log: &Log{}}
	b.ok(Entry{Kind: KindBranch, On: "2026-12-01", Branch: &Branch{Code: "PUN", Name: "Pune"}})
	b.ok(Entry{Kind: KindBranch, On: "2026-12-01", Branch: &Branch{Code: "NGP", Name: "Nagpur"}})
	b.ok(Entry{Kind: KindBranch, On: "2026-12-01", Branch: &Branch{Code: "SUR", Name: "Surat"}})
	return b
}

func (b *book) try(e Entry) (Entry, error) { return b.log.Append(e, now) }

func (b *book) ok(e Entry) Entry {
	b.t.Helper()
	out, err := b.try(e)
	if err != nil {
		b.t.Fatalf("%s: %v", e.Kind, err)
	}
	return out
}

func (b *book) refused(e Entry, want string) {
	b.t.Helper()
	before := len(b.log.Entries)
	_, err := b.try(e)
	if err == nil {
		b.t.Fatalf("%s was accepted; want refusal containing %q", e.Kind, want)
	}
	if !strings.Contains(err.Error(), want) {
		b.t.Fatalf("%s refused with %q; want it to say %q", e.Kind, err, want)
	}
	if len(b.log.Entries) != before {
		b.t.Fatalf("a refused entry was still written")
	}
}

func (b *book) state() *State {
	b.t.Helper()
	st, err := b.log.Replay()
	if err != nil {
		b.t.Fatal(err)
	}
	return st
}

func bk(mode string, freightP int64, articles int, to string) *Booking {
	return &Booking{Origin: "PUN", Destination: to, Consignor: "Consignor A", Consignee: "Consignee B", Goods: "machine parts",
		Packing: "cartons", Articles: articles, WeightG: 125500, Mode: mode, FreightP: freightP}
}

// bookAndArrive books a to-pay consignment, loads it on a new trip to NGP,
// dispatches it and counts in the given number of articles.
func (b *book) bookAndArrive(freightP int64, articles, received int) (cn, trip string) {
	cn = b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, freightP, articles, "NGP")}).CN
	trip = b.ok(Entry{Kind: KindTrip, On: "2026-12-10", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "mh12 ab 1234"}}).Trip
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: cn})
	b.ok(Entry{Kind: KindDispatch, On: "2026-12-11", Trip: trip})
	b.ok(Entry{Kind: KindArrive, On: "2026-12-12", Trip: trip, Received: []Received{{CN: cn, Articles: received}}})
	return cn, trip
}

func TestNumbersAreAllocatedPerBranchInSequence(t *testing.T) {
	b := newBook(t)
	first := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModePaid, 50000, 2, "NGP")})
	second := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 50000, 2, "SUR")})
	trip := b.ok(Entry{Kind: KindTrip, On: "2026-12-10", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "MH12AB1234"}})
	if first.CN != "PUN/0001" || second.CN != "PUN/0002" || trip.Trip != "PUN/T0001" {
		t.Fatalf("got %s %s %s", first.CN, second.CN, trip.Trip)
	}
	// A typed number is ignored: the register allocates it.
	typed := b.ok(Entry{Kind: KindBook, CN: "PUN/0099", On: "2026-12-10", Booking: bk(ModePaid, 100, 1, "NGP")})
	if typed.CN != "PUN/0003" {
		t.Fatalf("typed booking number was kept: %s", typed.CN)
	}
}

// Misleading case 1: to-pay freight leaves the outstanding register without
// being collected.
func TestDeliveryWithFreightOwedIsRefusedUnlessReleasedOnCreditAndThenStaysOutstanding(t *testing.T) {
	b := newBook(t)
	cn, _ := b.bookAndArrive(250000, 10, 10)
	b.refused(Entry{Kind: KindDeliver, On: "2026-12-13", CN: cn, Articles: 10, Receiver: "R. Patil"}, "still owed")
	b.refused(Entry{Kind: KindDeliver, On: "2026-12-13", CN: cn, Articles: 10, Receiver: "R. Patil", ReleaseUnpaid: true}, "needs a reason")
	b.ok(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 100000})
	b.ok(Entry{Kind: KindDeliver, On: "2026-12-13", CN: cn, Articles: 10, Receiver: "R. Patil", ReleaseUnpaid: true, Note: "regular customer, pays Friday"})

	o := b.state().OutstandingToPay("", "2026-12-20")
	if len(o.Rows) != 1 || o.Rows[0].OutstandingP != 150000 || o.Rows[0].Where != WhereReleased {
		t.Fatalf("released-unpaid consignment not outstanding as released: %+v", o.Rows)
	}
	if !strings.Contains(strings.Join(o.Rows[0].Flags, "|"), "pays Friday") {
		t.Fatalf("release reason not shown: %v", o.Rows[0].Flags)
	}
	if o.Branches[1].ReleasedP != 150000 || o.OutstandingP != 150000 {
		t.Fatalf("branch totals: %+v", o.Branches)
	}
	b.ok(Entry{Kind: KindCollect, On: "2026-12-19", CN: cn, AmountP: 150000})
	o = b.state().OutstandingToPay("", "2026-12-20")
	if len(o.Rows) != 0 || o.Checked != 1 || o.PaidInFull != 1 {
		t.Fatalf("after full collection: %+v", o)
	}
}

func TestReleasedUnpaidSortsFirstThenOldest(t *testing.T) {
	b := newBook(t)
	old := b.ok(Entry{Kind: KindBook, On: "2026-12-02", Booking: bk(ModeToPay, 1000, 1, "NGP")}).CN
	released, _ := b.bookAndArrive(2000, 1, 1)
	b.ok(Entry{Kind: KindDeliver, On: "2026-12-13", CN: released, Articles: 1, Receiver: "X", ReleaseUnpaid: true, Note: "credit"})
	o := b.state().OutstandingToPay("NGP", "2026-12-20")
	if len(o.Rows) != 2 || o.Rows[0].CN != released || o.Rows[1].CN != old || o.Rows[1].DaysWaiting != 18 {
		t.Fatalf("order or age wrong: %+v", o.Rows)
	}
	if o.Rows[1].Where != WhereOnTheRoad {
		t.Fatalf("a booked-not-loaded to-pay should count as not yet arrived: %s", o.Rows[1].Where)
	}
}

// Misleading case 2: a short or over collection reads as "collected".
func TestCollectionCannotExceedWhatIsDueAndADownwardCorrectionShowsOverCollection(t *testing.T) {
	b := newBook(t)
	cn, _ := b.bookAndArrive(100000, 4, 4)
	b.refused(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 100001}, "more than")
	b.ok(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 100000})
	b.refused(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 1}, "more than")
	nb := bk(ModeToPay, 90000, 4, "NGP")
	b.ok(Entry{Kind: KindCorrect, On: "2026-12-14", CN: cn, Booking: nb, Note: "rate was 10% too high"})
	o := b.state().OutstandingToPay("", "2026-12-20")
	if len(o.Rows) != 0 || len(o.Over) != 1 || o.Over[0].OutstandingP != -10000 {
		t.Fatalf("over-collection not shown: %+v", o)
	}
	if !strings.Contains(strings.Join(o.Over[0].Flags, "|"), "₹100.00 more than is now due") {
		t.Fatalf("flags: %v", o.Over[0].Flags)
	}
	if o.OutstandingP != 0 {
		t.Fatal("an over-collection must not reduce what other consignments owe")
	}
}

func TestPaidFreightIsNeverCollectedAtTheDestination(t *testing.T) {
	b := newBook(t)
	cn := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModePaid, 50000, 1, "NGP")}).CN
	b.refused(Entry{Kind: KindCollect, On: "2026-12-12", CN: cn, AmountP: 100}, "paid freight")
	if o := b.state().OutstandingToPay("", "2026-12-20"); o.Checked != 0 || len(o.Rows) != 0 {
		t.Fatalf("paid booking in to-pay register: %+v", o)
	}
}

func TestToPayIsCollectedOnlyAfterArrival(t *testing.T) {
	b := newBook(t)
	cn := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 50000, 1, "NGP")}).CN
	b.refused(Entry{Kind: KindCollect, On: "2026-12-12", CN: cn, AmountP: 100}, "after the goods arrive")
}

// Misleading case 3: the loading sheet lies about the truck.
func TestLoadingRulesAndSheetTotals(t *testing.T) {
	b := newBook(t)
	a := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 120050, 3, "NGP")}).CN
	p := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModePaid, 80000, 2, "NGP")}).CN
	s := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 5000, 1, "SUR")}).CN
	trip := b.ok(Entry{Kind: KindTrip, On: "2026-12-10", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "MH12AB1234"}}).Trip
	other := b.ok(Entry{Kind: KindTrip, On: "2026-12-10", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "MH12XY9999"}}).Trip

	b.refused(Entry{Kind: KindDispatch, On: "2026-12-10", Trip: trip}, "nothing loaded")
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: a})
	b.refused(Entry{Kind: KindLoad, On: "2026-12-10", Trip: other, CN: a}, "already loaded on trip "+trip)
	b.refused(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: s}, "goes PUN to SUR")
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: p})

	sheet, _ := b.state().Sheet(trip)
	if sheet.Articles != 5 || sheet.WeightG != 251000 || sheet.ToPayP != 120050 || sheet.PaidP != 80000 || len(sheet.Rows) != 2 {
		t.Fatalf("sheet totals: %+v", sheet)
	}
	b.ok(Entry{Kind: KindUnload, On: "2026-12-10", Trip: trip, CN: p})
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: other, CN: p})
	b.ok(Entry{Kind: KindDispatch, On: "2026-12-11", Trip: trip})
	b.refused(Entry{Kind: KindLoad, On: "2026-12-11", Trip: trip, CN: s}, "loading sheet is fixed")
	b.refused(Entry{Kind: KindArrive, On: "2026-12-12", Trip: trip}, "give a count for each")
	b.refused(Entry{Kind: KindArrive, On: "2026-12-12", Trip: trip, Received: []Received{{CN: a, Articles: 4}}}, "3 were booked")
	b.ok(Entry{Kind: KindArrive, On: "2026-12-12", Trip: trip, Received: []Received{{CN: a, Articles: 2}}})

	st := b.state()
	sheet, _ = st.Sheet(trip)
	if sheet.Status != "arrived" || sheet.Received != 2 || sheet.ShortRows != 1 || sheet.Rows[0].Short != 1 {
		t.Fatalf("arrived sheet: %+v", sheet)
	}
	o := st.OutstandingToPay("NGP", "2026-12-20")
	if !strings.Contains(strings.Join(o.Rows[0].Flags, "|"), "Arrived short: 2 of 3") {
		t.Fatalf("shortage not flagged: %v", o.Rows[0].Flags)
	}
	b.refused(Entry{Kind: KindDeliver, On: "2026-12-13", CN: a, Articles: 3, Receiver: "X", ReleaseUnpaid: true, Note: "n"}, "deliver 1 to 2")
}

func TestCancelOnlyBeforeLoadingAndCancelledFreightIsNotCounted(t *testing.T) {
	b := newBook(t)
	cn := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 50000, 1, "NGP")}).CN
	paid := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModePaid, 30000, 1, "NGP")}).CN
	trip := b.ok(Entry{Kind: KindTrip, On: "2026-12-10", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "MH12AB1234"}}).Trip
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: cn})
	b.refused(Entry{Kind: KindCancel, On: "2026-12-10", CN: cn, Note: "x"}, "take it off the trip first")
	b.refused(Entry{Kind: KindCancel, On: "2026-12-10", CN: paid}, "needs a reason")
	b.ok(Entry{Kind: KindCancel, On: "2026-12-11", CN: paid, Note: "consignor called it off"})
	b.refused(Entry{Kind: KindLoad, On: "2026-12-11", Trip: trip, CN: paid}, "was cancelled")
	r := b.state().BranchBookingRegister("PUN", "2026-12-01", "2026-12-31", "2026-12-20")
	if r.Bookings != 1 || r.PaidP != 0 || r.ToPayP != 50000 || r.Cancelled != 1 || r.CancelledP != 30000 || len(r.Rows) != 2 {
		t.Fatalf("register: %+v", r)
	}
}

// Misleading case 5: a correction recorded late must give the same totals.
func TestLateCorrectionGivesTheSameRegisterTotalsAsAnInOrderOne(t *testing.T) {
	run := func(late bool) BranchRegister {
		b := newBook(t)
		cn := b.ok(Entry{Kind: KindBook, On: "2026-12-05", Booking: bk(ModeToPay, 100000, 2, "NGP")}).CN
		fix := Entry{Kind: KindCorrect, On: "2026-12-06", CN: cn, Booking: bk(ModeToPay, 120000, 2, "NGP"), Note: "weight re-checked"}
		if !late {
			b.ok(fix)
		}
		b.ok(Entry{Kind: KindBook, On: "2026-12-06", Booking: bk(ModePaid, 40000, 1, "NGP")})
		if late {
			fix.On = "2026-12-19"
			b.ok(fix)
		}
		return b.state().BranchBookingRegister("PUN", "2026-12-01", "2026-12-07", "2026-12-20")
	}
	inOrder, late := run(false), run(true)
	if inOrder.ToPayP != 120000 || late.ToPayP != 120000 || inOrder.PaidP != late.PaidP || inOrder.Articles != late.Articles {
		t.Fatalf("in order %+v\nlate %+v", inOrder, late)
	}
	if !late.Rows[0].Corrected {
		t.Fatal("corrected row is not marked")
	}
}

func TestCorrectionRules(t *testing.T) {
	b := newBook(t)
	cn, _ := b.bookAndArrive(100000, 5, 4)
	same := bk(ModeToPay, 100000, 5, "NGP")
	b.refused(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: same, Note: "n"}, "changes nothing")
	b.refused(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: bk(ModeToPay, 1, 5, "NGP")}, "needs a reason")
	b.refused(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: bk(ModePaid, 100000, 5, "NGP"), Note: "n"}, "cannot change once")
	b.refused(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: bk(ModeToPay, 100000, 5, "SUR"), Note: "n"}, "destination cannot change")
	b.refused(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: bk(ModeToPay, 100000, 3, "NGP"), Note: "n"}, "fewer than the 4")
	other := bk(ModeToPay, 100000, 5, "NGP")
	other.Origin = "SUR"
	b.refused(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: other, Note: "n"}, "booking branch cannot be corrected")
	c := b.ok(Entry{Kind: KindCorrect, On: "2026-12-13", CN: cn, Booking: bk(ModeToPay, 110000, 5, "NGP"), Note: "loading charge left off"})
	cons, _ := b.state().Consignment(cn)
	if cons.Original.FreightP != 100000 || cons.Booking.FreightP != 110000 || len(cons.Corrections) != 1 || cons.Corrections[0].Changed[0] != "freight" || cons.Corrections[0].Seq != c.Seq {
		t.Fatalf("correction not kept as a superseding entry: %+v", cons)
	}
}

// Misleading case 6 (part): dates that run backwards or into tomorrow.
func TestDatesCannotBeInTheFutureOrRunBackwards(t *testing.T) {
	b := newBook(t)
	b.refused(Entry{Kind: KindBook, On: "2026-12-21", Booking: bk(ModeToPay, 1000, 1, "NGP")}, "after today")
	b.refused(Entry{Kind: KindBook, On: "20-12-2026", Booking: bk(ModeToPay, 1000, 1, "NGP")}, "not a date")
	cn := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 1000, 1, "NGP")}).CN
	trip := b.ok(Entry{Kind: KindTrip, On: "2026-12-12", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "MH12AB1234"}}).Trip
	b.refused(Entry{Kind: KindLoad, On: "2026-12-11", Trip: trip, CN: cn}, "before the booking or the trip")
	b.ok(Entry{Kind: KindLoad, On: "2026-12-12", Trip: trip, CN: cn})
	b.refused(Entry{Kind: KindDispatch, On: "2026-12-11", Trip: trip}, "before the last loading")
	b.ok(Entry{Kind: KindDispatch, On: "2026-12-13", Trip: trip})
	b.refused(Entry{Kind: KindArrive, On: "2026-12-12", Trip: trip, Received: []Received{{CN: cn, Articles: 1}}}, "before the dispatch date")
}

// Misleading case 6: one branch typed two ways becomes two branches.
func TestBranchLookAlikesAreRefused(t *testing.T) {
	b := newBook(t)
	b.refused(Entry{Kind: KindBranch, On: "2026-12-01", Branch: &Branch{Code: "PUN2", Name: " p.u.n.e "}}, "looks like the branch PUN")
	b.refused(Entry{Kind: KindBranch, On: "2026-12-01", Branch: &Branch{Code: "pun", Name: "Pune East"}}, "already Pune")
	b.refused(Entry{Kind: KindBranch, On: "2026-12-01", Branch: &Branch{Code: "P", Name: "Pimpri"}}, "2 to 6 capital letters")
	b.refused(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 1000, 1, "XYZ")}, "not on the register")
	bad := bk("to pay", 1000, 1, "NGP")
	b.refused(Entry{Kind: KindBook, On: "2026-12-10", Booking: bad}, "neither paid nor to-pay")
	b.refused(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 0, 1, "NGP")}, "more than zero")
}

func TestEmptyOutstandingSaysHowManyItChecked(t *testing.T) {
	b := newBook(t)
	o := b.state().OutstandingToPay("", "2026-12-20")
	if o.Checked != 0 || len(o.Rows) != 0 || len(o.Branches) != 3 {
		t.Fatalf("%+v", o)
	}
}

// Misleading case 5: history rewritten by editing the file.
func TestChainNamesTheEntryThatWasChangedAndBlocksWrites(t *testing.T) {
	b := newBook(t)
	cn, _ := b.bookAndArrive(100000, 2, 2)
	b.ok(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 100000})
	if c := VerifyChain(b.log.Entries); !c.OK {
		t.Fatalf("fresh chain fails: %+v", c)
	}
	raw, _ := json.Marshal(b.log)
	// Someone lowers the freight of the booking in the saved file.
	raw = bytes.Replace(raw, []byte(`"freightP":100000`), []byte(`"freightP":50000`), 1)
	var edited Log
	if err := json.Unmarshal(raw, &edited); err != nil {
		t.Fatal(err)
	}
	c := VerifyChain(edited.Entries)
	if c.OK || c.BreakAt != 3 || !strings.Contains(c.Reason, "entry 4 has been changed") {
		t.Fatalf("edit not caught at the booking: %+v", c)
	}
	if _, err := edited.Append(Entry{Kind: KindBranch, On: "2026-12-15", Branch: &Branch{Code: "BLR", Name: "Bengaluru"}}, now); err == nil || !strings.Contains(err.Error(), "integrity check") {
		t.Fatalf("write on a broken chain: %v", err)
	}
	// An entry removed.
	removed := Log{Entries: append(append([]Entry{}, b.log.Entries[:2]...), b.log.Entries[3:]...)}
	if c := VerifyChain(removed.Entries); c.OK || c.BreakAt != 2 {
		t.Fatalf("removal not caught: %+v", c)
	}
	// An unknown version tag is not silently trusted.
	odd := append([]Entry{}, b.log.Entries...)
	odd[0].V = "plbr-entry-v9"
	if c := VerifyChain(odd); c.OK || !strings.Contains(c.Reason, "not one this build knows") {
		t.Fatalf("unknown version: %+v", c)
	}
}

func TestReplayRejectsARuleBreakingEntryEvenIfReHashed(t *testing.T) {
	b := newBook(t)
	cn, _ := b.bookAndArrive(100000, 2, 2)
	b.ok(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 100000})
	// Rewrite the collection as twice the amount and rebuild the chain after it.
	b.log.Entries[len(b.log.Entries)-1].AmountP = 200000
	prev := b.log.Entries[len(b.log.Entries)-2].Hash
	e := &b.log.Entries[len(b.log.Entries)-1]
	e.Prev = prev
	e.Hash, _ = hashOf(*e)
	if c := VerifyChain(b.log.Entries); !c.OK {
		t.Fatalf("re-hashed chain should verify: %+v", c)
	}
	if _, err := b.log.Replay(); err == nil || !strings.Contains(err.Error(), "more than") {
		t.Fatalf("replay accepted an over-collection: %v", err)
	}
}

func TestBranchRegisterCountsCollectionsAtTheDestinationInThePeriod(t *testing.T) {
	b := newBook(t)
	cn, _ := b.bookAndArrive(100000, 2, 2)
	b.ok(Entry{Kind: KindCollect, On: "2026-12-13", CN: cn, AmountP: 40000})
	b.ok(Entry{Kind: KindCollect, On: "2026-12-18", CN: cn, AmountP: 10000})
	r := b.state().BranchBookingRegister("NGP", "2026-12-01", "2026-12-15", "2026-12-20")
	if r.CollectedP != 40000 || len(r.Collected) != 1 || r.OutstandingP != 50000 || r.Bookings != 0 {
		t.Fatalf("destination side: %+v", r)
	}
	origin := b.state().BranchBookingRegister("PUN", "2026-12-01", "2026-12-15", "2026-12-20")
	if origin.ToPayP != 100000 || origin.CollectedP != 0 || origin.WeightG != 125500 {
		t.Fatalf("origin side: %+v", origin)
	}
}

func TestCSVCarriesTheLayoutNoticeAndNeutralisesFormulas(t *testing.T) {
	b := newBook(t)
	x := bk(ModeToPay, 123456, 1, "NGP")
	x.Consignee = "=HYPERLINK(\"x\")"
	b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: x})
	var buf bytes.Buffer
	if err := WriteOutstandingCSV(&buf, b.state().OutstandingToPay("", "2026-12-20")); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, `"`+layoutNotice) || !strings.Contains(out, `'=HYPERLINK`) || !strings.Contains(out, "1234.56") {
		t.Fatalf("csv:\n%s", out)
	}
	buf.Reset()
	if err := WriteBranchRegisterCSV(&buf, b.state().BranchBookingRegister("PUN", "2026-12-01", "2026-12-31", "2026-12-20")); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "To-pay freight raised (Rs),1234.56") || !strings.Contains(buf.String(), ",125.500,") {
		t.Fatalf("register csv:\n%s", buf.String())
	}
}

// A correction made after the truck left changes the sheet's figures; the
// sheet must say so and show what it read at dispatch, or it no longer
// matches the paper challan that travelled with the truck.
func TestACorrectionAfterDispatchIsMarkedOnTheLoadingSheet(t *testing.T) {
	b := newBook(t)
	early := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModeToPay, 300000, 20, "NGP")}).CN
	other := b.ok(Entry{Kind: KindBook, On: "2026-12-10", Booking: bk(ModePaid, 50000, 2, "NGP")}).CN
	b.ok(Entry{Kind: KindCorrect, On: "2026-12-10", CN: early, Booking: bk(ModeToPay, 300000, 21, "NGP"), Note: "recounted before loading"})
	trip := b.ok(Entry{Kind: KindTrip, On: "2026-12-10", TripInfo: &TripInfo{From: "PUN", To: "NGP", Vehicle: "MH12AB1234"}}).Trip
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: early})
	b.ok(Entry{Kind: KindLoad, On: "2026-12-10", Trip: trip, CN: other})
	b.ok(Entry{Kind: KindDispatch, On: "2026-12-11", Trip: trip})
	if sh, _ := b.state().Sheet(trip); sh.CorrectedRows != 0 || sh.Rows[0].AtDispatch != nil {
		t.Fatalf("a correction made before dispatch was marked: %+v", sh.Rows[0])
	}
	b.ok(Entry{Kind: KindCorrect, On: "2026-12-12", CN: early, Booking: bk(ModeToPay, 360000, 24, "NGP"), Note: "bilty says 24"})
	sh, _ := b.state().Sheet(trip)
	r := sh.Rows[0]
	if sh.Articles != 26 || sh.ToPayP != 360000 || sh.CorrectedRows != 1 || r.AtDispatch == nil ||
		r.AtDispatch.Articles != 21 || r.AtDispatch.FreightP != 300000 || sh.Rows[1].AtDispatch != nil {
		t.Fatalf("sheet %+v row %+v", sh, r)
	}
}
