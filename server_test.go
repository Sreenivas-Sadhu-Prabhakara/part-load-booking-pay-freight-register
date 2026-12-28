package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

type client struct {
	t   *testing.T
	srv *httptest.Server
}

func newClient(t *testing.T) (*client, string) {
	path := filepath.Join(t.TempDir(), "data.json")
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	clock := func() time.Time { return time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local) }
	ui := fstest.MapFS{"index.html": {Data: []byte("<!DOCTYPE html>")}}
	srv := httptest.NewServer(NewServer(store, ui, clock))
	t.Cleanup(srv.Close)
	return &client{t: t, srv: srv}, path
}

func (c *client) do(method, path, body string) (int, map[string]any, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out, string(raw)
}

func (c *client) post(body string) map[string]any {
	c.t.Helper()
	code, out, raw := c.do("POST", "/api/entry", body)
	if code != 200 {
		c.t.Fatalf("POST %s: %d %s", body, code, raw)
	}
	return out
}

func (c *client) refused(body, want string) {
	c.t.Helper()
	code, out, raw := c.do("POST", "/api/entry", body)
	if code == 200 || !strings.Contains(out["error"].(string), want) {
		c.t.Fatalf("POST %s: %d %s; want refusal %q", body, code, raw, want)
	}
}

func TestWholeJourneyThroughTheAPI(t *testing.T) {
	c, _ := newClient(t)
	c.post(`{"kind":"branch","on":"2026-12-01","branch":{"code":"PUN","name":"Pune"}}`)
	c.post(`{"kind":"branch","on":"2026-12-01","branch":{"code":"NGP","name":"Nagpur"}}`)
	c.refused(`{"kind":"book","on":"2026-12-18","booking":{"origin":"PUN","destination":"NGP","consignor":"A","consignee":"B","articles":2,"weight":"40","mode":"topay","freight":"1,5"}}`, "a comma can only separate thousands")
	c.refused(`{"kind":"book","on":"2026-12-21","booking":{"origin":"PUN","destination":"NGP","consignor":"A","consignee":"B","articles":2,"weight":"40","mode":"topay","freight":"1,500"}}`, "after today")
	c.refused(`{"kind":"book","on":"2026-12-18","extra":1}`, "could not read")
	cn := c.post(`{"kind":"book","on":"2026-12-18","booking":{"origin":"PUN","destination":"NGP","consignor":"A","consignee":"B","articles":2,"weight":"1,250.5","mode":"topay","freight":"1,00,000"}}`)["cn"].(string)
	trip := c.post(`{"kind":"trip","on":"2026-12-18","tripInfo":{"from":"PUN","to":"NGP","vehicle":"MH12AB1234","driver":"S"}}`)["trip"].(string)
	c.post(`{"kind":"load","on":"2026-12-18","trip":"` + trip + `","cn":"` + cn + `"}`)
	c.post(`{"kind":"dispatch","on":"2026-12-18","trip":"` + trip + `"}`)
	c.post(`{"kind":"arrive","on":"2026-12-19","trip":"` + trip + `","received":[{"cn":"` + cn + `","articles":2}]}`)
	c.post(`{"kind":"collect","on":"2026-12-19","cn":"` + cn + `","amount":"60,000"}`)

	_, out, _ := c.do("GET", "/api/outstanding?branch=NGP", "")
	rep := out["report"].(map[string]any)
	if rep["outstandingP"].(float64) != 4000000 || rep["checked"].(float64) != 1 {
		t.Fatalf("outstanding: %v", rep)
	}
	code, _, csv := c.do("GET", "/api/outstanding.csv", "")
	if code != 200 || !strings.Contains(csv, "40000.00") {
		t.Fatalf("csv %d %s", code, csv)
	}
	_, out, _ = c.do("GET", "/api/sheet?trip="+trip, "")
	if out["sheet"].(map[string]any)["weightG"].(float64) != 1250500 {
		t.Fatalf("sheet: %v", out)
	}
	_, out, _ = c.do("GET", "/api/register?branch=PUN&from=2026-12-01&to=2026-12-31", "")
	if out["report"].(map[string]any)["toPayP"].(float64) != 10000000 {
		t.Fatalf("register: %v", out)
	}
}

func TestUnknownBranchOrBadPeriodIsAnErrorNotAnEmptyReport(t *testing.T) {
	c, _ := newClient(t)
	c.post(`{"kind":"branch","on":"2026-12-01","branch":{"code":"PUN","name":"Pune"}}`)
	for _, path := range []string{
		"/api/outstanding?branch=Pune",
		"/api/register?branch=&from=2026-12-01&to=2026-12-31",
		"/api/register?branch=PUN&from=2026-12-31&to=2026-12-01",
		"/api/register?branch=PUN&from=1/12/2026&to=2026-12-31",
		"/api/sheet?trip=PUN/T0009",
	} {
		if code, _, raw := c.do("GET", path, ""); code < 400 {
			t.Errorf("%s answered %d %s", path, code, raw)
		}
	}
}

func TestExportIsRefusedFromABrokenBook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data.json")
	store, _ := OpenStore(path)
	now := time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local)
	srv := NewServer(store, fstest.MapFS{}, func() time.Time { return now })
	ts := httptest.NewServer(srv)
	defer ts.Close()
	c := &client{t: t, srv: ts}
	c.post(`{"kind":"branch","on":"2026-12-01","branch":{"code":"PUN","name":"Pune"}}`)
	raw, _ := os.ReadFile(path)
	broken := strings.Replace(string(raw), `"Pune"`, `"Poona"`, 1)
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ts2 := httptest.NewServer(NewServer(reopened, fstest.MapFS{}, func() time.Time { return now }))
	defer ts2.Close()
	c2 := &client{t: t, srv: ts2}
	if code, _, _ := c2.do("GET", "/api/outstanding.csv", ""); code != http.StatusConflict {
		t.Fatalf("export from broken book answered %d", code)
	}
	_, st, _ := c2.do("GET", "/api/state", "")
	if st["health"].(map[string]any)["chain"].(map[string]any)["ok"].(bool) {
		t.Fatal("state does not report the broken chain")
	}
	c2.refused(`{"kind":"branch","on":"2026-12-01","branch":{"code":"NGP","name":"Nagpur"}}`, "integrity check")
}

// The arrival screen must not fill each count in with the booked number: one
// click would then record a full arrival nobody counted, and a shortage would
// read as all clear. The server already refuses a missing count.
func TestArrivalCountsStartEmptyInTheInterface(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("web", "assets", "app.js"))
	if err != nil {
		t.Fatal(err)
	}
	js := string(raw)
	if strings.Contains(js, "inp.value = r.articles") || !strings.Contains(js, "for every consignment, 0 if none came off the truck") {
		t.Fatal("the counted-in boxes are filled in with the booked count, or an empty one is not refused")
	}
}
