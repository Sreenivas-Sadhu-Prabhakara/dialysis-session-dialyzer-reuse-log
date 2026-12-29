package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/dialysis-session-dialyzer-reuse-log/internal/dialysis"
)

func clock() time.Time { return time.Date(2026, 12, 20, 9, 0, 0, 0, time.Local) }

func newTestServer(t *testing.T, path string) *Server {
	t.Helper()
	store, err := OpenStore(path)
	if err != nil {
		t.Fatal(err)
	}
	ui, _ := fs.Sub(webFiles, "web")
	return NewServer(store, ui, clock)
}

func call(t *testing.T, s *Server, method, path, body string) (int, map[string]any, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out, rec.Body.String()
}

func must(t *testing.T, s *Server, method, path, body string) map[string]any {
	t.Helper()
	code, out, raw := call(t, s, method, path, body)
	if code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, code, raw)
	}
	return out
}

func TestWholeJourneyOverHTTP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.json")
	s := newTestServer(t, path)
	if code, _, _ := call(t, s, "POST", "/api/dialyzer", `{"patientId":"P001","model":"F6"}`); code != http.StatusBadRequest {
		t.Fatal("a dialyzer was labelled before any limit was set")
	}
	must(t, s, "PUT", "/api/settings", `{"centreName":"","maxUses":"2","maxUsesSource":"our policy","minTcvPercent":"","tcvSource":"","ktvMin":"1.20","ktvSource":"KDOQI","kit":[]}`)
	must(t, s, "POST", "/api/patient", `{"name":"Asha Rao","scheme":"pmjay","beneficiaryId":"B-1"}`)
	must(t, s, "POST", "/api/dialyzer", `{"patientId":"P001","model":"F6","labelledOn":"2026-12-01"}`)
	session := `{"date":"2026-12-%s","patientId":"P001","dialyzerId":"D0001","preWeight":"73.0","postWeight":"70.0","ufGoal":"3,000","preBp":"150/90","postBp":"130/80","minutes":"240","preUrea":"70","postUrea":"21"}`
	first := must(t, s, "POST", "/api/session", strings.Replace(session, "%s", "02", 1))
	if first["ktv100"].(float64) != 144 {
		t.Fatalf("Kt/V over HTTP = %v", first["ktv100"])
	}
	must(t, s, "POST", "/api/session", strings.Replace(session, "%s", "04", 1))
	code, out, _ := call(t, s, "POST", "/api/session", strings.Replace(session, "%s", "06", 1))
	if code != http.StatusConflict || out["stop"] == nil {
		t.Fatalf("third use of a two-use dialyzer: %d %v", code, out)
	}
	check := must(t, s, "GET", "/api/check?patient=P001&dialyzer=D0001&date=2026-12-06", "")
	if check["ok"].(bool) {
		t.Fatal("the pre-use check said OK at the limit")
	}

	// Restart: everything is still there.
	s = newTestServer(t, path)
	claim := must(t, s, "GET", "/api/claim?month=2026-12&scheme=pmjay", "")
	if claim["sessions"].(float64) != 2 || claim["complete"].(bool) {
		t.Fatalf("after restart: %v", claim)
	}
	req := httptest.NewRequest("GET", "/api/claim.csv?month=2026-12&scheme=pmjay", nil)
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if cd := rec.Header().Get("Content-Disposition"); !strings.Contains(cd, "claim-summary-pmjay-2026-12.csv") || strings.Contains(cd, "Asha") {
		t.Fatalf("export file name %q", cd)
	}
	if code, _, _ := call(t, s, "GET", "/api/claim?month=2026-12&scheme=Every+scheme", ""); code != http.StatusBadRequest {
		t.Fatal("an unknown scheme label was accepted as a scheme")
	}
	if code, _, _ := call(t, s, "POST", "/api/patient", `{"name":"X","scheme":"pmjay","extra":1}`); code != http.StatusBadRequest {
		t.Fatal("an unknown field was accepted")
	}
}

func TestDataFileIsOwnerOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.json")
	s := newTestServer(t, path)
	must(t, s, "POST", "/api/patient", `{"name":"Asha Rao","scheme":"pmjay"}`)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("data file mode %v %v", info.Mode().Perm(), err)
	}
}

func TestDamagedDataFilesAreRefused(t *testing.T) {
	for name, content := range map[string]string{"empty": "", "cut off": `{"format":"dialysis-session-log-v1","patients":[{"id":"P0`, "not ours": `{}`, "null": "null"} {
		path := filepath.Join(t.TempDir(), "log.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := OpenStore(path); err == nil {
			t.Errorf("%s data file opened as a register", name)
		}
	}
}

func TestFailedWriteChangesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	s, err := OpenStore(filepath.Join(dir, "log.json"))
	if err != nil {
		t.Fatal(err)
	}
	name := func() (n string) { s.Read(func(r *dialysis.Register) { n = r.Settings.CentreName }); return }
	rename := func(to string, fail error) error {
		return s.Write(func(r *dialysis.Register) error { r.Settings.CentreName = to; return fail })
	}
	if err := rename("Good", nil); err != nil {
		t.Fatal(err)
	}
	if err := rename("Rejected", errors.New("no")); err == nil || name() != "Good" {
		t.Fatalf("a rejected edit left %q in memory", name())
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, nil, 0o600); err != nil { // the folder is now a file, so every save fails
		t.Fatal(err)
	}
	if err := rename("Unsaved", nil); err == nil || name() != "Good" {
		t.Fatalf("a failed save left %q in memory", name())
	}
}
