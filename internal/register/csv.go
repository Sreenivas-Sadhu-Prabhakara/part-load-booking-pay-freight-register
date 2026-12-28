package register

import (
	"encoding/csv"
	"fmt"
	"io"
	"strings"
)

// Every export layout this tool writes lives in this one file. None of them is
// a form prescribed by any authority: they are this tool's own working
// layouts, and the first line of each file says so.
const layoutNotice = "Part-load booking register - this tool's own working layout, not a prescribed form"

// rupees prints paise as a plain decimal a spreadsheet reads as a number.
func rupees(p int64) string {
	sign := ""
	if p < 0 {
		sign, p = "-", -p
	}
	return fmt.Sprintf("%s%d.%02d", sign, p/100, p%100)
}

func kg(g int64) string { return fmt.Sprintf("%d.%03d", g/1000, g%1000) }

// safe stops a typed party name that starts with =, +, - or @ from being run
// as a formula when the file is opened in a spreadsheet.
func safe(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// WriteOutstandingCSV writes the outstanding-to-pay register.
func WriteOutstandingCSV(w io.Writer, o Outstanding) error {
	cw := csv.NewWriter(w)
	rows := [][]string{
		{layoutNotice},
		{"Outstanding to-pay freight as of " + o.AsOf, fmt.Sprintf("%d to-pay consignments checked", o.Checked), fmt.Sprintf("%d collected in full", o.PaidInFull)},
		{"Booking no", "LR no", "From", "To", "Consignor", "Consignee", "Where", "Status", "Trip", "Booked on", "Arrived on", "Days waiting", "Due (Rs)", "Collected (Rs)", "Outstanding (Rs)", "Flags"},
	}
	for _, list := range [][]OutstandingRow{o.Rows, o.Over} {
		for _, r := range list {
			rows = append(rows, []string{r.CN, safe(r.LRNo), r.Origin, r.Destination, safe(r.Consignor), safe(r.Consignee), r.Where, r.Status, r.Trip,
				r.BookedOn, r.ArrivedOn, itoa(r.DaysWaiting), rupees(r.DueP), rupees(r.CollectedP), rupees(r.OutstandingP), safe(strings.Join(r.Flags, "; "))})
		}
	}
	rows = append(rows, []string{"Total outstanding", "", "", "", "", "", "", "", "", "", "", "", "", "", rupees(o.OutstandingP), ""})
	if err := cw.WriteAll(rows); err != nil {
		return err
	}
	return cw.Error()
}

// WriteBranchRegisterCSV writes one branch's booking register for a period.
func WriteBranchRegisterCSV(w io.Writer, r BranchRegister) error {
	cw := csv.NewWriter(w)
	rows := [][]string{
		{layoutNotice},
		{"Booking register of " + r.Branch + " " + r.Name, "from " + r.From, "to " + r.To},
		{"Booking no", "LR no", "Booked on", "To", "Consignor", "Consignee", "Goods", "Articles", "Weight (kg)", "Paid or to-pay", "Freight (Rs)", "Status", "Trip", "Corrected", "Flags"},
	}
	for _, x := range r.Rows {
		corrected := ""
		if x.Corrected {
			corrected = "yes"
		}
		rows = append(rows, []string{x.CN, safe(x.LRNo), x.BookedOn, x.Destination, safe(x.Consignor), safe(x.Consignee), safe(x.Goods),
			itoa(x.Articles), kg(x.WeightG), x.Mode, rupees(x.FreightP), x.Status, x.Trip, corrected, safe(strings.Join(x.Flags, "; "))})
	}
	rows = append(rows,
		[]string{"Bookings (not cancelled)", itoa(r.Bookings)},
		[]string{"Articles", itoa(r.Articles)},
		[]string{"Weight (kg)", kg(r.WeightG)},
		[]string{"Paid freight taken at booking (Rs)", rupees(r.PaidP)},
		[]string{"To-pay freight raised (Rs)", rupees(r.ToPayP)},
		[]string{"Cancelled bookings, freight not counted", itoa(r.Cancelled), rupees(r.CancelledP)},
		[]string{"To-pay collected here as destination in the period (Rs)", rupees(r.CollectedP)},
		[]string{"To-pay outstanding here today (Rs)", rupees(r.OutstandingP)},
	)
	for _, c := range r.Collected {
		rows = append(rows, []string{"collected", c.CN, c.On, c.Origin, safe(c.Consignee), rupees(c.AmountP), safe(c.Note)})
	}
	if err := cw.WriteAll(rows); err != nil {
		return err
	}
	return cw.Error()
}
