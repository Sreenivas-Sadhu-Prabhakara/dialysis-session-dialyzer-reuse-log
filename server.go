package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/dialysis-session-dialyzer-reuse-log/internal/dialysis"
)

const maxBodyBytes = 1 << 20

// Server wires the local interface and the JSON API over one Store. All rules
// live in internal/dialysis; this file only reads requests and writes answers.
type Server struct {
	store *Store
	ui    fs.FS
	now   func() time.Time
	mux   *http.ServeMux
}

// NewServer builds the router. now is the clock, read afresh for every request.
func NewServer(store *Store, ui fs.FS, now func() time.Time) *Server {
	s := &Server{store: store, ui: ui, now: now, mux: http.NewServeMux()}
	s.mux.Handle("GET /", http.FileServerFS(ui))
	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/sessions", s.handleSessions)
	s.mux.HandleFunc("GET /api/check", s.handleCheck)
	s.mux.HandleFunc("GET /api/ktv", s.handleKtV)
	s.mux.HandleFunc("GET /api/claim", s.handleClaim)
	s.mux.HandleFunc("GET /api/claim.csv", s.handleClaimCSV)
	s.mux.HandleFunc("POST /api/patient", s.handlePatient)
	s.mux.HandleFunc("POST /api/dialyzer", s.handleDialyzer)
	s.mux.HandleFunc("POST /api/dialyzer/retire", s.handleRetire)
	s.mux.HandleFunc("POST /api/session", s.handleSession)
	s.mux.HandleFunc("POST /api/session/void", s.handleVoid)
	s.mux.HandleFunc("POST /api/item", s.handleItem)
	s.mux.HandleFunc("POST /api/move", s.handleMove)
	s.mux.HandleFunc("POST /api/rate", s.handleRate)
	s.mux.HandleFunc("PUT /api/settings", s.handleSettings)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

// ---------- reads ----------

type scheme struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// suggestion is a published figure the settings form offers to fill in. It
// is never applied by itself: the operator saves it as their own.
type suggestion struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

type stateResponse struct {
	Today       dialysis.Date             `json:"today"`
	DataFile    string                    `json:"dataFile"`
	Settings    dialysis.Settings         `json:"settings"`
	Patients    []dialysis.Patient        `json:"patients"`
	Dialyzers   []dialysis.DialyzerStatus `json:"dialyzers"`
	Stock       []dialysis.StockLine      `json:"stock"`
	Moves       []dialysis.Move           `json:"moves"`
	Rates       []dialysis.Rate           `json:"rates"`
	Changes     []dialysis.Change         `json:"changes"`
	Schemes     []scheme                  `json:"schemes"`
	Suggestions map[string]suggestion     `json:"suggestions"`
	KtVFormula  string                    `json:"ktvFormula"`
	Layout      string                    `json:"claimLayout"`
}

const pmndpSource = "PMNDP Operational Guidelines (MoHFW), PDF of 16 Jul 2026, pp. 14 and 46"

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{Today: dialysis.Date(s.now().Format("2006-01-02")), DataFile: s.store.Path(), KtVFormula: dialysis.KtVFormula, Layout: dialysis.ClaimLayout,
		Suggestions: map[string]suggestion{
			"maxUses": {"5", pmndpSource + ": \"not more than 05 times\" (p. 46); p. 14 says \"re-used up to maximum of 5 times\" — the stricter reading, 5 total uses, is offered"},
			"tcv":     {"80", pmndpSource + ": reuse \"till 80% of bundle volume\"; also the ANSI/AAMI RD47 criterion"},
			"ktv":     {"1.20", "KDOQI Hemodialysis Adequacy 2015 update (Am J Kidney Dis 2015;66:884–930): minimum delivered spKt/V 1.2 per session, thrice weekly; target 1.4"},
		}}
	for _, code := range dialysis.Schemes() {
		out.Schemes = append(out.Schemes, scheme{code, dialysis.SchemeLabel(code)})
	}
	s.store.Read(func(reg *dialysis.Register) {
		out.Settings = reg.Settings
		out.Patients = append([]dialysis.Patient{}, reg.Patients...)
		out.Dialyzers = reg.DialyzerStatuses()
		out.Stock = reg.Stock()
		out.Moves = append([]dialysis.Move{}, reg.Moves...)
		out.Rates = append([]dialysis.Rate{}, reg.Rates...)
		out.Changes = append([]dialysis.Change{}, reg.Changes...)
	})
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	var out []dialysis.SessionView
	s.store.Read(func(reg *dialysis.Register) { out = reg.Views(r.URL.Query().Get("patient")) })
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCheck(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	on := dialysis.Date(s.now().Format("2006-01-02"))
	if strings.TrimSpace(q.Get("date")) != "" {
		d, err := dialysis.ParseDate(q.Get("date"))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		on = d
	}
	tcv, _, err := dialysis.ParseOptionalFixed(q.Get("tcv"), 1)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("bundle volume: %v", err))
		return
	}
	except, _ := strconv.Atoi(q.Get("except"))
	var out dialysis.UseCheck
	s.store.Read(func(reg *dialysis.Register) {
		out, err = reg.CheckUse(q.Get("dialyzer"), q.Get("patient"), on, tcv, except)
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleKtV(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	read := func(name string, places int) int64 {
		n, _, err := dialysis.ParseOptionalFixed(q.Get(name), places)
		if err != nil {
			return -1
		}
		return n
	}
	pre, post, mins, wpre, wpost := read("preUrea", 1), read("postUrea", 1), read("minutes", 0), read("preWeight", 3), read("postWeight", 3)
	if pre < 0 || post < 0 || mins < 0 || wpre < 0 || wpost < 0 {
		writeError(w, http.StatusBadRequest, errors.New("one of the figures is not a number this tool can read"))
		return
	}
	k, err := dialysis.SinglePoolKtV(pre, post, mins, wpre, wpost)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, k)
}

func (s *Server) claim(r *http.Request) (dialysis.Claim, error) {
	var c dialysis.Claim
	var err error
	s.store.Read(func(reg *dialysis.Register) {
		c, err = reg.MonthlyClaim(r.URL.Query().Get("month"), r.URL.Query().Get("scheme"), s.now())
	})
	return c, err
}

func (s *Server) handleClaim(w http.ResponseWriter, r *http.Request) {
	c, err := s.claim(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleClaimCSV(w http.ResponseWriter, r *http.Request) {
	c, err := s.claim(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	// The file name carries the scheme and month only, never a patient.
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"claim-summary-%s-%s.csv\"", c.Scheme, c.Month))
	_, _ = w.Write(dialysis.ClaimCSV(c))
}

// ---------- writes ----------

// write decodes the body into in, runs fn against the register and saves.
func write[T any](s *Server, w http.ResponseWriter, r *http.Request, in *T, fn func(reg *dialysis.Register, now time.Time) (any, error)) {
	if err := decodeBody(r, in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var out any
	err := s.store.Write(func(reg *dialysis.Register) error {
		var err error
		out, err = fn(reg, s.now())
		return err
	})
	var stop *dialysis.StopError
	var alike *dialysis.LookAlikeError
	var reprice *dialysis.RepriceError
	switch {
	case errors.As(err, &stop):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "stop": stop.Problems})
	case errors.As(err, &alike):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "similar": alike.Names})
	case errors.As(err, &reprice):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "reprice": reprice.Sessions, "months": reprice.Months})
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) handlePatient(w http.ResponseWriter, r *http.Request) {
	var in dialysis.PatientInput
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) { return reg.SavePatient(in, now) })
}

func (s *Server) handleDialyzer(w http.ResponseWriter, r *http.Request) {
	var in dialysis.DialyzerInput
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) { return reg.LabelDialyzer(in, now) })
}

func (s *Server) handleRetire(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID, On, Reason string }
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) {
		return map[string]bool{"ok": true}, reg.RetireDialyzer(in.ID, in.On, in.Reason, now)
	})
}

func (s *Server) handleSession(w http.ResponseWriter, r *http.Request) {
	var in dialysis.SessionInput
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) { return reg.RecordSession(in, now) })
}

func (s *Server) handleVoid(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ID     int
		Reason string
	}
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) {
		return reg.VoidSession(in.ID, in.Reason, now)
	})
}

func (s *Server) handleItem(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name, Unit     string
		ConfirmSimilar bool
	}
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) {
		return reg.AddItem(in.Name, in.Unit, in.ConfirmSimilar, now)
	})
}

func (s *Server) handleMove(w http.ResponseWriter, r *http.Request) {
	var in struct{ ItemID, Kind, Qty, Date, Note string }
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) {
		return reg.AddMove(in.ItemID, in.Kind, in.Qty, in.Date, in.Note, now)
	})
}

func (s *Server) handleRate(w http.ResponseWriter, r *http.Request) {
	var in dialysis.RateInput
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) { return reg.AddRate(in, now) })
}

type settingsInput struct {
	CentreName    string `json:"centreName"`
	MaxUses       string `json:"maxUses"`
	MaxUsesSource string `json:"maxUsesSource"`
	MinTCVPercent string `json:"minTcvPercent"`
	TCVSource     string `json:"tcvSource"`
	KtVMin        string `json:"ktvMin"`
	KtVSource     string `json:"ktvSource"`
	Kit           []struct {
		ItemID string `json:"itemId"`
		Qty    string `json:"qty"`
	} `json:"kit"`
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	var in settingsInput
	write(s, w, r, &in, func(reg *dialysis.Register, now time.Time) (any, error) {
		num := func(name, raw string, places int) (int64, error) {
			n, _, err := dialysis.ParseOptionalFixed(raw, places)
			if err != nil {
				return 0, fmt.Errorf("%s: %v", name, err)
			}
			return n, nil
		}
		next := dialysis.Settings{CentreName: in.CentreName, MaxUsesSource: in.MaxUsesSource, TCVSource: in.TCVSource, KtVSource: in.KtVSource, Kit: []dialysis.KitLine{}}
		maxUses, err := num("Reuse limit", in.MaxUses, 0)
		if err != nil {
			return nil, err
		}
		tcv, err := num("Bundle-volume threshold", in.MinTCVPercent, 0)
		if err != nil {
			return nil, err
		}
		ktv, err := num("Kt/V floor", in.KtVMin, 2)
		if err != nil {
			return nil, err
		}
		if maxUses > 100 || tcv > 100 || ktv > 500 {
			return nil, errors.New("a setting is out of range: reuse limit at most 100, threshold at most 100%, Kt/V floor at most 5.00")
		}
		next.MaxUses, next.MinTCVPercent, next.KtVMin100 = int(maxUses), int(tcv), int(ktv)
		for _, line := range in.Kit {
			q, err := num("Kit quantity", line.Qty, 0)
			if err != nil {
				return nil, err
			}
			next.Kit = append(next.Kit, dialysis.KitLine{ItemID: line.ItemID, Qty: q})
		}
		if err := reg.SetSettings(next, now); err != nil {
			return nil, err
		}
		return reg.Settings, nil
	})
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
