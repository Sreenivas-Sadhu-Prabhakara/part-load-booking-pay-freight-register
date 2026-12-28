package register

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Log is the whole book: the entries, in the order they were written. It is
// the only thing saved to disk.
type Log struct {
	Entries []Entry `json:"entries"`
}

// Status of a consignment, derived from the log.
const (
	StatusBooked    = "booked"     // in the origin godown
	StatusLoaded    = "loaded"     // on a trip's loading sheet, truck not yet gone
	StatusInTransit = "in-transit" // truck dispatched
	StatusArrived   = "arrived"    // in the destination godown, not delivered
	StatusDelivered = "delivered"
	StatusCancelled = "cancelled"
)

// Correction is one superseding change to a booking, kept visibly.
type Correction struct {
	Seq     int      `json:"seq"`
	On      string   `json:"on"`
	Note    string   `json:"note"`
	Changed []string `json:"changed"`
}

// Collection is one to-pay amount taken at the destination branch.
type Collection struct {
	Seq     int    `json:"seq"`
	On      string `json:"on"`
	AmountP int64  `json:"amountP"`
	Branch  string `json:"branch"`
	Note    string `json:"note"`
}

// Consignment is one booking as the log now says it stands.
type Consignment struct {
	CN           string       `json:"cn"`
	Booking      Booking      `json:"booking"`
	Original     Booking      `json:"original"`
	BookedOn     string       `json:"bookedOn"`
	RecordedAt   string       `json:"recordedAt"`
	Corrections  []Correction `json:"corrections"`
	Status       string       `json:"status"`
	Trip         string       `json:"trip"`
	LoadedOn     string       `json:"loadedOn"`
	DispatchedOn string       `json:"dispatchedOn"`
	ArrivedOn    string       `json:"arrivedOn"`
	Received     int          `json:"received"`
	DeliveredOn  string       `json:"deliveredOn"`
	Delivered    int          `json:"delivered"`
	Receiver     string       `json:"receiver"`
	Released     bool         `json:"releasedUnpaid"`
	ReleaseNote  string       `json:"releaseNote"`
	Collections  []Collection `json:"collections"`
	CollectedP   int64        `json:"collectedP"`
	CancelledOn  string       `json:"cancelledOn"`
	CancelNote   string       `json:"cancelNote"`
	// lastOn is the latest event date touching this consignment, so a later
	// event can never be dated before an earlier one.
	lastOn string
	// atDispatch is the booking as it stood when its truck left, so the
	// loading sheet can show what a later correction changed.
	atDispatch *Booking
}

// DueP is the to-pay freight the destination branch must collect: the whole
// freight of a live to-pay booking, nothing for a paid or cancelled one.
func (c *Consignment) DueP() int64 {
	if c.Booking.Mode != ModeToPay || c.Status == StatusCancelled {
		return 0
	}
	return c.Booking.FreightP
}

// OutstandingP is what is still to be collected. Negative means more was
// collected than is now due, which happens when the freight is corrected
// downwards after it was paid.
func (c *Consignment) OutstandingP() int64 { return c.DueP() - c.CollectedP }

// Short is how many booked articles did not come off the truck.
func (c *Consignment) Short() int {
	if c.ArrivedOn == "" {
		return 0
	}
	return c.Booking.Articles - c.Received
}

// Trip is one truck's loading sheet as the log now says it stands.
type Trip struct {
	No           string   `json:"no"`
	Info         TripInfo `json:"info"`
	OpenedOn     string   `json:"openedOn"`
	CNs          []string `json:"cns"`
	DispatchedOn string   `json:"dispatchedOn"`
	ArrivedOn    string   `json:"arrivedOn"`
	lastOn       string
}

// State is the book replayed.
type State struct {
	Branches     []Branch
	branch       map[string]Branch
	Consignments []*Consignment
	cons         map[string]*Consignment
	Trips        []*Trip
	trips        map[string]*Trip
	cnSeq        map[string]int // per origin branch
	tripSeq      map[string]int // per origin branch
}

func newState() *State {
	return &State{branch: map[string]Branch{}, cons: map[string]*Consignment{}, trips: map[string]*Trip{},
		cnSeq: map[string]int{}, tripSeq: map[string]int{}}
}

// Branch returns a branch by code.
func (s *State) Branch(code string) (Branch, bool) { b, ok := s.branch[code]; return b, ok }

// Consignment returns a consignment by its booking number.
func (s *State) Consignment(cn string) (*Consignment, bool) { c, ok := s.cons[cn]; return c, ok }

// Trip returns a trip by its number.
func (s *State) Trip(no string) (*Trip, bool) { t, ok := s.trips[no]; return t, ok }

// Replay applies every entry in the order it was written, checking each one
// against the rules again. A log that a person has edited into something the
// rules would never have accepted fails here, at the entry that breaks them.
func (l *Log) Replay() (*State, error) {
	st := newState()
	for i := range l.Entries {
		if err := st.apply(&l.Entries[i]); err != nil {
			return st, fmt.Errorf("entry %d (%s): %w", i+1, l.Entries[i].Kind, err)
		}
	}
	return st, nil
}

// Append checks a new entry against the book as it stands and the date today,
// and only then adds it, numbered, timestamped and chained. It returns the
// entry as written. On error the log is unchanged.
func (l *Log) Append(in Entry, now time.Time) (Entry, error) {
	if check := VerifyChain(l.Entries); !check.OK {
		return Entry{}, fmt.Errorf("the register fails its integrity check (%s); nothing more can be added until the file is restored from a backup", check.Reason)
	}
	st, err := l.Replay()
	if err != nil {
		return Entry{}, fmt.Errorf("the register does not replay cleanly (%v); nothing more can be added until the file is restored from a backup", err)
	}
	today := now.Format(dateLayout)
	if err := checkDate(in.On, today); err != nil {
		return Entry{}, err
	}
	e := in
	e.V = EntryVersion
	e.Seq = len(l.Entries) + 1
	e.RecordedAt = now.Format(time.RFC3339)
	e.Prev = ""
	if n := len(l.Entries); n > 0 {
		e.Prev = l.Entries[n-1].Hash
	}
	e.Hash = ""
	// Numbers are allocated here, never typed, so they cannot collide.
	switch e.Kind {
	case KindBook:
		if e.Booking != nil {
			e.CN = fmt.Sprintf("%s/%04d", e.Booking.Origin, st.cnSeq[e.Booking.Origin]+1)
		}
	case KindTrip:
		if e.TripInfo != nil {
			e.Trip = fmt.Sprintf("%s/T%04d", e.TripInfo.From, st.tripSeq[e.TripInfo.From]+1)
		}
	}
	if err := st.apply(&e); err != nil {
		return Entry{}, err
	}
	hash, err := hashOf(e)
	if err != nil {
		return Entry{}, err
	}
	e.Hash = hash
	l.Entries = append(l.Entries, e)
	return e, nil
}

const dateLayout = "2006-01-02"

func checkDate(on, today string) error {
	t, err := time.Parse(dateLayout, on)
	if err != nil {
		return fmt.Errorf("date %q is not a date (YYYY-MM-DD)", on)
	}
	if t.Year() < 2000 {
		return fmt.Errorf("date %s is before 2000", on)
	}
	if on > today {
		return fmt.Errorf("date %s is after today (%s): record an event once it has happened", on, today)
	}
	return nil
}

var branchCode = regexp.MustCompile(`^[A-Z0-9]{2,6}$`)

// lookAlike reduces a name to letters and digits, lower case, so "Pune",
// " pune " and "P.U.N.E" are seen as one branch and not silently two.
func lookAlike(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }

func (s *State) apply(e *Entry) error {
	if _, err := time.Parse(dateLayout, e.On); err != nil {
		return fmt.Errorf("date %q is not a date (YYYY-MM-DD)", e.On)
	}
	switch e.Kind {
	case KindBranch:
		return s.applyBranch(e)
	case KindBook:
		return s.applyBook(e)
	case KindCorrect:
		return s.applyCorrect(e)
	case KindCancel:
		return s.applyCancel(e)
	case KindTrip:
		return s.applyTrip(e)
	case KindLoad, KindUnload:
		return s.applyLoad(e)
	case KindDispatch:
		return s.applyDispatch(e)
	case KindArrive:
		return s.applyArrive(e)
	case KindDeliver:
		return s.applyDeliver(e)
	case KindCollect:
		return s.applyCollect(e)
	}
	return fmt.Errorf("%q is not something this register records", e.Kind)
}

func (s *State) applyBranch(e *Entry) error {
	if e.Branch == nil {
		return errors.New("a branch needs a code and a name")
	}
	b := Branch{Code: strings.ToUpper(strings.TrimSpace(e.Branch.Code)), Name: clean(e.Branch.Name)}
	if !branchCode.MatchString(b.Code) {
		return fmt.Errorf("branch code %q must be 2 to 6 capital letters or digits, like PUN or BLR2", e.Branch.Code)
	}
	if b.Name == "" {
		return errors.New("a branch needs a name")
	}
	for _, old := range s.Branches {
		if old.Code == b.Code {
			return fmt.Errorf("branch code %s is already %s", b.Code, old.Name)
		}
		if lookAlike(old.Name) == lookAlike(b.Name) {
			return fmt.Errorf("%q looks like the branch %s %q that is already on the register; use that one", b.Name, old.Code, old.Name)
		}
	}
	e.Branch = &b
	s.Branches = append(s.Branches, b)
	s.branch[b.Code] = b
	return nil
}

// cleanBooking tidies the free text and checks a booking on its own terms.
func (s *State) cleanBooking(in *Booking) (Booking, error) {
	if in == nil {
		return Booking{}, errors.New("a booking needs its particulars")
	}
	b := *in
	b.Origin = strings.ToUpper(strings.TrimSpace(b.Origin))
	b.Destination = strings.ToUpper(strings.TrimSpace(b.Destination))
	b.LRNo, b.Consignor, b.Consignee = clean(b.LRNo), clean(b.Consignor), clean(b.Consignee)
	b.Goods, b.Packing = clean(b.Goods), clean(b.Packing)
	if _, ok := s.branch[b.Origin]; !ok {
		return b, fmt.Errorf("booking branch %q is not on the register", in.Origin)
	}
	if _, ok := s.branch[b.Destination]; !ok {
		return b, fmt.Errorf("destination branch %q is not on the register", in.Destination)
	}
	if b.Origin == b.Destination {
		return b, errors.New("the destination is the same branch as the booking branch")
	}
	if b.Consignor == "" || b.Consignee == "" {
		return b, errors.New("a booking needs both a consignor and a consignee")
	}
	if b.Articles < 1 || b.Articles > 100000 {
		return b, fmt.Errorf("%d articles is not a count this register accepts (1 to 100000)", b.Articles)
	}
	if b.WeightG <= 0 {
		return b, errors.New("the weight must be more than zero")
	}
	if b.Mode != ModePaid && b.Mode != ModeToPay {
		return b, fmt.Errorf("freight mode %q is neither paid nor to-pay", b.Mode)
	}
	if b.FreightP <= 0 {
		return b, errors.New("the freight must be more than zero; a booking with no freight has nothing to collect and would vanish from the to-pay register")
	}
	if b.DeclaredP < 0 {
		return b, errors.New("the declared value cannot be negative")
	}
	return b, nil
}

func (s *State) applyBook(e *Entry) error {
	b, err := s.cleanBooking(e.Booking)
	if err != nil {
		return err
	}
	seq := s.cnSeq[b.Origin] + 1
	want := fmt.Sprintf("%s/%04d", b.Origin, seq)
	if e.CN != want {
		return fmt.Errorf("booking number %q is out of sequence; expected %s", e.CN, want)
	}
	s.cnSeq[b.Origin] = seq
	e.Booking = &b
	c := &Consignment{CN: e.CN, Booking: b, Original: b, BookedOn: e.On, RecordedAt: e.RecordedAt,
		Status: StatusBooked, lastOn: e.On, Corrections: []Correction{}, Collections: []Collection{}}
	s.Consignments = append(s.Consignments, c)
	s.cons[c.CN] = c
	return nil
}

func (s *State) live(cn string) (*Consignment, error) {
	c, ok := s.cons[cn]
	if !ok {
		return nil, fmt.Errorf("booking %q is not on the register", cn)
	}
	if c.Status == StatusCancelled {
		return nil, fmt.Errorf("booking %s was cancelled on %s", cn, c.CancelledOn)
	}
	return c, nil
}

func notBefore(on, earlier, what string) error {
	if on < earlier {
		return fmt.Errorf("date %s is before %s (%s)", on, what, earlier)
	}
	return nil
}

func needNote(e *Entry, what string) error {
	e.Note = clean(e.Note)
	if e.Note == "" {
		return fmt.Errorf("%s needs a reason in the note", what)
	}
	return nil
}

func (s *State) applyCorrect(e *Entry) error {
	c, err := s.live(e.CN)
	if err != nil {
		return err
	}
	if err := needNote(e, "a correction"); err != nil {
		return err
	}
	if err := notBefore(e.On, c.BookedOn, "the booking date"); err != nil {
		return err
	}
	b, err := s.cleanBooking(e.Booking)
	if err != nil {
		return err
	}
	old := c.Booking
	if b.Origin != old.Origin {
		return errors.New("the booking branch cannot be corrected: its number belongs to that branch. Cancel this booking and book it again")
	}
	if c.Status != StatusBooked {
		if b.Destination != old.Destination {
			return fmt.Errorf("the destination cannot change once the consignment is on trip %s", c.Trip)
		}
		if b.Mode != old.Mode {
			return fmt.Errorf("paid or to-pay cannot change once the consignment is on trip %s", c.Trip)
		}
	}
	if c.ArrivedOn != "" && b.Articles < c.Received {
		return fmt.Errorf("%d articles is fewer than the %d already counted in at the destination", b.Articles, c.Received)
	}
	var changed []string
	add := func(field string, differs bool) {
		if differs {
			changed = append(changed, field)
		}
	}
	add("LR number", b.LRNo != old.LRNo)
	add("destination", b.Destination != old.Destination)
	add("consignor", b.Consignor != old.Consignor)
	add("consignee", b.Consignee != old.Consignee)
	add("goods", b.Goods != old.Goods)
	add("packing", b.Packing != old.Packing)
	add("articles", b.Articles != old.Articles)
	add("weight", b.WeightG != old.WeightG)
	add("paid or to-pay", b.Mode != old.Mode)
	add("freight", b.FreightP != old.FreightP)
	add("declared value", b.DeclaredP != old.DeclaredP)
	if len(changed) == 0 {
		return errors.New("the correction changes nothing")
	}
	e.Booking = &b
	c.Booking = b
	c.Corrections = append(c.Corrections, Correction{Seq: e.Seq, On: e.On, Note: e.Note, Changed: changed})
	c.lastOn = maxDate(c.lastOn, e.On)
	return nil
}

func (s *State) applyCancel(e *Entry) error {
	c, err := s.live(e.CN)
	if err != nil {
		return err
	}
	if c.Status != StatusBooked {
		return fmt.Errorf("booking %s is %s; only a consignment still in the booking godown can be cancelled (take it off the trip first if the truck has not left)", c.CN, c.Status)
	}
	if err := needNote(e, "a cancellation"); err != nil {
		return err
	}
	if err := notBefore(e.On, c.lastOn, "the last event on this booking"); err != nil {
		return err
	}
	c.Status, c.CancelledOn, c.CancelNote = StatusCancelled, e.On, e.Note
	return nil
}

func (s *State) applyTrip(e *Entry) error {
	if e.TripInfo == nil {
		return errors.New("a trip needs a route and a vehicle")
	}
	t := *e.TripInfo
	t.From, t.To = strings.ToUpper(strings.TrimSpace(t.From)), strings.ToUpper(strings.TrimSpace(t.To))
	t.Vehicle = strings.ToUpper(clean(t.Vehicle))
	t.Driver = clean(t.Driver)
	if _, ok := s.branch[t.From]; !ok {
		return fmt.Errorf("loading branch %q is not on the register", e.TripInfo.From)
	}
	if _, ok := s.branch[t.To]; !ok {
		return fmt.Errorf("destination branch %q is not on the register", e.TripInfo.To)
	}
	if t.From == t.To {
		return errors.New("a trip has to go to a different branch")
	}
	if t.Vehicle == "" {
		return errors.New("a trip needs the vehicle registration number")
	}
	seq := s.tripSeq[t.From] + 1
	if want := fmt.Sprintf("%s/T%04d", t.From, seq); e.Trip != want {
		return fmt.Errorf("trip number %q is out of sequence; expected %s", e.Trip, want)
	}
	s.tripSeq[t.From] = seq
	e.TripInfo = &t
	trip := &Trip{No: e.Trip, Info: t, OpenedOn: e.On, CNs: []string{}, lastOn: e.On}
	s.Trips = append(s.Trips, trip)
	s.trips[trip.No] = trip
	return nil
}

func (s *State) openTrip(no string) (*Trip, error) {
	t, ok := s.trips[no]
	if !ok {
		return nil, fmt.Errorf("trip %q is not on the register", no)
	}
	if t.DispatchedOn != "" {
		return nil, fmt.Errorf("trip %s left on %s; its loading sheet is fixed", no, t.DispatchedOn)
	}
	return t, nil
}

func (s *State) applyLoad(e *Entry) error {
	t, err := s.openTrip(e.Trip)
	if err != nil {
		return err
	}
	c, err := s.live(e.CN)
	if err != nil {
		return err
	}
	if e.Kind == KindUnload {
		if c.Trip != t.No || c.Status != StatusLoaded {
			return fmt.Errorf("booking %s is not on trip %s", c.CN, t.No)
		}
		if err := notBefore(e.On, c.lastOn, "it was loaded"); err != nil {
			return err
		}
		for i, cn := range t.CNs {
			if cn == c.CN {
				t.CNs = append(t.CNs[:i], t.CNs[i+1:]...)
				break
			}
		}
		c.Status, c.Trip, c.LoadedOn = StatusBooked, "", ""
		c.lastOn = e.On
		return nil
	}
	if c.Status != StatusBooked {
		where := c.Status
		if c.Trip != "" {
			where += " on trip " + c.Trip
		}
		return fmt.Errorf("booking %s is already %s", c.CN, where)
	}
	if c.Booking.Origin != t.Info.From || c.Booking.Destination != t.Info.To {
		return fmt.Errorf("booking %s goes %s to %s; trip %s goes %s to %s", c.CN, c.Booking.Origin, c.Booking.Destination, t.No, t.Info.From, t.Info.To)
	}
	if err := notBefore(e.On, maxDate(c.lastOn, t.OpenedOn), "the booking or the trip"); err != nil {
		return err
	}
	t.CNs = append(t.CNs, c.CN)
	t.lastOn = maxDate(t.lastOn, e.On)
	c.Status, c.Trip, c.LoadedOn, c.lastOn = StatusLoaded, t.No, e.On, e.On
	return nil
}

func (s *State) applyDispatch(e *Entry) error {
	t, err := s.openTrip(e.Trip)
	if err != nil {
		return err
	}
	if len(t.CNs) == 0 {
		return fmt.Errorf("trip %s has nothing loaded", t.No)
	}
	if err := notBefore(e.On, t.lastOn, "the last loading on this trip"); err != nil {
		return err
	}
	t.DispatchedOn, t.lastOn = e.On, e.On
	for _, cn := range t.CNs {
		c := s.cons[cn]
		c.Status, c.DispatchedOn, c.lastOn = StatusInTransit, e.On, e.On
		snap := c.Booking
		c.atDispatch = &snap
	}
	return nil
}

func (s *State) applyArrive(e *Entry) error {
	t, ok := s.trips[e.Trip]
	if !ok {
		return fmt.Errorf("trip %q is not on the register", e.Trip)
	}
	if t.DispatchedOn == "" {
		return fmt.Errorf("trip %s has not been dispatched", t.No)
	}
	if t.ArrivedOn != "" {
		return fmt.Errorf("trip %s already arrived on %s", t.No, t.ArrivedOn)
	}
	if err := notBefore(e.On, t.DispatchedOn, "the dispatch date"); err != nil {
		return err
	}
	counts := map[string]int{}
	for _, r := range e.Received {
		if _, dup := counts[r.CN]; dup {
			return fmt.Errorf("booking %s is counted twice", r.CN)
		}
		counts[r.CN] = r.Articles
	}
	if len(counts) != len(t.CNs) {
		return fmt.Errorf("trip %s carried %d consignments; give a count for each of them (%d given)", t.No, len(t.CNs), len(counts))
	}
	for _, cn := range t.CNs {
		n, ok := counts[cn]
		if !ok {
			return fmt.Errorf("no count given for booking %s", cn)
		}
		c := s.cons[cn]
		if n < 0 || n > c.Booking.Articles {
			return fmt.Errorf("booking %s: %d articles counted in, but %d were booked; count 0 to %d", cn, n, c.Booking.Articles, c.Booking.Articles)
		}
	}
	t.ArrivedOn, t.lastOn = e.On, e.On
	for _, cn := range t.CNs {
		c := s.cons[cn]
		c.Status, c.ArrivedOn, c.Received, c.lastOn = StatusArrived, e.On, counts[cn], e.On
	}
	return nil
}

func (s *State) applyDeliver(e *Entry) error {
	c, err := s.live(e.CN)
	if err != nil {
		return err
	}
	if c.Status != StatusArrived {
		return fmt.Errorf("booking %s is %s; only a consignment in the destination godown can be delivered", c.CN, c.Status)
	}
	if c.Received == 0 {
		return fmt.Errorf("no article of booking %s came off the truck; there is nothing to deliver", c.CN)
	}
	if e.Articles < 1 || e.Articles > c.Received {
		return fmt.Errorf("deliver 1 to %d articles (the number counted in), not %d", c.Received, e.Articles)
	}
	e.Receiver = clean(e.Receiver)
	if e.Receiver == "" {
		return errors.New("write down who took delivery")
	}
	if err := notBefore(e.On, c.lastOn, "the last event on this booking"); err != nil {
		return err
	}
	if c.OutstandingP() > 0 {
		if !e.ReleaseUnpaid {
			return fmt.Errorf("%s of to-pay freight is still owed on %s. Collect it first, or tick 'release on credit' and give the reason", FormatRupees(c.OutstandingP()), c.CN)
		}
		if err := needNote(e, "releasing goods with freight still owed"); err != nil {
			return err
		}
	} else {
		e.ReleaseUnpaid = false
	}
	c.Status, c.DeliveredOn, c.Delivered, c.Receiver, c.lastOn = StatusDelivered, e.On, e.Articles, e.Receiver, e.On
	c.Released, c.ReleaseNote = e.ReleaseUnpaid, clean(e.Note)
	return nil
}

func (s *State) applyCollect(e *Entry) error {
	c, err := s.live(e.CN)
	if err != nil {
		return err
	}
	if c.Booking.Mode != ModeToPay {
		return fmt.Errorf("booking %s is paid freight, collected at booking; there is nothing to collect at the destination", c.CN)
	}
	if c.Status != StatusArrived && c.Status != StatusDelivered {
		return fmt.Errorf("booking %s is %s; to-pay freight is collected at the destination branch after the goods arrive", c.CN, c.Status)
	}
	if e.AmountP <= 0 {
		return errors.New("the amount collected must be more than zero")
	}
	if out := c.OutstandingP(); e.AmountP > out {
		return fmt.Errorf("%s is more than the %s still due on %s", FormatRupees(e.AmountP), FormatRupees(max(out, 0)), c.CN)
	}
	if err := notBefore(e.On, c.ArrivedOn, "the arrival date"); err != nil {
		return err
	}
	e.Note = clean(e.Note)
	c.Collections = append(c.Collections, Collection{Seq: e.Seq, On: e.On, AmountP: e.AmountP, Branch: c.Booking.Destination, Note: e.Note})
	c.CollectedP += e.AmountP
	c.lastOn = maxDate(c.lastOn, e.On)
	return nil
}

func maxDate(a, b string) string {
	if a > b {
		return a
	}
	return b
}
