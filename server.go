package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/part-load-booking-pay-freight-register/internal/register"
)

const maxBodyBytes = 1 << 20

// Server wires the local interface and the JSON API over one Store. All of it
// is same-origin on the loopback address; there is no outbound request.
type Server struct {
	store *Store
	ui    fs.FS
	now   func() time.Time
	mux   *http.ServeMux
}

// NewServer builds the router. now is the clock "today" is read from at the
// moment of each request, never cached.
func NewServer(store *Store, ui fs.FS, now func() time.Time) *Server {
	s := &Server{store: store, ui: ui, now: now, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/log", s.handleLog)
	s.mux.HandleFunc("GET /api/outstanding", s.handleOutstanding)
	s.mux.HandleFunc("GET /api/outstanding.csv", s.handleOutstanding)
	s.mux.HandleFunc("GET /api/register", s.handleRegister)
	s.mux.HandleFunc("GET /api/register.csv", s.handleRegister)
	s.mux.HandleFunc("GET /api/sheet", s.handleSheet)
	s.mux.HandleFunc("POST /api/entry", s.handleEntry)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) today() string { return s.now().Format("2006-01-02") }

// replayed gives the book's state and its health. A broken chain or a replay
// error is reported with the state, never hidden behind an empty one.
type health struct {
	Chain       register.ChainCheck `json:"chain"`
	ReplayError string              `json:"replayError"`
}

func (s *Server) replayed() (*register.State, health) {
	var st *register.State
	var h health
	s.store.Read(func(l *register.Log) {
		h.Chain = register.VerifyChain(l.Entries)
		var err error
		st, err = l.Replay()
		if err != nil {
			h.ReplayError = err.Error()
		}
	})
	return st, h
}

// ok refuses an export from a book that fails its checks: a file that looks
// like a clean register must not leave the machine from a damaged one.
func (h health) ok(w http.ResponseWriter) bool {
	switch {
	case !h.Chain.OK:
		writeError(w, http.StatusConflict, fmt.Errorf("not exported: the register fails its integrity check (%s)", h.Chain.Reason))
	case h.ReplayError != "":
		writeError(w, http.StatusConflict, fmt.Errorf("not exported: the register does not replay cleanly (%s)", h.ReplayError))
	default:
		return true
	}
	return false
}

type consignmentView struct {
	*register.Consignment
	DueP         int64 `json:"dueP"`
	OutstandingP int64 `json:"outstandingP"`
	Short        int   `json:"short"`
}

type stateResponse struct {
	Today        string            `json:"today"`
	DataFile     string            `json:"dataFile"`
	Health       health            `json:"health"`
	Branches     []register.Branch `json:"branches"`
	Consignments []consignmentView `json:"consignments"`
	Trips        []*register.Trip  `json:"trips"`
	Entries      int               `json:"entries"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	st, h := s.replayed()
	out := stateResponse{Today: s.today(), DataFile: s.store.Path(), Health: h,
		Branches: append([]register.Branch{}, st.Branches...), Consignments: []consignmentView{}, Trips: append([]*register.Trip{}, st.Trips...)}
	for _, c := range st.Consignments {
		out.Consignments = append(out.Consignments, consignmentView{Consignment: c, DueP: c.DueP(), OutstandingP: c.OutstandingP(), Short: c.Short()})
	}
	s.store.Read(func(l *register.Log) { out.Entries = len(l.Entries) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	var entries []register.Entry
	s.store.Read(func(l *register.Log) { entries = append([]register.Entry{}, l.Entries...) })
	writeJSON(w, http.StatusOK, map[string]any{"entries": entries, "chain": register.VerifyChain(entries)})
}

// branchParam reads a branch code and refuses one that is not on the register,
// so a stray value never produces an empty report that reads as "nothing due".
func branchParam(r *http.Request, st *register.State, required bool) (string, error) {
	code := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("branch")))
	if code == "" {
		if required {
			return "", errors.New("choose a branch")
		}
		return "", nil
	}
	if _, ok := st.Branch(code); !ok {
		return "", fmt.Errorf("branch %q is not on the register", code)
	}
	return code, nil
}

func (s *Server) handleOutstanding(w http.ResponseWriter, r *http.Request) {
	st, h := s.replayed()
	branch, err := branchParam(r, st, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	o := st.OutstandingToPay(branch, s.today())
	if strings.HasSuffix(r.URL.Path, ".csv") {
		if !h.ok(w) {
			return
		}
		csvHeaders(w, "outstanding-to-pay.csv")
		_ = register.WriteOutstandingCSV(w, o)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": o, "health": h})
}

func dateParam(r *http.Request, key string) (string, error) {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return "", fmt.Errorf("%s date %q is not a date (YYYY-MM-DD)", key, v)
	}
	return v, nil
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	st, h := s.replayed()
	branch, err := branchParam(r, st, true)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	from, err := dateParam(r, "from")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	to, err := dateParam(r, "to")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if to < from {
		writeError(w, http.StatusBadRequest, fmt.Errorf("the period ends on %s, before it starts on %s", to, from))
		return
	}
	reg := st.BranchBookingRegister(branch, from, to, s.today())
	if strings.HasSuffix(r.URL.Path, ".csv") {
		if !h.ok(w) {
			return
		}
		csvHeaders(w, "branch-booking-register.csv")
		_ = register.WriteBranchRegisterCSV(w, reg)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"report": reg, "health": h})
}

func (s *Server) handleSheet(w http.ResponseWriter, r *http.Request) {
	st, h := s.replayed()
	sheet, ok := st.Sheet(strings.TrimSpace(r.URL.Query().Get("trip")))
	if !ok {
		writeError(w, http.StatusNotFound, fmt.Errorf("trip %q is not on the register", r.URL.Query().Get("trip")))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"sheet": sheet, "health": h})
}

// entryRequest is what the form sends. Amounts and weights arrive as the text
// the person typed and are parsed here, in one place, strictly.
type entryRequest struct {
	Kind          string              `json:"kind"`
	On            string              `json:"on"`
	CN            string              `json:"cn"`
	Trip          string              `json:"trip"`
	Branch        *register.Branch    `json:"branch"`
	Booking       *bookingRequest     `json:"booking"`
	TripInfo      *register.TripInfo  `json:"tripInfo"`
	Received      []register.Received `json:"received"`
	Articles      int                 `json:"articles"`
	Receiver      string              `json:"receiver"`
	ReleaseUnpaid bool                `json:"releaseUnpaid"`
	Amount        string              `json:"amount"`
	Note          string              `json:"note"`
}

type bookingRequest struct {
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	LRNo        string `json:"lrNo"`
	Consignor   string `json:"consignor"`
	Consignee   string `json:"consignee"`
	Goods       string `json:"goods"`
	Packing     string `json:"packing"`
	Articles    int    `json:"articles"`
	Weight      string `json:"weight"`
	Mode        string `json:"mode"`
	Freight     string `json:"freight"`
	Declared    string `json:"declared"`
}

func (b *bookingRequest) parse() (*register.Booking, error) {
	weight, err := register.ParseKg(b.Weight, "weight (kg)")
	if err != nil {
		return nil, err
	}
	freight, err := register.ParseRupees(b.Freight, "freight")
	if err != nil {
		return nil, err
	}
	var declared int64
	if strings.TrimSpace(b.Declared) != "" {
		if declared, err = register.ParseRupees(b.Declared, "declared value"); err != nil {
			return nil, err
		}
	}
	return &register.Booking{Origin: b.Origin, Destination: b.Destination, LRNo: b.LRNo, Consignor: b.Consignor, Consignee: b.Consignee,
		Goods: b.Goods, Packing: b.Packing, Articles: b.Articles, WeightG: weight, Mode: b.Mode, FreightP: freight, DeclaredP: declared}, nil
}

func (in entryRequest) toEntry() (register.Entry, error) {
	e := register.Entry{Kind: strings.TrimSpace(in.Kind), On: strings.TrimSpace(in.On), CN: strings.TrimSpace(in.CN), Trip: strings.TrimSpace(in.Trip),
		Branch: in.Branch, TripInfo: in.TripInfo, Received: in.Received, Articles: in.Articles, Receiver: in.Receiver,
		ReleaseUnpaid: in.ReleaseUnpaid, Note: in.Note}
	if in.Booking != nil {
		b, err := in.Booking.parse()
		if err != nil {
			return e, err
		}
		e.Booking = b
	}
	if e.Kind == register.KindCollect {
		amount, err := register.ParseRupees(in.Amount, "amount collected")
		if err != nil {
			return e, err
		}
		e.AmountP = amount
	}
	return e, nil
}

func (s *Server) handleEntry(w http.ResponseWriter, r *http.Request) {
	var in entryRequest
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("could not read the request: %w", err))
		return
	}
	e, err := in.toEntry()
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	saved, err := s.store.Append(e, s.now())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func csvHeaders(w http.ResponseWriter, name string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(true)
	_ = enc.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
