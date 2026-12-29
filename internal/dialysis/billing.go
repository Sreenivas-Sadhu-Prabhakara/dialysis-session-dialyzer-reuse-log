package dialysis

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Rate is the amount a scheme pays for one session from a given day, as the
// centre read it from the scheme's own list. The tool ships no rates: PM-JAY
// states set their own, and a national figure may not be what a centre is
// paid.
type Rate struct {
	ID            int    `json:"id"`
	Scheme        string `json:"scheme"`
	PackageCode   string `json:"packageCode"`
	AmountPaise   int64  `json:"amountPaise"`
	EffectiveFrom Date   `json:"effectiveFrom"`
	Source        string `json:"source"`        // the list it was read from
	SourceVersion Date   `json:"sourceVersion"` // the date printed on that list
	RecordedAt    string `json:"recordedAt"`
}

// RateInput is what the rate form sends.
type RateInput struct {
	Scheme        string `json:"scheme"`
	PackageCode   string `json:"packageCode"`
	Amount        string `json:"amount"` // rupees
	EffectiveFrom string `json:"effectiveFrom"`
	Source        string `json:"source"`
	SourceVersion string `json:"sourceVersion"`
	Confirm       bool   `json:"confirm"`
}

// Repriced is one counted session whose rate a new rate entry would change.
type Repriced struct {
	SessionID int    `json:"sessionId"`
	Date      Date   `json:"date"`
	PatientID string `json:"patientId"`
	OldPaise  int64  `json:"oldPaise"` // 0 = it had no rate
	NewPaise  int64  `json:"newPaise"`
}

// RepriceError lists the sessions a new rate would re-price, so the operator
// sees them before saving rather than finding a changed claim later.
type RepriceError struct {
	Sessions []Repriced `json:"sessions"`
	Months   []string   `json:"months"`
}

func (e *RepriceError) Error() string {
	return fmt.Sprintf("this rate changes the amount for %d session(s) already recorded, in %s. If a claim for those months has gone in, it will no longer match. Confirm to save", len(e.Sessions), strings.Join(e.Months, ", "))
}

// RateFor is the rate in force for a scheme on a day: the latest effective
// date on or before it, and among entries for the same day the one recorded
// last (a correction of a mistyped rate).
func (r *Register) RateFor(scheme string, on Date) *Rate {
	var best *Rate
	for i := range r.Rates {
		rt := &r.Rates[i]
		if rt.Scheme != scheme || rt.EffectiveFrom > on {
			continue
		}
		if best == nil || rt.EffectiveFrom > best.EffectiveFrom || (rt.EffectiveFrom == best.EffectiveFrom && rt.ID > best.ID) {
			best = rt
		}
	}
	return best
}

// AddRate appends a rate. If it would change what an already-recorded session
// is billed at, it is refused with the list until Confirm is set.
func (r *Register) AddRate(in RateInput, now time.Time) (Rate, error) {
	if SchemeLabel(in.Scheme) == "" {
		return Rate{}, fmt.Errorf("choose the scheme this rate is for")
	}
	amount, _, err := field("Rate per session (₹)", in.Amount, 2, 1, 100000000, true)
	if err != nil {
		return Rate{}, err
	}
	from, err := ParseDate(in.EffectiveFrom)
	if err != nil {
		return Rate{}, fmt.Errorf("effective from: %v", err)
	}
	source := strings.TrimSpace(in.Source)
	if source == "" {
		return Rate{}, fmt.Errorf("name the list this rate was read from (for example the state's package list), so anyone can check it")
	}
	if strings.TrimSpace(in.SourceVersion) == "" {
		return Rate{}, fmt.Errorf("give the version date printed on that list")
	}
	version, err := dayOrToday(in.SourceVersion, now)
	if err != nil {
		return Rate{}, fmt.Errorf("list version date: %v", err)
	}
	rt := Rate{ID: len(r.Rates) + 1, Scheme: in.Scheme, PackageCode: strings.TrimSpace(in.PackageCode), AmountPaise: amount,
		EffectiveFrom: from, Source: source, SourceVersion: version, RecordedAt: stamp(now)}

	before := map[int]int64{}
	for _, s := range r.EffectiveSessions() {
		if s.Scheme == rt.Scheme {
			if old := r.RateFor(s.Scheme, s.Date); old != nil {
				before[s.ID] = old.AmountPaise
			} else {
				before[s.ID] = 0
			}
		}
	}
	r.Rates = append(r.Rates, rt)
	var changed []Repriced
	months := map[string]bool{}
	for _, s := range r.EffectiveSessions() {
		if s.Scheme != rt.Scheme {
			continue
		}
		cur := r.RateFor(s.Scheme, s.Date)
		if cur != nil && cur.AmountPaise != before[s.ID] {
			changed = append(changed, Repriced{SessionID: s.ID, Date: s.Date, PatientID: s.PatientID, OldPaise: before[s.ID], NewPaise: cur.AmountPaise})
			months[s.Date.Month()] = true
		}
	}
	if len(changed) > 0 && !in.Confirm {
		r.Rates = r.Rates[:len(r.Rates)-1]
		list := make([]string, 0, len(months))
		for m := range months {
			list = append(list, m)
		}
		sort.Strings(list)
		return Rate{}, &RepriceError{Sessions: changed, Months: list}
	}
	return rt, nil
}

// ClaimRow is one counted session in a claim month.
type ClaimRow struct {
	SessionID     int      `json:"sessionId"`
	Date          Date     `json:"date"`
	PatientID     string   `json:"patientId"`
	PatientName   string   `json:"patientName"`
	BeneficiaryID string   `json:"beneficiaryId"`
	DialyzerID    string   `json:"dialyzerId"`
	RateID        int      `json:"rateId"`
	PackageCode   string   `json:"packageCode"`
	AmountPaise   int64    `json:"amountPaise"`
	Problems      []string `json:"problems"`
}

// PatientCount is how many counted sessions one patient had in the month.
type PatientCount struct {
	PatientID   string `json:"patientId"`
	PatientName string `json:"patientName"`
	Sessions    int    `json:"sessions"`
	AmountPaise int64  `json:"amountPaise"`
}

// Claim is the monthly summary for one scheme.
type Claim struct {
	Month         string         `json:"month"`
	Scheme        string         `json:"scheme"`
	SchemeLabel   string         `json:"schemeLabel"`
	Rows          []ClaimRow     `json:"rows"`
	PerPatient    []PatientCount `json:"perPatient"`
	Sessions      int            `json:"sessions"`
	Priced        int            `json:"priced"`
	TotalPaise    int64          `json:"totalPaise"`
	Unpriced      int            `json:"unpriced"`
	NoBeneficiary int            `json:"noBeneficiary"`
	Breaches      int            `json:"breaches"`
	RatesUsed     []Rate         `json:"ratesUsed"`
	Complete      bool           `json:"complete"`
	Status        string         `json:"status"`
	MonthOpen     bool           `json:"monthOpen"`
	Layout        string         `json:"layout"`
}

// ClaimLayout is said on every summary and every export: this is a working
// summary, not any scheme's prescribed claim form.
const ClaimLayout = "This tool's own working layout. It is not the PM-JAY Transaction Management System format or any state's claim form: enter the claim through the scheme's own system, using these figures to check it."

// MonthlyClaim adds up the counted sessions billed to one scheme in one month
// (YYYY-MM), at the rate in force on each session's date. A session with no
// rate on file is listed and left out of the total, never priced at nothing.
func (r *Register) MonthlyClaim(month, scheme string, now time.Time) (Claim, error) {
	if _, err := time.Parse("2006-01", month); err != nil {
		return Claim{}, fmt.Errorf("%q is not a month written YYYY-MM", month)
	}
	if SchemeLabel(scheme) == "" {
		return Claim{}, fmt.Errorf("choose a scheme")
	}
	c := Claim{Month: month, Scheme: scheme, SchemeLabel: SchemeLabel(scheme), Rows: []ClaimRow{}, PerPatient: []PatientCount{},
		RatesUsed: []Rate{}, Layout: ClaimLayout, MonthOpen: month >= today(now).Month()}
	used := map[int]bool{}
	per := map[string]*PatientCount{}
	var order []string
	for _, s := range r.EffectiveSessions() {
		if s.Scheme != scheme || s.Date.Month() != month {
			continue
		}
		row := ClaimRow{SessionID: s.ID, Date: s.Date, PatientID: s.PatientID, BeneficiaryID: s.BeneficiaryID, DialyzerID: s.DialyzerID, Problems: []string{}}
		if p := r.patient(s.PatientID); p != nil {
			row.PatientName = p.Name
		}
		if rt := r.RateFor(scheme, s.Date); rt != nil {
			row.RateID, row.PackageCode, row.AmountPaise = rt.ID, rt.PackageCode, rt.AmountPaise
			c.Priced++
			c.TotalPaise += rt.AmountPaise
			if !used[rt.ID] {
				used[rt.ID] = true
				c.RatesUsed = append(c.RatesUsed, *rt)
			}
		} else {
			row.Problems = append(row.Problems, fmt.Sprintf("No %s rate on file for %s: not priced, not in the total.", SchemeLabel(scheme), s.Date))
			c.Unpriced++
		}
		if s.BeneficiaryID == "" && scheme != SchemeSelf {
			row.Problems = append(row.Problems, "No beneficiary number was on the patient's record when this session was recorded.")
			c.NoBeneficiary++
		}
		if len(s.Breaches) > 0 {
			row.Problems = append(row.Problems, "Recorded as a reuse-rule breach.")
			c.Breaches++
		}
		c.Rows = append(c.Rows, row)
		c.Sessions++
		pc := per[s.PatientID]
		if pc == nil {
			pc = &PatientCount{PatientID: s.PatientID, PatientName: row.PatientName}
			per[s.PatientID] = pc
			order = append(order, s.PatientID)
		}
		pc.Sessions++
		pc.AmountPaise += row.AmountPaise
	}
	sort.Strings(order)
	for _, id := range order {
		c.PerPatient = append(c.PerPatient, *per[id])
	}
	c.Complete = c.Sessions > 0 && c.Unpriced == 0 && c.NoBeneficiary == 0
	switch {
	case c.Sessions == 0:
		c.Status = fmt.Sprintf("No sessions recorded under %s in %s. That is what the log holds, not a check that none took place.", c.SchemeLabel, month)
	case !c.Complete:
		c.Status = fmt.Sprintf("INCOMPLETE: %d session(s) without a rate and %d without a beneficiary number. The total leaves the unpriced ones out.", c.Unpriced, c.NoBeneficiary)
	default:
		c.Status = fmt.Sprintf("%d session(s), all priced from rates you entered.", c.Sessions)
	}
	if c.MonthOpen {
		c.Status += " The month is not over yet."
	}
	return c, nil
}

// cell keeps a typed name from being read as a formula by a spreadsheet.
func cell(s string) string {
	if s != "" && strings.ContainsAny(s[:1], "=+-@\t\r") {
		return "'" + s
	}
	return s
}

// ClaimCSV writes the summary for a spreadsheet, with the layout notice and
// status as its first lines.
func ClaimCSV(c Claim) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"Working claim summary", c.SchemeLabel, c.Month})
	_ = w.Write([]string{c.Layout})
	_ = w.Write([]string{c.Status})
	_ = w.Write([]string{"Entry", "Session date", "Patient ID", "Patient", "Beneficiary number", "Dialyzer", "Package code", "Rate entry", "Amount (₹)", "Problems"})
	for _, row := range c.Rows {
		amount, rate := "", ""
		if row.RateID != 0 {
			amount, rate = FormatFixed(row.AmountPaise, 2), fmt.Sprint(row.RateID)
		}
		_ = w.Write([]string{fmt.Sprint(row.SessionID), string(row.Date), row.PatientID, cell(row.PatientName), cell(row.BeneficiaryID),
			row.DialyzerID, cell(row.PackageCode), rate, amount, strings.Join(row.Problems, " ")})
	}
	_ = w.Write([]string{"Total of priced sessions", "", "", "", "", "", "", "", FormatFixed(c.TotalPaise, 2), fmt.Sprintf("%d priced of %d", c.Priced, c.Sessions)})
	for _, rt := range c.RatesUsed {
		_ = w.Write([]string{fmt.Sprintf("Rate entry %d", rt.ID), "from " + string(rt.EffectiveFrom), cell(rt.PackageCode), FormatFixed(rt.AmountPaise, 2), cell(rt.Source), "list dated " + string(rt.SourceVersion)})
	}
	w.Flush()
	return buf.Bytes()
}
