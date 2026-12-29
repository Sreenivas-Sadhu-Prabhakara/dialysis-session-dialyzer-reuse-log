// Package dialysis is the whole of the tool's logic: the per-patient session
// log, the patient-labelled dialyzer reuse gate, consumable stock and scheme
// billing. It has no I/O; the server and the store wrap it.
//
// Every list in a Register is append-only. Nothing is edited or deleted: a
// wrong session is corrected by a new entry that supersedes it, and every
// count — a dialyzer's uses, the stock on hand, a month's claim — is worked
// out afresh by replaying the entries, never kept as a running total.
package dialysis

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// Schemes a session can be billed to. The set is fixed so a claim summary can
// never be asked for a scheme the tool does not know.
const (
	SchemePMJAY = "pmjay"
	SchemePMNDP = "pmndp"
	SchemeState = "state"
	SchemeSelf  = "self"
)

// SchemeLabel is the name shown for a scheme code, or "" for an unknown one.
func SchemeLabel(code string) string {
	switch code {
	case SchemePMJAY:
		return "PM-JAY (Ayushman Bharat)"
	case SchemePMNDP:
		return "PMNDP (National Dialysis Programme)"
	case SchemeState:
		return "Other state scheme or insurer"
	case SchemeSelf:
		return "Self-pay"
	}
	return ""
}

// Schemes lists every scheme code in display order.
func Schemes() []string { return []string{SchemePMJAY, SchemePMNDP, SchemeState, SchemeSelf} }

// Register is everything the centre has recorded.
// FormatTag marks a data file as this tool's, so an unrelated or emptied JSON
// file is refused instead of opening as an empty register.
const FormatTag = "dialysis-session-log-v1"

type Register struct {
	Format      string       `json:"format"`
	Settings    Settings     `json:"settings"`
	Patients    []Patient    `json:"patients"`
	Dialyzers   []Dialyzer   `json:"dialyzers"`
	Retirements []Retirement `json:"retirements"`
	Sessions    []Session    `json:"sessions"`
	Items       []Item       `json:"items"`
	Moves       []Move       `json:"moves"`
	Rates       []Rate       `json:"rates"`
	Changes     []Change     `json:"changes"`
}

// Settings are the centre's own figures. Each starts unset: the tool ships no
// reuse limit, no bundle-volume threshold and no adequacy target of its own.
type Settings struct {
	CentreName    string    `json:"centreName"`
	MaxUses       int       `json:"maxUses"` // total uses of one dialyzer, counting the first; 0 = not set
	MaxUsesSource string    `json:"maxUsesSource"`
	MinTCVPercent int       `json:"minTcvPercent"` // reuse allowed while bundle volume ≥ this % of baseline; 0 = not checked
	TCVSource     string    `json:"tcvSource"`
	KtVMin100     int       `json:"ktvMin100"` // spKt/V × 100 below which a session is flagged; 0 = not judged
	KtVSource     string    `json:"ktvSource"`
	Kit           []KitLine `json:"kit"` // consumables drawn by every session
}

// KitLine is one consumable and how many of it a session uses.
type KitLine struct {
	ItemID string `json:"itemId"`
	Qty    int64  `json:"qty"`
}

// Change records a change to master data — settings, a patient, an item — so
// that a figure past entries are read against cannot change without a trace.
type Change struct {
	At   string `json:"at"`
	What string `json:"what"`
}

// Patient is one person on dialysis at the centre.
type Patient struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Scheme          string `json:"scheme"`
	BeneficiaryID   string `json:"beneficiaryId"`
	SingleUse       bool   `json:"singleUse"` // centre policy: never reuse this patient's dialyzer (e.g. seropositive)
	SingleUseReason string `json:"singleUseReason"`
	CreatedAt       string `json:"createdAt"`
}

// Dialyzer is one physical dialyzer, labelled for one patient. The limit and
// the bundle-volume threshold in force when it was labelled are copied into
// it, so relaxing a setting later cannot make a past use read as within the
// rule.
type Dialyzer struct {
	ID            string `json:"id"`
	PatientID     string `json:"patientId"`
	PatientName   string `json:"patientName"` // as written on the label
	Model         string `json:"model"`
	Lot           string `json:"lot"`
	LabelledOn    Date   `json:"labelledOn"`
	RecordedAt    string `json:"recordedAt"`
	MaxUses       int    `json:"maxUses"`
	MinTCVPercent int    `json:"minTcvPercent"`
	BaselineTCV10 int64  `json:"baselineTcv10"` // total cell (fibre bundle) volume before first use, tenths of a ml
	DrawItemID    string `json:"drawItemId"`    // the stock item this dialyzer was taken from, if any
}

// Retirement takes a dialyzer out of use for good.
type Retirement struct {
	DialyzerID string `json:"dialyzerId"`
	On         Date   `json:"on"`
	Reason     string `json:"reason"`
	RecordedAt string `json:"recordedAt"`
}

// Session is one entry in the log: a dialysis session, a correction of one
// (Supersedes set) or a voiding of one (Void set).
type Session struct {
	ID         int    `json:"id"`
	Supersedes int    `json:"supersedes,omitempty"`
	Void       bool   `json:"void,omitempty"`
	Reason     string `json:"reason,omitempty"` // why it corrects or voids the earlier entry
	RecordedAt string `json:"recordedAt"`       // when it was typed in, from the clock
	Date       Date   `json:"date"`             // the day the session took place, as asserted

	PatientID     string `json:"patientId"`
	Scheme        string `json:"scheme"`        // copied from the patient when recorded
	BeneficiaryID string `json:"beneficiaryId"` // copied from the patient when recorded
	DialyzerID    string `json:"dialyzerId"`
	UseNumber     int    `json:"useNumber"` // which use of the dialyzer this was, when recorded
	UseLimit      int    `json:"useLimit"`  // the limit in force when recorded
	TCV10         int64  `json:"tcv10"`     // bundle volume measured before this use, tenths of a ml; 0 = not measured

	PreWeightG  int64 `json:"preWeightG"`
	PostWeightG int64 `json:"postWeightG"`
	UFGoalML    int64 `json:"ufGoalMl"`
	PreSys      int64 `json:"preSys"`
	PreDia      int64 `json:"preDia"`
	PostSys     int64 `json:"postSys"`
	PostDia     int64 `json:"postDia"`
	HeparinIU   int64 `json:"heparinIu"`
	HeparinSet  bool  `json:"heparinSet"`
	Minutes     int64 `json:"minutes"`
	PreUrea10   int64 `json:"preUrea10"`
	PostUrea10  int64 `json:"postUrea10"`
	KtV100      int64 `json:"ktv100"`        // worked out from the urea values; 0 = not worked out
	MachineKtV  int64 `json:"machineKtv100"` // as read off the machine; 0 = not recorded
	KtVMin100   int   `json:"ktvMin100"`     // the adequacy floor in force when recorded

	Kit      []KitLine `json:"kit"`
	Note     string    `json:"note"`
	Breaches []string  `json:"breaches,omitempty"` // reuse rules this recorded use broke, as the operator declared
	Breach   string    `json:"breach,omitempty"`   // the operator's account of why it happened
}

// New is an empty register.
func New() *Register {
	r := &Register{Format: FormatTag}
	r.Normalise()
	return r
}

// Normalise replaces nil lists with empty ones so the JSON always carries
// arrays.
func (r *Register) Normalise() {
	if r.Patients == nil {
		r.Patients = []Patient{}
	}
	if r.Dialyzers == nil {
		r.Dialyzers = []Dialyzer{}
	}
	if r.Retirements == nil {
		r.Retirements = []Retirement{}
	}
	if r.Sessions == nil {
		r.Sessions = []Session{}
	}
	if r.Items == nil {
		r.Items = []Item{}
	}
	if r.Moves == nil {
		r.Moves = []Move{}
	}
	if r.Rates == nil {
		r.Rates = []Rate{}
	}
	if r.Changes == nil {
		r.Changes = []Change{}
	}
	if r.Settings.Kit == nil {
		r.Settings.Kit = []KitLine{}
	}
}

func stamp(now time.Time) string { return now.Format(time.RFC3339) }
func today(now time.Time) Date   { return Date(now.Format("2006-01-02")) }

func (r *Register) log(now time.Time, format string, args ...any) {
	r.Changes = append(r.Changes, Change{At: stamp(now), What: fmt.Sprintf(format, args...)})
}

// ---------- settings ----------

// SetSettings replaces the settings, logging every figure that changed.
func (r *Register) SetSettings(next Settings, now time.Time) error {
	next.CentreName = strings.TrimSpace(next.CentreName)
	next.MaxUsesSource = strings.TrimSpace(next.MaxUsesSource)
	next.TCVSource = strings.TrimSpace(next.TCVSource)
	next.KtVSource = strings.TrimSpace(next.KtVSource)
	if next.MaxUses < 0 || next.MaxUses > 100 {
		return fmt.Errorf("the reuse limit must be between 1 and 100 total uses, or 0 for not set")
	}
	if next.MaxUses > 0 && next.MaxUsesSource == "" {
		return fmt.Errorf("say where the reuse limit of %d comes from (your reprocessing policy, or the guideline you follow)", next.MaxUses)
	}
	if next.MinTCVPercent < 0 || next.MinTCVPercent > 100 {
		return fmt.Errorf("the bundle-volume threshold is a percentage between 1 and 100, or 0 for not checked")
	}
	if next.MinTCVPercent > 0 && next.TCVSource == "" {
		return fmt.Errorf("say where the bundle-volume threshold of %d%% comes from", next.MinTCVPercent)
	}
	if next.KtVMin100 < 0 || next.KtVMin100 > 500 {
		return fmt.Errorf("the Kt/V floor must be between 0.01 and 5.00, or empty for not judged")
	}
	if next.KtVMin100 > 0 && next.KtVSource == "" {
		return fmt.Errorf("say where the Kt/V floor of %s comes from", FormatFixed(int64(next.KtVMin100), 2))
	}
	seen := map[string]bool{}
	for _, line := range next.Kit {
		if r.item(line.ItemID) == nil {
			return fmt.Errorf("the session kit names an item %q that is not in the consumables list", line.ItemID)
		}
		if seen[line.ItemID] {
			return fmt.Errorf("the session kit lists %s twice", r.item(line.ItemID).Name)
		}
		seen[line.ItemID] = true
		if line.Qty <= 0 || line.Qty > 1000 {
			return fmt.Errorf("the session kit quantity for %s must be a whole number from 1 to 1000", r.item(line.ItemID).Name)
		}
	}
	if next.Kit == nil {
		next.Kit = []KitLine{}
	}
	was := r.Settings
	if was.CentreName != next.CentreName {
		r.log(now, "Centre name: %q → %q", was.CentreName, next.CentreName)
	}
	if was.MaxUses != next.MaxUses || was.MaxUsesSource != next.MaxUsesSource {
		r.log(now, "Dialyzer reuse limit: %d total uses (%s) → %d total uses (%s)", was.MaxUses, orNone(was.MaxUsesSource), next.MaxUses, orNone(next.MaxUsesSource))
	}
	if was.MinTCVPercent != next.MinTCVPercent || was.TCVSource != next.TCVSource {
		r.log(now, "Bundle-volume threshold: %d%% (%s) → %d%% (%s)", was.MinTCVPercent, orNone(was.TCVSource), next.MinTCVPercent, orNone(next.TCVSource))
	}
	if was.KtVMin100 != next.KtVMin100 || was.KtVSource != next.KtVSource {
		r.log(now, "Kt/V floor: %s (%s) → %s (%s)", FormatFixed(int64(was.KtVMin100), 2), orNone(was.KtVSource), FormatFixed(int64(next.KtVMin100), 2), orNone(next.KtVSource))
	}
	if kitText(r, was.Kit) != kitText(r, next.Kit) {
		r.log(now, "Session kit: %s → %s", kitText(r, was.Kit), kitText(r, next.Kit))
	}
	r.Settings = next
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "no source"
	}
	return s
}

func kitText(r *Register, kit []KitLine) string {
	if len(kit) == 0 {
		return "nothing"
	}
	parts := make([]string, 0, len(kit))
	for _, line := range kit {
		name := line.ItemID
		if it := r.item(line.ItemID); it != nil {
			name = it.Name
		}
		parts = append(parts, fmt.Sprintf("%d × %s", line.Qty, name))
	}
	return strings.Join(parts, ", ")
}

// ---------- patients ----------

// LookAlikeError is returned when a new name could be someone already on the
// register. The caller shows the names and asks before going ahead.
type LookAlikeError struct {
	What  string   `json:"what"`
	Names []string `json:"names"`
}

func (e *LookAlikeError) Error() string {
	return fmt.Sprintf("this %s looks like one already on the register: %s. If it really is a different one, confirm and save again", e.What, strings.Join(e.Names, "; "))
}

// PatientInput is what the patient form sends.
type PatientInput struct {
	ID              string `json:"id"` // empty for a new patient
	Name            string `json:"name"`
	Scheme          string `json:"scheme"`
	BeneficiaryID   string `json:"beneficiaryId"`
	SingleUse       bool   `json:"singleUse"`
	SingleUseReason string `json:"singleUseReason"`
	ConfirmSimilar  bool   `json:"confirmSimilar"`
}

// SavePatient adds a patient, or changes one, logging what changed. Sessions
// already recorded keep the scheme and beneficiary number they were recorded
// under.
func (r *Register) SavePatient(in PatientInput, now time.Time) (Patient, error) {
	in.Name = strings.Join(strings.Fields(in.Name), " ")
	in.BeneficiaryID = strings.TrimSpace(in.BeneficiaryID)
	in.SingleUseReason = strings.TrimSpace(in.SingleUseReason)
	if Key(in.Name) == "" {
		return Patient{}, fmt.Errorf("the patient's name is needed")
	}
	if SchemeLabel(in.Scheme) == "" {
		return Patient{}, fmt.Errorf("choose how this patient's sessions are paid for")
	}
	if in.SingleUse && in.SingleUseReason == "" {
		return Patient{}, fmt.Errorf("say why this patient's dialyzers are single use (for example: seropositive)")
	}
	if !in.ConfirmSimilar {
		var alike []string
		for _, p := range r.Patients {
			if p.ID != in.ID && LookAlike(p.Name, in.Name) {
				alike = append(alike, p.ID+" "+p.Name)
			}
		}
		if len(alike) > 0 {
			return Patient{}, &LookAlikeError{What: "patient", Names: alike}
		}
	}
	if in.ID == "" {
		p := Patient{ID: fmt.Sprintf("P%03d", len(r.Patients)+1), Name: in.Name, Scheme: in.Scheme, BeneficiaryID: in.BeneficiaryID,
			SingleUse: in.SingleUse, SingleUseReason: in.SingleUseReason, CreatedAt: stamp(now)}
		r.Patients = append(r.Patients, p)
		r.log(now, "Patient %s added (%s)", p.ID, SchemeLabel(p.Scheme))
		return p, nil
	}
	p := r.patient(in.ID)
	if p == nil {
		return Patient{}, fmt.Errorf("no patient %s", in.ID)
	}
	if p.Name != in.Name {
		r.log(now, "Patient %s name changed %q → %q (labels already written keep the old name)", p.ID, p.Name, in.Name)
	}
	if p.Scheme != in.Scheme || p.BeneficiaryID != in.BeneficiaryID {
		r.log(now, "Patient %s scheme %s / %q → %s / %q (sessions already recorded keep the old one)", p.ID, p.Scheme, p.BeneficiaryID, in.Scheme, in.BeneficiaryID)
	}
	if p.SingleUse != in.SingleUse || p.SingleUseReason != in.SingleUseReason {
		r.log(now, "Patient %s single-use dialyzers: %t (%s) → %t (%s)", p.ID, p.SingleUse, orNone(p.SingleUseReason), in.SingleUse, orNone(in.SingleUseReason))
	}
	p.Name, p.Scheme, p.BeneficiaryID, p.SingleUse, p.SingleUseReason = in.Name, in.Scheme, in.BeneficiaryID, in.SingleUse, in.SingleUseReason
	return *p, nil
}

func (r *Register) patient(id string) *Patient {
	for i := range r.Patients {
		if r.Patients[i].ID == id {
			return &r.Patients[i]
		}
	}
	return nil
}

// ---------- dialyzers ----------

// DialyzerInput is what the labelling form sends.
type DialyzerInput struct {
	PatientID   string `json:"patientId"`
	Model       string `json:"model"`
	Lot         string `json:"lot"`
	LabelledOn  string `json:"labelledOn"` // empty = today
	BaselineTCV string `json:"baselineTcv"`
	DrawItemID  string `json:"drawItemId"`
}

// LabelDialyzer labels a new dialyzer for one patient. It refuses until the
// centre has set its own reuse limit, because a dialyzer with no limit is one
// nothing can stop.
func (r *Register) LabelDialyzer(in DialyzerInput, now time.Time) (Dialyzer, error) {
	if r.Settings.MaxUses <= 0 {
		return Dialyzer{}, fmt.Errorf("set your centre's dialyzer reuse limit under Settings before labelling a dialyzer: the tool has no limit of its own")
	}
	p := r.patient(in.PatientID)
	if p == nil {
		return Dialyzer{}, fmt.Errorf("choose the patient this dialyzer is for")
	}
	on, err := dayOrToday(in.LabelledOn, now)
	if err != nil {
		return Dialyzer{}, err
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		return Dialyzer{}, fmt.Errorf("the dialyzer model is needed for the label")
	}
	limit := r.Settings.MaxUses
	if p.SingleUse {
		limit = 1
	}
	d := Dialyzer{ID: fmt.Sprintf("D%04d", len(r.Dialyzers)+1), PatientID: p.ID, PatientName: p.Name, Model: model,
		Lot: strings.TrimSpace(in.Lot), LabelledOn: on, RecordedAt: stamp(now), MaxUses: limit, MinTCVPercent: r.Settings.MinTCVPercent}
	baseline, has, err := ParseOptionalFixed(in.BaselineTCV, 1)
	if err != nil {
		return Dialyzer{}, fmt.Errorf("baseline bundle volume: %v", err)
	}
	if has && (baseline < 10 || baseline > 10000) {
		return Dialyzer{}, fmt.Errorf("a baseline bundle volume of %s ml is outside 1–1000 ml: check the figure", FormatFixed(baseline, 1))
	}
	if d.MinTCVPercent > 0 && limit > 1 && !has {
		return Dialyzer{}, fmt.Errorf("your settings check bundle volume before each reuse, so the baseline volume measured before first use is needed")
	}
	d.BaselineTCV10 = baseline
	if in.DrawItemID != "" {
		if r.item(in.DrawItemID) == nil {
			return Dialyzer{}, fmt.Errorf("the stock item %q is not in the consumables list", in.DrawItemID)
		}
		d.DrawItemID = in.DrawItemID
	}
	r.Dialyzers = append(r.Dialyzers, d)
	return d, nil
}

// RetireDialyzer takes a dialyzer out of use. It cannot be undone.
func (r *Register) RetireDialyzer(id, onText, reason string, now time.Time) error {
	d := r.dialyzer(id)
	if d == nil {
		return fmt.Errorf("no dialyzer %s", id)
	}
	if r.retirement(id) != nil {
		return fmt.Errorf("dialyzer %s is already retired", id)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return fmt.Errorf("say why the dialyzer is being discarded")
	}
	on, err := dayOrToday(onText, now)
	if err != nil {
		return err
	}
	if on < d.LabelledOn {
		return fmt.Errorf("a dialyzer cannot be discarded (%s) before it was labelled (%s)", on, d.LabelledOn)
	}
	r.Retirements = append(r.Retirements, Retirement{DialyzerID: id, On: on, Reason: reason, RecordedAt: stamp(now)})
	return nil
}

func (r *Register) dialyzer(id string) *Dialyzer {
	for i := range r.Dialyzers {
		if r.Dialyzers[i].ID == id {
			return &r.Dialyzers[i]
		}
	}
	return nil
}

func (r *Register) retirement(id string) *Retirement {
	for i := range r.Retirements {
		if r.Retirements[i].DialyzerID == id {
			return &r.Retirements[i]
		}
	}
	return nil
}

// Limit is the number of total uses a dialyzer is allowed now: the lower of
// the limit copied when it was labelled and the centre's current one, and one
// if the patient is now single-use. A limit can be tightened for dialyzers
// already in use; it can never be relaxed for them.
func (r *Register) Limit(d Dialyzer) int {
	limit := d.MaxUses
	if r.Settings.MaxUses > 0 && r.Settings.MaxUses < limit {
		limit = r.Settings.MaxUses
	}
	if p := r.patient(d.PatientID); p != nil && p.SingleUse {
		limit = 1
	}
	return limit
}

func (r *Register) tcvPercent(d Dialyzer) int {
	if r.Settings.MinTCVPercent > d.MinTCVPercent {
		return r.Settings.MinTCVPercent
	}
	return d.MinTCVPercent
}

// ---------- the log ----------

// Effective reports, for every entry, whether it still counts: not a voiding,
// and not superseded by a later correction or voiding. The answer depends only
// on which entries exist, not the order they were typed in.
func (r *Register) effective() map[int]bool {
	superseded := map[int]bool{}
	for _, s := range r.Sessions {
		if s.Supersedes != 0 {
			superseded[s.Supersedes] = true
		}
	}
	out := map[int]bool{}
	for _, s := range r.Sessions {
		out[s.ID] = !s.Void && !superseded[s.ID]
	}
	return out
}

// EffectiveSessions are the sessions that count, in session-date order.
func (r *Register) EffectiveSessions() []Session {
	eff := r.effective()
	var out []Session
	for _, s := range r.Sessions {
		if eff[s.ID] {
			out = append(out, s)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (r *Register) session(id int) *Session {
	for i := range r.Sessions {
		if r.Sessions[i].ID == id {
			return &r.Sessions[i]
		}
	}
	return nil
}

// UseCheck is the answer to "may this dialyzer be connected to this patient
// today?" It is asked before the session, and again when the session is
// recorded.
type UseCheck struct {
	OK        bool     `json:"ok"`
	UseNumber int      `json:"useNumber"` // which use this would be, counting the first
	Uses      int      `json:"uses"`      // uses already recorded
	Limit     int      `json:"limit"`
	Problems  []string `json:"problems"` // each one a hard stop
	Notes     []string `json:"notes"`
	Rule      string   `json:"rule"`
}

// CheckUse runs the reuse gate. except is a session being corrected, left out
// of the count. An error means the question itself is wrong (no such
// dialyzer, a date before it was labelled); Problems are reasons the dialyzer
// must not be used.
func (r *Register) CheckUse(dialyzerID, patientID string, on Date, tcv10 int64, except int) (UseCheck, error) {
	d := r.dialyzer(dialyzerID)
	if d == nil {
		return UseCheck{}, fmt.Errorf("no dialyzer %q: choose one from the list", dialyzerID)
	}
	p := r.patient(patientID)
	if p == nil {
		return UseCheck{}, fmt.Errorf("no patient %q: choose one from the list", patientID)
	}
	if on < d.LabelledOn {
		return UseCheck{}, fmt.Errorf("dialyzer %s was labelled on %s, after the session date %s", d.ID, d.LabelledOn, on)
	}
	c := UseCheck{Problems: []string{}, Notes: []string{}, Limit: r.Limit(*d)}
	earlier := 0
	for _, s := range r.EffectiveSessions() {
		if s.DialyzerID != d.ID || s.ID == except {
			continue
		}
		c.Uses++
		if s.Date <= on {
			earlier++
		}
	}
	c.UseNumber = c.Uses + 1
	c.Rule = fmt.Sprintf("At most %d total use(s) per dialyzer, counting the first (limit copied at labelling: %d; centre setting now: %d)", c.Limit, d.MaxUses, r.Settings.MaxUses)

	if d.PatientID != p.ID {
		c.Problems = append(c.Problems, fmt.Sprintf("Dialyzer %s is labelled for %s %s, not for %s %s. A dialyzer is reused only for the patient it is labelled for.", d.ID, d.PatientID, d.PatientName, p.ID, p.Name))
	}
	// The discard day itself is stopped too: Discard always records today, so "after" let a dialyzer
	// that failed this morning's test read OK all day. Only a correction of a use already logged on it passes.
	if ret := r.retirement(d.ID); ret != nil && on >= ret.On {
		if orig := r.session(except); on > ret.On || orig == nil || orig.DialyzerID != d.ID {
			c.Problems = append(c.Problems, fmt.Sprintf("Dialyzer %s was discarded on %s (%s). It is not to be connected again, that day or later.", d.ID, ret.On, ret.Reason))
		}
	}
	if c.UseNumber > c.Limit {
		if p.SingleUse && d.PatientID == p.ID {
			c.Problems = append(c.Problems, fmt.Sprintf("%s %s is marked single-use only (%s): dialyzer %s has already been used once.", p.ID, p.Name, p.SingleUseReason, d.ID))
		} else {
			c.Problems = append(c.Problems, fmt.Sprintf("Dialyzer %s has already been used %d time(s); this would be use %d and the limit is %d total uses.", d.ID, c.Uses, c.UseNumber, c.Limit))
		}
	}
	if pct := r.tcvPercent(*d); pct > 0 && earlier > 0 && c.Limit > 1 {
		switch {
		case d.BaselineTCV10 <= 0:
			c.Problems = append(c.Problems, fmt.Sprintf("No baseline bundle volume was recorded for %s, so a reuse cannot be checked against the %d%% threshold.", d.ID, pct))
		case tcv10 <= 0:
			c.Problems = append(c.Problems, fmt.Sprintf("Bundle volume has not been measured for this reuse of %s (threshold %d%% of the %s ml baseline).", d.ID, pct, FormatFixed(d.BaselineTCV10, 1)))
		case tcv10*100 < int64(pct)*d.BaselineTCV10:
			c.Problems = append(c.Problems, fmt.Sprintf("Bundle volume %s ml is %s%% of the %s ml baseline, below the %d%% threshold: discard dialyzer %s.", FormatFixed(tcv10, 1), FormatFixed(tcv10*1000/d.BaselineTCV10, 1), FormatFixed(d.BaselineTCV10, 1), pct, d.ID))
		default:
			c.Notes = append(c.Notes, fmt.Sprintf("Bundle volume %s ml is %s%% of the %s ml baseline (threshold %d%%).", FormatFixed(tcv10, 1), FormatFixed(tcv10*1000/d.BaselineTCV10, 1), FormatFixed(d.BaselineTCV10, 1), pct))
		}
	}
	if pct := r.tcvPercent(*d); pct == 0 && c.Limit > 1 {
		c.Notes = append(c.Notes, "Bundle volume is not being checked (no threshold set): the use count is the only check.")
	}
	c.OK = len(c.Problems) == 0
	if c.OK {
		c.Notes = append([]string{fmt.Sprintf("Use %d of %d permitted for dialyzer %s.", c.UseNumber, c.Limit, d.ID)}, c.Notes...)
		if c.UseNumber == c.Limit {
			c.Notes = append(c.Notes, "This is the last permitted use: discard the dialyzer after this session.")
		}
	}
	return c, nil
}

// StopError is returned when a session breaks the reuse rules and the operator
// has not declared it as a breach.
type StopError struct {
	Problems []string `json:"problems"`
}

func (e *StopError) Error() string {
	return "STOP — " + strings.Join(e.Problems, " ")
}

func dayOrToday(text string, now time.Time) (Date, error) {
	if strings.TrimSpace(text) == "" {
		return today(now), nil
	}
	d, err := ParseDate(text)
	if err != nil {
		return "", err
	}
	if d > today(now) {
		return "", fmt.Errorf("%s is in the future: record what has already happened", d)
	}
	return d, nil
}
