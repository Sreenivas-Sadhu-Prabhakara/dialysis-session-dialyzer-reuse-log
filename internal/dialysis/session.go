package dialysis

import (
	"fmt"
	"strings"
	"time"
)

// SessionInput is what the session form sends. Numbers arrive as the text the
// operator typed and are read by ParseFixed, so there is one reading of them.
type SessionInput struct {
	Supersedes   int    `json:"supersedes"` // the entry this corrects, or 0
	Reason       string `json:"reason"`     // why, for a correction
	Date         string `json:"date"`       // empty = today
	PatientID    string `json:"patientId"`
	DialyzerID   string `json:"dialyzerId"`
	TCV          string `json:"tcv"`        // ml
	PreWeight    string `json:"preWeight"`  // kg
	PostWeight   string `json:"postWeight"` // kg
	UFGoal       string `json:"ufGoal"`     // ml
	PreBP        string `json:"preBp"`      // "140/90"
	PostBP       string `json:"postBp"`
	Heparin      string `json:"heparin"` // IU
	Minutes      string `json:"minutes"`
	PreUrea      string `json:"preUrea"`
	PostUrea     string `json:"postUrea"`
	MachineKtV   string `json:"machineKtv"`
	Note         string `json:"note"`
	BreachReason string `json:"breachReason"` // set only to record a use that already broke the rules
}

// field reads one required or optional number with a typo guard. The ranges
// are there to catch a slipped decimal point (72.4 kg typed as 724), not to
// judge anything clinically.
func field(name, raw string, places int, min, max int64, required bool) (int64, bool, error) {
	n, ok, err := ParseOptionalFixed(raw, places)
	if err != nil {
		return 0, false, fmt.Errorf("%s: %v", name, err)
	}
	if !ok {
		if required {
			return 0, false, fmt.Errorf("%s is needed", name)
		}
		return 0, false, nil
	}
	if n < min || n > max {
		return 0, false, fmt.Errorf("%s of %s is outside %s–%s: check the figure", name, FormatFixed(n, places), FormatFixed(min, places), FormatFixed(max, places))
	}
	return n, true, nil
}

func bloodPressure(name, raw string) (int64, int64, error) {
	s := strings.TrimSpace(raw)
	sys, dia, found := strings.Cut(s, "/")
	if !found {
		return 0, 0, fmt.Errorf("%s: write it as systolic/diastolic, for example 140/90 (typed %q)", name, raw)
	}
	a, _, err := field(name+" systolic", sys, 0, 30, 300, true)
	if err != nil {
		return 0, 0, err
	}
	b, _, err := field(name+" diastolic", dia, 0, 10, 250, true)
	if err != nil {
		return 0, 0, err
	}
	if b >= a {
		return 0, 0, fmt.Errorf("%s %s: the diastolic figure is not below the systolic one; check the order", name, s)
	}
	return a, b, nil
}

// RecordSession appends a session, or a correction of one. It runs the reuse
// gate first. A use that breaks it is refused, unless the operator declares in
// BreachReason that the use has already happened — then it is recorded, never
// hidden, and carries the broken rules with it for good.
func (r *Register) RecordSession(in SessionInput, now time.Time) (Session, error) {
	on, err := dayOrToday(in.Date, now)
	if err != nil {
		return Session{}, err
	}
	s := Session{ID: len(r.Sessions) + 1, RecordedAt: stamp(now), Date: on, PatientID: in.PatientID, DialyzerID: in.DialyzerID,
		Note: strings.TrimSpace(in.Note)}

	var original *Session
	if in.Supersedes != 0 {
		original = r.session(in.Supersedes)
		if original == nil || original.Void {
			return Session{}, fmt.Errorf("no session entry %d to correct", in.Supersedes)
		}
		if !r.effective()[original.ID] {
			return Session{}, fmt.Errorf("entry %d has already been corrected or voided: correct the entry that replaced it", original.ID)
		}
		s.Supersedes = original.ID
		s.Reason = strings.TrimSpace(in.Reason)
		if s.Reason == "" {
			return Session{}, fmt.Errorf("say what the correction fixes")
		}
	}

	p := r.patient(in.PatientID)
	if p == nil {
		return Session{}, fmt.Errorf("choose the patient")
	}
	s.Scheme, s.BeneficiaryID = p.Scheme, p.BeneficiaryID
	if original != nil && original.PatientID == p.ID {
		// A correction re-states a past session; it is billed as it was then.
		s.Scheme, s.BeneficiaryID = original.Scheme, original.BeneficiaryID
	}
	// A double-click or a second nurse typing the same chart must not bill, count or draw a session twice.
	for _, e := range r.EffectiveSessions() {
		if e.ID != s.Supersedes && e.PatientID == p.ID && e.DialyzerID == in.DialyzerID && e.Date == on {
			return Session{}, fmt.Errorf("entry %d already records a session for %s on %s with dialyzer %s. If this is the same session it is already in the log: use Correct on entry %d to change it", e.ID, p.ID, on, in.DialyzerID, e.ID)
		}
	}

	if s.PreWeightG, _, err = field("Pre-dialysis weight (kg)", in.PreWeight, 3, 2000, 300000, true); err != nil {
		return Session{}, err
	}
	if s.PostWeightG, _, err = field("Post-dialysis weight (kg)", in.PostWeight, 3, 2000, 300000, true); err != nil {
		return Session{}, err
	}
	if s.UFGoalML, _, err = field("UF goal (ml)", in.UFGoal, 0, 0, 10000, true); err != nil {
		return Session{}, err
	}
	if s.PreSys, s.PreDia, err = bloodPressure("Pre-dialysis BP", in.PreBP); err != nil {
		return Session{}, err
	}
	if s.PostSys, s.PostDia, err = bloodPressure("Post-dialysis BP", in.PostBP); err != nil {
		return Session{}, err
	}
	if s.HeparinIU, s.HeparinSet, err = field("Heparin (IU)", in.Heparin, 0, 0, 100000, false); err != nil {
		return Session{}, err
	}
	if s.Minutes, _, err = field("Session length (minutes)", in.Minutes, 0, 10, 720, true); err != nil {
		return Session{}, err
	}
	var hasPre, hasPost bool
	if s.PreUrea10, hasPre, err = field("Pre-dialysis urea", in.PreUrea, 1, 1, 5000, false); err != nil {
		return Session{}, err
	}
	if s.PostUrea10, hasPost, err = field("Post-dialysis urea", in.PostUrea, 1, 1, 5000, false); err != nil {
		return Session{}, err
	}
	if hasPre != hasPost {
		return Session{}, fmt.Errorf("give both pre- and post-dialysis urea, or neither: Kt/V needs the pair")
	}
	if hasPre {
		k, err := SinglePoolKtV(s.PreUrea10, s.PostUrea10, s.Minutes, s.PreWeightG, s.PostWeightG)
		if err != nil {
			return Session{}, err
		}
		s.KtV100 = k.Hundredths
	}
	if s.MachineKtV, _, err = field("Kt/V from the machine", in.MachineKtV, 2, 1, 500, false); err != nil {
		return Session{}, err
	}
	if s.TCV10, _, err = field("Bundle volume (ml)", in.TCV, 1, 10, 10000, false); err != nil {
		return Session{}, err
	}

	check, err := r.CheckUse(in.DialyzerID, p.ID, on, s.TCV10, s.Supersedes)
	if err != nil {
		return Session{}, err
	}
	if !check.OK {
		breach := strings.TrimSpace(in.BreachReason)
		if breach == "" {
			return Session{}, &StopError{Problems: check.Problems}
		}
		s.Breaches, s.Breach = check.Problems, breach
	}
	s.UseNumber, s.UseLimit = check.UseNumber, check.Limit
	s.KtVMin100 = r.Settings.KtVMin100
	s.Kit = append([]KitLine{}, r.Settings.Kit...)
	if original != nil {
		// A correction re-states a past session: it drew that day's kit and is judged against that day's floor.
		s.KtVMin100 = original.KtVMin100
		s.Kit = append([]KitLine{}, original.Kit...)
	}
	r.Sessions = append(r.Sessions, s)
	return s, nil
}

// VoidSession records that an entry should not have been made at all — a
// session typed against the wrong patient twice, say. The entry stays in the
// log, marked; it stops counting toward uses, stock and claims.
func (r *Register) VoidSession(id int, reason string, now time.Time) (Session, error) {
	target := r.session(id)
	if target == nil || target.Void {
		return Session{}, fmt.Errorf("no session entry %d to void", id)
	}
	if !r.effective()[id] {
		return Session{}, fmt.Errorf("entry %d has already been corrected or voided", id)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return Session{}, fmt.Errorf("say why the entry is void")
	}
	v := Session{ID: len(r.Sessions) + 1, Supersedes: id, Void: true, Reason: reason, RecordedAt: stamp(now),
		Date: target.Date, PatientID: target.PatientID, DialyzerID: target.DialyzerID, Kit: []KitLine{}}
	r.Sessions = append(r.Sessions, v)
	return v, nil
}

// SessionView is a log entry with what is worked out from it.
type SessionView struct {
	Session
	Counts       bool     `json:"counts"`
	SupersededBy int      `json:"supersededBy,omitempty"`
	UseNow       int      `json:"useNow"` // its place among the dialyzer's counted uses, by session date
	WeightLossG  int64    `json:"weightLossG"`
	UFGapML      int64    `json:"ufGapMl"` // weight lost (as ml) minus the UF goal
	URRTenths    int64    `json:"urrTenths"`
	Flags        []string `json:"flags"`
	PatientName  string   `json:"patientName"`
}

// Views lists every entry, newest first, each with its derived figures. A
// patient ID narrows it to one patient.
func (r *Register) Views(patientID string) []SessionView {
	eff := r.effective()
	by := map[int]int{}
	for _, s := range r.Sessions {
		if s.Supersedes != 0 {
			by[s.Supersedes] = s.ID
		}
	}
	useNow := map[int]int{}
	perDialyzer := map[string]int{}
	for _, s := range r.EffectiveSessions() {
		perDialyzer[s.DialyzerID]++
		useNow[s.ID] = perDialyzer[s.DialyzerID]
	}
	out := []SessionView{}
	for i := len(r.Sessions) - 1; i >= 0; i-- {
		s := r.Sessions[i]
		if patientID != "" && s.PatientID != patientID {
			continue
		}
		v := SessionView{Session: s, Counts: eff[s.ID], SupersededBy: by[s.ID], UseNow: useNow[s.ID], Flags: []string{}}
		if p := r.patient(s.PatientID); p != nil {
			v.PatientName = p.Name
		}
		if !s.Void {
			v.WeightLossG = s.PreWeightG - s.PostWeightG
			v.UFGapML = v.WeightLossG - s.UFGoalML
			if s.PreUrea10 > 0 {
				// Rounded half up, as SinglePoolKtV does, so the log shows the URR the entry form showed.
				v.URRTenths = ((s.PreUrea10-s.PostUrea10)*2000 + s.PreUrea10) / (2 * s.PreUrea10)
			}
			if len(s.Breaches) > 0 {
				v.Flags = append(v.Flags, "Recorded as a reuse-rule breach: "+s.Breach)
			}
			if v.WeightLossG < 0 {
				v.Flags = append(v.Flags, "Post-dialysis weight is higher than pre-dialysis weight: check both figures.")
			}
			best := s.KtV100
			if best == 0 {
				best = s.MachineKtV
			}
			switch {
			case best == 0:
				v.Flags = append(v.Flags, "No Kt/V recorded: adequacy not measured for this session.")
			case s.KtVMin100 > 0 && best < int64(s.KtVMin100):
				v.Flags = append(v.Flags, fmt.Sprintf("Kt/V %s is below the floor of %s that was set when recorded.", FormatFixed(best, 2), FormatFixed(int64(s.KtVMin100), 2)))
			}
		}
		out = append(out, v)
	}
	return out
}

// DialyzerStatus is a dialyzer with its uses counted from the log.
type DialyzerStatus struct {
	Dialyzer
	Uses    int         `json:"uses"`
	Limit   int         `json:"limit"`
	Retired *Retirement `json:"retired"`
	State   string      `json:"state"` // in-use, last-use, at-limit, over-limit, retired
	Message string      `json:"message"`
}

// DialyzerStatuses lists every dialyzer, newest first.
func (r *Register) DialyzerStatuses() []DialyzerStatus {
	uses := map[string]int{}
	for _, s := range r.EffectiveSessions() {
		uses[s.DialyzerID]++
	}
	out := []DialyzerStatus{}
	for i := len(r.Dialyzers) - 1; i >= 0; i-- {
		d := r.Dialyzers[i]
		st := DialyzerStatus{Dialyzer: d, Uses: uses[d.ID], Limit: r.Limit(d), Retired: r.retirement(d.ID)}
		switch {
		case st.Uses > st.Limit:
			st.State, st.Message = "over-limit", fmt.Sprintf("Used %d times against a limit of %d: discard, and review the breach.", st.Uses, st.Limit)
		case st.Retired != nil:
			st.State, st.Message = "retired", fmt.Sprintf("Discarded %s: %s", st.Retired.On, st.Retired.Reason)
		case st.Uses == st.Limit:
			st.State, st.Message = "at-limit", fmt.Sprintf("All %d permitted uses made: discard it.", st.Limit)
		case st.Uses == st.Limit-1:
			st.State, st.Message = "last-use", fmt.Sprintf("%d of %d uses made: the next use is the last.", st.Uses, st.Limit)
		default:
			st.State, st.Message = "in-use", fmt.Sprintf("%d of %d uses made.", st.Uses, st.Limit)
		}
		out = append(out, st)
	}
	return out
}
