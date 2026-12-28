package register

import (
	"sort"
	"strconv"
	"time"
)

var itoa = strconv.Itoa

// Where an outstanding to-pay amount sits, from the destination branch's side.
const (
	WhereReleased  = "released-unpaid" // goods handed over, freight still owed: the worst case
	WhereGodown    = "at-destination"  // in the destination godown: collect before delivery
	WhereOnTheRoad = "not-yet-arrived" // booked, loaded or in transit: not yet collectable
	WhereDelivered = "delivered-paid"  // (not outstanding; used for over-collection)
)

// OutstandingRow is one to-pay consignment with freight still to collect, or
// with more collected than is now due.
type OutstandingRow struct {
	CN           string   `json:"cn"`
	LRNo         string   `json:"lrNo"`
	Origin       string   `json:"origin"`
	Destination  string   `json:"destination"`
	Consignor    string   `json:"consignor"`
	Consignee    string   `json:"consignee"`
	Status       string   `json:"status"`
	Where        string   `json:"where"`
	Trip         string   `json:"trip"`
	BookedOn     string   `json:"bookedOn"`
	ArrivedOn    string   `json:"arrivedOn"`
	DaysWaiting  int      `json:"daysWaiting"` // since arrival if arrived, else since booking
	DueP         int64    `json:"dueP"`
	CollectedP   int64    `json:"collectedP"`
	OutstandingP int64    `json:"outstandingP"`
	Flags        []string `json:"flags"`
}

// BranchTotal is the to-pay position of one destination branch.
type BranchTotal struct {
	Branch       string `json:"branch"`
	Name         string `json:"name"`
	Count        int    `json:"count"`
	OutstandingP int64  `json:"outstandingP"`
	ReleasedP    int64  `json:"releasedP"`
	GodownP      int64  `json:"godownP"`
	OnTheRoadP   int64  `json:"onTheRoadP"`
}

// Outstanding is the outstanding-to-pay register.
type Outstanding struct {
	AsOf string `json:"asOf"`
	// Checked is every live to-pay consignment the register looked at, so an
	// empty list is evidence, not silence.
	Checked      int              `json:"checked"`
	PaidInFull   int              `json:"paidInFull"`
	Rows         []OutstandingRow `json:"rows"`
	Over         []OutstandingRow `json:"over"` // collected more than is now due
	Branches     []BranchTotal    `json:"branches"`
	OutstandingP int64            `json:"outstandingP"`
}

func daysBetween(from, to string) int {
	a, errA := time.Parse(dateLayout, from)
	b, errB := time.Parse(dateLayout, to)
	if errA != nil || errB != nil {
		return 0
	}
	return int(b.Sub(a).Hours() / 24)
}

func flagsFor(c *Consignment) []string {
	flags := []string{}
	if c.Released {
		flags = append(flags, "Delivered with freight still owed: "+c.ReleaseNote)
	}
	if n := c.Short(); n > 0 {
		flags = append(flags, "Arrived short: "+itoa(c.Received)+" of "+itoa(c.Booking.Articles)+" articles counted in")
	}
	if c.DeliveredOn != "" && c.Delivered < c.Received {
		flags = append(flags, "Part delivered: "+itoa(c.Delivered)+" of "+itoa(c.Received)+" articles")
	}
	if len(c.Corrections) > 0 {
		flags = append(flags, "Corrected "+itoa(len(c.Corrections))+" time(s) since booking")
	}
	return flags
}

func whereOf(c *Consignment) string {
	switch c.Status {
	case StatusDelivered:
		if c.OutstandingP() > 0 {
			return WhereReleased
		}
		return WhereDelivered
	case StatusArrived:
		return WhereGodown
	}
	return WhereOnTheRoad
}

// OutstandingToPay lists every to-pay consignment, at the destination branch
// given (or every branch when it is empty), whose freight is not collected in
// full. Goods released with freight still owed come first, then the oldest.
func (s *State) OutstandingToPay(destination, today string) Outstanding {
	out := Outstanding{AsOf: today, Rows: []OutstandingRow{}, Over: []OutstandingRow{}, Branches: []BranchTotal{}}
	totals := map[string]*BranchTotal{}
	for _, b := range s.Branches {
		if destination == "" || b.Code == destination {
			totals[b.Code] = &BranchTotal{Branch: b.Code, Name: b.Name}
		}
	}
	for _, c := range s.Consignments {
		if c.Booking.Mode != ModeToPay || c.Status == StatusCancelled {
			continue
		}
		if destination != "" && c.Booking.Destination != destination {
			continue
		}
		out.Checked++
		o := c.OutstandingP()
		if o == 0 {
			out.PaidInFull++
			continue
		}
		since := c.BookedOn
		if c.ArrivedOn != "" {
			since = c.ArrivedOn
		}
		row := OutstandingRow{CN: c.CN, LRNo: c.Booking.LRNo, Origin: c.Booking.Origin, Destination: c.Booking.Destination,
			Consignor: c.Booking.Consignor, Consignee: c.Booking.Consignee, Status: c.Status, Where: whereOf(c), Trip: c.Trip,
			BookedOn: c.BookedOn, ArrivedOn: c.ArrivedOn, DaysWaiting: daysBetween(since, today),
			DueP: c.DueP(), CollectedP: c.CollectedP, OutstandingP: o, Flags: flagsFor(c)}
		if o < 0 {
			row.Flags = append(row.Flags, "Collected "+FormatRupees(-o)+" more than is now due: refund it, or correct the freight")
			out.Over = append(out.Over, row)
			continue
		}
		out.Rows = append(out.Rows, row)
		out.OutstandingP += o
		t := totals[row.Destination]
		t.Count++
		t.OutstandingP += o
		switch row.Where {
		case WhereReleased:
			t.ReleasedP += o
		case WhereGodown:
			t.GodownP += o
		default:
			t.OnTheRoadP += o
		}
	}
	rank := map[string]int{WhereReleased: 0, WhereGodown: 1, WhereOnTheRoad: 2}
	sort.SliceStable(out.Rows, func(i, j int) bool {
		a, b := out.Rows[i], out.Rows[j]
		if rank[a.Where] != rank[b.Where] {
			return rank[a.Where] < rank[b.Where]
		}
		if a.DaysWaiting != b.DaysWaiting {
			return a.DaysWaiting > b.DaysWaiting
		}
		return a.CN < b.CN
	})
	for _, b := range s.Branches {
		if t, ok := totals[b.Code]; ok {
			out.Branches = append(out.Branches, *t)
		}
	}
	return out
}

// RegisterRow is one booking in a branch's booking register.
type RegisterRow struct {
	CN          string   `json:"cn"`
	LRNo        string   `json:"lrNo"`
	BookedOn    string   `json:"bookedOn"`
	Destination string   `json:"destination"`
	Consignor   string   `json:"consignor"`
	Consignee   string   `json:"consignee"`
	Goods       string   `json:"goods"`
	Articles    int      `json:"articles"`
	WeightG     int64    `json:"weightG"`
	Mode        string   `json:"mode"`
	FreightP    int64    `json:"freightP"`
	Status      string   `json:"status"`
	Trip        string   `json:"trip"`
	Corrected   bool     `json:"corrected"`
	Flags       []string `json:"flags"`
}

// CollectedRow is one to-pay collection taken at the branch in the period.
type CollectedRow struct {
	CN        string `json:"cn"`
	On        string `json:"on"`
	Consignee string `json:"consignee"`
	Origin    string `json:"origin"`
	AmountP   int64  `json:"amountP"`
	Note      string `json:"note"`
}

// BranchRegister is what one branch booked in a period, and what it took in
// to-pay freight as a destination in the same period.
type BranchRegister struct {
	Branch     string         `json:"branch"`
	Name       string         `json:"name"`
	From       string         `json:"from"`
	To         string         `json:"to"`
	Rows       []RegisterRow  `json:"rows"`
	Bookings   int            `json:"bookings"`
	Articles   int            `json:"articles"`
	WeightG    int64          `json:"weightG"`
	PaidP      int64          `json:"paidP"`  // paid freight taken at this counter at booking
	ToPayP     int64          `json:"toPayP"` // to-pay freight raised here, to be collected elsewhere
	Cancelled  int            `json:"cancelled"`
	CancelledP int64          `json:"cancelledP"`
	Collected  []CollectedRow `json:"collected"`
	// CollectedP is to-pay freight collected at this branch, as destination, in the period.
	CollectedP int64 `json:"collectedP"`
	// OutstandingP is to-pay freight due at this branch today, whatever the period.
	OutstandingP int64 `json:"outstandingP"`
}

// BranchBookingRegister builds a branch's register for bookings dated from
// to to, inclusive. Each booking is shown with its particulars as last
// corrected, so a correction recorded late gives the same totals as one
// recorded at once, and a corrected row is marked.
func (s *State) BranchBookingRegister(branch, from, to, today string) BranchRegister {
	name := ""
	if b, ok := s.branch[branch]; ok {
		name = b.Name
	}
	out := BranchRegister{Branch: branch, Name: name, From: from, To: to, Rows: []RegisterRow{}, Collected: []CollectedRow{}}
	for _, c := range s.Consignments {
		b := c.Booking
		if b.Origin == branch && c.BookedOn >= from && c.BookedOn <= to {
			out.Rows = append(out.Rows, RegisterRow{CN: c.CN, LRNo: b.LRNo, BookedOn: c.BookedOn, Destination: b.Destination,
				Consignor: b.Consignor, Consignee: b.Consignee, Goods: b.Goods, Articles: b.Articles, WeightG: b.WeightG,
				Mode: b.Mode, FreightP: b.FreightP, Status: c.Status, Trip: c.Trip, Corrected: len(c.Corrections) > 0, Flags: flagsFor(c)})
			if c.Status == StatusCancelled {
				out.Cancelled++
				out.CancelledP += b.FreightP
			} else {
				out.Bookings++
				out.Articles += b.Articles
				out.WeightG += b.WeightG
				if b.Mode == ModePaid {
					out.PaidP += b.FreightP
				} else {
					out.ToPayP += b.FreightP
				}
			}
		}
		if b.Destination == branch {
			for _, col := range c.Collections {
				if col.On >= from && col.On <= to {
					out.Collected = append(out.Collected, CollectedRow{CN: c.CN, On: col.On, Consignee: b.Consignee, Origin: b.Origin, AmountP: col.AmountP, Note: col.Note})
					out.CollectedP += col.AmountP
				}
			}
		}
	}
	sort.SliceStable(out.Collected, func(i, j int) bool { return out.Collected[i].On < out.Collected[j].On })
	out.OutstandingP = s.OutstandingToPay(branch, today).OutstandingP
	return out
}

// SheetRow is one consignment on a loading sheet.
type SheetRow struct {
	CN        string `json:"cn"`
	LRNo      string `json:"lrNo"`
	Consignor string `json:"consignor"`
	Consignee string `json:"consignee"`
	Goods     string `json:"goods"`
	Packing   string `json:"packing"`
	Articles  int    `json:"articles"`
	WeightG   int64  `json:"weightG"`
	Mode      string `json:"mode"`
	ToPayP    int64  `json:"toPayP"`
	PaidP     int64  `json:"paidP"`
	Received  *int   `json:"received"` // nil until the truck arrives
	Short     int    `json:"short"`
	// AtDispatch is the booking as it stood when the truck left, given only
	// when a correction since then changed it: the paper challan reads this.
	AtDispatch *Booking `json:"atDispatch,omitempty"`
}

// LoadingSheet is the trip challan: what is on one truck, and what the
// destination branch is to collect when it gets there.
type LoadingSheet struct {
	Trip      Trip       `json:"trip"`
	FromName  string     `json:"fromName"`
	ToName    string     `json:"toName"`
	Status    string     `json:"status"`
	Rows      []SheetRow `json:"rows"`
	Articles  int        `json:"articles"`
	WeightG   int64      `json:"weightG"`
	ToPayP    int64      `json:"toPayP"`
	PaidP     int64      `json:"paidP"`
	Received  int        `json:"received"`
	ShortRows int        `json:"shortRows"`
	// CorrectedRows counts consignments corrected after dispatch.
	CorrectedRows int `json:"correctedRows"`
}

// Sheet builds the loading sheet for a trip.
func (s *State) Sheet(no string) (LoadingSheet, bool) {
	t, ok := s.trips[no]
	if !ok {
		return LoadingSheet{}, false
	}
	out := LoadingSheet{Trip: *t, FromName: s.branch[t.Info.From].Name, ToName: s.branch[t.Info.To].Name, Status: "open", Rows: []SheetRow{}}
	out.Trip.CNs = append([]string{}, t.CNs...)
	switch {
	case t.ArrivedOn != "":
		out.Status = "arrived"
	case t.DispatchedOn != "":
		out.Status = "in-transit"
	}
	for _, cn := range t.CNs {
		c := s.cons[cn]
		b := c.Booking
		row := SheetRow{CN: cn, LRNo: b.LRNo, Consignor: b.Consignor, Consignee: b.Consignee, Goods: b.Goods, Packing: b.Packing,
			Articles: b.Articles, WeightG: b.WeightG, Mode: b.Mode}
		if b.Mode == ModeToPay {
			row.ToPayP = b.FreightP
		} else {
			row.PaidP = b.FreightP
		}
		if c.atDispatch != nil && *c.atDispatch != b {
			snap := *c.atDispatch
			row.AtDispatch = &snap
			out.CorrectedRows++
		}
		if t.ArrivedOn != "" {
			n := c.Received
			row.Received = &n
			row.Short = c.Short()
			out.Received += n
			if row.Short > 0 {
				out.ShortRows++
			}
		}
		out.Rows = append(out.Rows, row)
		out.Articles += row.Articles
		out.WeightG += row.WeightG
		out.ToPayP += row.ToPayP
		out.PaidP += row.PaidP
	}
	return out, true
}
