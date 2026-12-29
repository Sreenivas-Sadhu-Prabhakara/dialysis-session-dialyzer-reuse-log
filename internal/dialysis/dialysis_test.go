package dialysis

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 20, 10, 0, 0, 0, time.Local)

// centre is a register with a five-use limit, two patients and one dialyzer for P001.
func centre(t *testing.T) *Register {
	t.Helper()
	r := New()
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "PMNDP Operational Guidelines"}, now); err != nil {
		t.Fatal(err)
	}
	mustPatient(t, r, PatientInput{Name: "Asha Rao", Scheme: SchemePMJAY, BeneficiaryID: "PMJAY-1"})
	mustPatient(t, r, PatientInput{Name: "Imran Shaikh", Scheme: SchemePMNDP, BeneficiaryID: "BPL-9"})
	if _, err := r.LabelDialyzer(DialyzerInput{PatientID: "P001", Model: "F6", LabelledOn: "2026-12-01"}, now); err != nil {
		t.Fatal(err)
	}
	return r
}

func mustPatient(t *testing.T, r *Register, in PatientInput) Patient {
	t.Helper()
	p, err := r.SavePatient(in, now)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func input(patient, dialyzer, date string) SessionInput {
	return SessionInput{Date: date, PatientID: patient, DialyzerID: dialyzer, PreWeight: "73.0", PostWeight: "70.0",
		UFGoal: "3000", PreBP: "150/90", PostBP: "130/80", Heparin: "5,000", Minutes: "240"}
}

func record(t *testing.T, r *Register, in SessionInput) Session {
	t.Helper()
	s, err := r.RecordSession(in, now)
	if err != nil {
		t.Fatalf("record %+v: %v", in, err)
	}
	return s
}

func uses(r *Register, id string) int {
	for _, d := range r.DialyzerStatuses() {
		if d.ID == id {
			return d.Uses
		}
	}
	return -1
}

// ---------- typed numbers (trap 25) ----------

func TestParseFixedCommas(t *testing.T) {
	good := map[string]int64{"1,500": 150000, "1500": 150000, "1,00,000": 10000000, "100,000": 10000000, "10,00,000.50": 100000050, "₹2,000.5": 200050, ".5": 50}
	for in, want := range good {
		if got, err := ParseFixed(in, 2); err != nil || got != want {
			t.Errorf("ParseFixed(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"1,5", "1,00,00", "80,50", "72,4", "1,0000", "1.2.3", "-5", "", "abc", "1.234"} {
		if got, err := ParseFixed(in, 2); err == nil {
			t.Errorf("ParseFixed(%q) = %d, want a refusal", in, got)
		}
	}
	if _, err := ParseFixed("80,50", 2); err == nil || !strings.Contains(err.Error(), "80,50") {
		t.Errorf("the refusal must quote what was typed, got %v", err)
	}
}

func TestFormatFixedRoundTrips(t *testing.T) {
	for _, places := range []int{0, 1, 2, 3} {
		for _, n := range []int64{0, 5, 72450, 100000050, 9} {
			back, err := ParseFixed(FormatFixed(n, places), places)
			if err != nil || back != n {
				t.Errorf("round trip %d at %d places: %q read back as %d, %v", n, places, FormatFixed(n, places), back, err)
			}
		}
	}
	if got := Rupees(12345678); got != "₹1,23,456.78" {
		t.Errorf("Rupees = %s", got)
	}
}

func TestSlippedDecimalInAWeightIsRefused(t *testing.T) {
	r := centre(t)
	in := input("P001", "D0001", "2026-12-02")
	in.PreWeight = "724"
	if _, err := r.RecordSession(in, now); err == nil {
		t.Fatal("a 724 kg pre-weight was accepted")
	}
	in.PreWeight = "72,4"
	if _, err := r.RecordSession(in, now); err == nil {
		t.Fatal("a decimal comma was read as a number")
	}
}

// ---------- Kt/V against a hand calculation ----------

func TestKtVHandCalculation(t *testing.T) {
	// R = 21/70 = 0.3, t = 4 h, UF = 3 kg, W = 70 kg.
	// −ln(0.3 − 0.032) = −ln(0.268) = 1.31677; (4 − 1.05) × 3/70 = 0.12643; sum 1.44320 → 1.44.
	k, err := SinglePoolKtV(700, 210, 240, 73000, 70000)
	if err != nil {
		t.Fatal(err)
	}
	if k.Hundredths != 144 || k.URRTenths != 700 {
		t.Fatalf("got Kt/V %d/100, URR %d/10; want 144 and 700", k.Hundredths, k.URRTenths)
	}
	if _, err := SinglePoolKtV(210, 700, 240, 73000, 70000); err == nil {
		t.Fatal("swapped samples gave a Kt/V")
	}
	if _, err := SinglePoolKtV(700, 700, 240, 73000, 70000); err == nil {
		t.Fatal("equal urea gave a Kt/V")
	}
	if _, err := SinglePoolKtV(100, 5, 720, 73000, 70000); err == nil {
		t.Fatal("R − 0.008t ≤ 0 was not refused")
	}
}

func TestKtVBelowFloorIsFlaggedAgainstFloorAtRecording(t *testing.T) {
	r := centre(t)
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "x", KtVMin100: 120, KtVSource: "KDOQI 2015"}, now); err != nil {
		t.Fatal(err)
	}
	in := input("P001", "D0001", "2026-12-02")
	in.PreUrea, in.PostUrea = "70", "40" // R 0.571 → Kt/V about 0.78
	record(t, r, in)
	// Relaxing the floor afterwards must not clear the flag on a past session.
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "x"}, now); err != nil {
		t.Fatal(err)
	}
	v := r.Views("")[0]
	if !hasFlag(v.Flags, "below the floor of 1.20") {
		t.Fatalf("flags %v", v.Flags)
	}
}

func TestNoKtVIsSaidNotHidden(t *testing.T) {
	r := centre(t)
	record(t, r, input("P001", "D0001", "2026-12-02"))
	if !hasFlag(r.Views("")[0].Flags, "adequacy not measured") {
		t.Fatal("a session with no Kt/V read as adequate")
	}
}

func hasFlag(flags []string, part string) bool {
	for _, f := range flags {
		if strings.Contains(f, part) {
			return true
		}
	}
	return false
}

// ---------- the reuse gate ----------

func TestReuseLimitCountsTheFirstUse(t *testing.T) {
	r := centre(t)
	for i := 1; i <= 5; i++ {
		s := record(t, r, input("P001", "D0001", "2026-12-0"+string(rune('1'+i))))
		if s.UseNumber != i || s.UseLimit != 5 {
			t.Fatalf("session %d recorded as use %d of %d", i, s.UseNumber, s.UseLimit)
		}
	}
	_, err := r.RecordSession(input("P001", "D0001", "2026-12-08"), now)
	var stop *StopError
	if !errors.As(err, &stop) {
		t.Fatalf("a sixth use with a five-use limit was not stopped: %v", err)
	}
	if uses(r, "D0001") != 5 {
		t.Fatal("the refused use was counted")
	}
}

func TestLastPermittedUseIsAnnounced(t *testing.T) {
	r := centre(t)
	for i := 1; i <= 4; i++ {
		record(t, r, input("P001", "D0001", "2026-12-0"+string(rune('1'+i))))
	}
	c, err := r.CheckUse("D0001", "P001", "2026-12-09", 0, 0)
	if err != nil || !c.OK || c.UseNumber != 5 || !hasFlag(c.Notes, "last permitted use") {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestDialyzerOfAnotherPatientIsStopped(t *testing.T) {
	r := centre(t)
	_, err := r.RecordSession(input("P002", "D0001", "2026-12-02"), now)
	var stop *StopError
	if !errors.As(err, &stop) || !strings.Contains(stop.Problems[0], "labelled for P001 Asha Rao") {
		t.Fatalf("cross-patient use: %v", err)
	}
}

func TestSingleUsePatientCannotReuse(t *testing.T) {
	r := centre(t)
	mustPatient(t, r, PatientInput{Name: "Kiran Das", Scheme: SchemePMNDP, SingleUse: true, SingleUseReason: "HBsAg positive"})
	d, err := r.LabelDialyzer(DialyzerInput{PatientID: "P003", Model: "F6", LabelledOn: "2026-12-01"}, now)
	if err != nil || d.MaxUses != 1 {
		t.Fatalf("%+v %v", d, err)
	}
	record(t, r, input("P003", d.ID, "2026-12-02"))
	if _, err := r.RecordSession(input("P003", d.ID, "2026-12-04"), now); err == nil {
		t.Fatal("a single-use patient's dialyzer was reused")
	}
	// Marking an existing patient single-use applies to dialyzers already labelled.
	if _, err := r.SavePatient(PatientInput{ID: "P001", Name: "Asha Rao", Scheme: SchemePMJAY, BeneficiaryID: "PMJAY-1", SingleUse: true, SingleUseReason: "HCV positive"}, now); err != nil {
		t.Fatal(err)
	}
	record(t, r, input("P001", "D0001", "2026-12-02"))
	if _, err := r.RecordSession(input("P001", "D0001", "2026-12-04"), now); err == nil {
		t.Fatal("single-use did not apply to an existing dialyzer")
	}
}

func TestNoLimitSetMeansNoLabelling(t *testing.T) {
	r := New()
	mustPatient(t, r, PatientInput{Name: "Asha Rao", Scheme: SchemePMJAY})
	if _, err := r.LabelDialyzer(DialyzerInput{PatientID: "P001", Model: "F6"}, now); err == nil {
		t.Fatal("a dialyzer was labelled with no reuse limit set")
	}
	if err := r.SetSettings(Settings{MaxUses: 5}, now); err == nil {
		t.Fatal("a reuse limit without a source was accepted")
	}
}

func TestLimitCanTightenButNeverRelaxAnExistingDialyzer(t *testing.T) {
	r := centre(t)
	if err := r.SetSettings(Settings{MaxUses: 10, MaxUsesSource: "new policy"}, now); err != nil {
		t.Fatal(err)
	}
	if got := r.Limit(r.Dialyzers[0]); got != 5 {
		t.Fatalf("raising the setting raised a labelled dialyzer's limit to %d", got)
	}
	if err := r.SetSettings(Settings{MaxUses: 3, MaxUsesSource: "tighter"}, now); err != nil {
		t.Fatal(err)
	}
	if got := r.Limit(r.Dialyzers[0]); got != 3 {
		t.Fatalf("lowering the setting left the limit at %d", got)
	}
	if len(r.Changes) < 3 || !strings.Contains(r.Changes[len(r.Changes)-1].What, "10 total uses (new policy) → 3") {
		t.Fatalf("the change was not logged: %+v", r.Changes)
	}
}

func TestBundleVolumeThreshold(t *testing.T) {
	r := centre(t)
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "x", MinTCVPercent: 80, TCVSource: "PMNDP"}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.LabelDialyzer(DialyzerInput{PatientID: "P001", Model: "F6", LabelledOn: "2026-12-01"}, now); err == nil {
		t.Fatal("no baseline volume accepted while the threshold is set")
	}
	d, err := r.LabelDialyzer(DialyzerInput{PatientID: "P001", Model: "F6", LabelledOn: "2026-12-01", BaselineTCV: "100.0"}, now)
	if err != nil {
		t.Fatal(err)
	}
	record(t, r, input("P001", d.ID, "2026-12-02")) // first use: no measurement needed
	in := input("P001", d.ID, "2026-12-04")
	if _, err := r.RecordSession(in, now); err == nil {
		t.Fatal("a reuse with no bundle volume measured was accepted")
	}
	in.TCV = "79.9"
	if _, err := r.RecordSession(in, now); err == nil {
		t.Fatal("79.9% of baseline was accepted")
	}
	in.TCV = "80.0" // exactly the threshold is still in use
	record(t, r, in)
}

func TestBreachIsRecordedNotHidden(t *testing.T) {
	r := centre(t)
	in := input("P002", "D0001", "2026-12-02")
	in.BreachReason = "picked from the wrong shelf; patient informed, doctor reviewed"
	s := record(t, r, in)
	if len(s.Breaches) == 0 {
		t.Fatal("no breach on the entry")
	}
	if !hasFlag(r.Views("")[0].Flags, "breach") {
		t.Fatal("the breach is not shown")
	}
	c, _ := r.MonthlyClaim("2026-12", SchemePMNDP, now)
	if c.Breaches != 1 {
		t.Fatal("the claim does not mention the breach")
	}
}

func TestFutureSessionRefused(t *testing.T) {
	r := centre(t)
	if _, err := r.RecordSession(input("P001", "D0001", "2026-12-21"), now); err == nil {
		t.Fatal("a session dated tomorrow was accepted")
	}
	if _, err := r.RecordSession(input("P001", "D0001", "2026-11-30"), now); err == nil {
		t.Fatal("a session before the dialyzer was labelled was accepted")
	}
}

// ---------- corrections and replay ----------

func TestCorrectionDoesNotCountAsAnotherUse(t *testing.T) {
	r := centre(t)
	var last Session
	for i := 1; i <= 5; i++ {
		last = record(t, r, input("P001", "D0001", "2026-12-0"+string(rune('1'+i))))
	}
	fix := input("P001", "D0001", "2026-12-06")
	fix.Supersedes, fix.Reason, fix.PostWeight = last.ID, "post weight misread", "70.5"
	record(t, r, fix)
	if uses(r, "D0001") != 5 {
		t.Fatalf("uses = %d after a correction", uses(r, "D0001"))
	}
	if _, err := r.RecordSession(SessionInput{Supersedes: last.ID, Reason: "again"}, now); err == nil {
		t.Fatal("a superseded entry was corrected a second time")
	}
}

func TestLateCorrectionGivesSameTotalsAsInOrder(t *testing.T) {
	build := func(late bool) (*Register, Claim) {
		r := centre(t)
		if _, err := r.AddRate(RateInput{Scheme: SchemePMJAY, Amount: "1,500", EffectiveFrom: "2026-01-01", Source: "State list", SourceVersion: "2026-01-01"}, now); err != nil {
			t.Fatal(err)
		}
		a := record(t, r, input("P001", "D0001", "2026-12-02"))
		wrong := input("P002", "D0001", "2026-12-04") // typed against the wrong patient...
		wrong.BreachReason = "data entry"
		if !late {
			r.VoidSession(record(t, r, wrong).ID, "wrong patient", now)
			record(t, r, input("P001", "D0001", "2026-12-06"))
		} else {
			w := record(t, r, wrong)
			record(t, r, input("P001", "D0001", "2026-12-06"))
			r.VoidSession(w.ID, "wrong patient", now)
		}
		fix := input("P001", "D0001", "2026-12-02")
		fix.Supersedes, fix.Reason = a.ID, "date check"
		record(t, r, fix)
		c, _ := r.MonthlyClaim("2026-12", SchemePMJAY, now)
		return r, c
	}
	r1, c1 := build(false)
	r2, c2 := build(true)
	if c1.TotalPaise != c2.TotalPaise || c1.Sessions != c2.Sessions || uses(r1, "D0001") != uses(r2, "D0001") {
		t.Fatalf("in order: %d sessions ₹%d %d uses; late: %d sessions ₹%d %d uses",
			c1.Sessions, c1.TotalPaise, uses(r1, "D0001"), c2.Sessions, c2.TotalPaise, uses(r2, "D0001"))
	}
	if c1.TotalPaise != 300000 || uses(r1, "D0001") != 2 {
		t.Fatalf("want 2 sessions at ₹1,500 = 300000 paise and 2 uses, got %d and %d", c1.TotalPaise, uses(r1, "D0001"))
	}
}

func TestCorrectionKeepsTheSchemeItWasRecordedUnder(t *testing.T) {
	r := centre(t)
	s := record(t, r, input("P001", "D0001", "2026-12-02"))
	mustPatient(t, r, PatientInput{ID: "P001", Name: "Asha Rao", Scheme: SchemeSelf})
	fix := input("P001", "D0001", "2026-12-02")
	fix.Supersedes, fix.Reason = s.ID, "BP misread"
	c := record(t, r, fix)
	if c.Scheme != SchemePMJAY || c.BeneficiaryID != "PMJAY-1" {
		t.Fatalf("correction re-billed to %s %q", c.Scheme, c.BeneficiaryID)
	}
}

// ---------- billing ----------

func TestUnpricedSessionIsNeverPricedAtZero(t *testing.T) {
	r := centre(t)
	record(t, r, input("P001", "D0001", "2026-12-02"))
	c, err := r.MonthlyClaim("2026-12", SchemePMJAY, now)
	if err != nil {
		t.Fatal(err)
	}
	if c.Unpriced != 1 || c.Complete || !strings.HasPrefix(c.Status, "INCOMPLETE") || len(c.Rows[0].Problems) == 0 {
		t.Fatalf("%+v", c)
	}
}

func TestRateInForceOnTheSessionDate(t *testing.T) {
	r := centre(t)
	add := func(amount, from string, confirm bool) error {
		_, err := r.AddRate(RateInput{Scheme: SchemePMJAY, PackageCode: "HD", Amount: amount, EffectiveFrom: from, Source: "State list", SourceVersion: "2026-11-01", Confirm: confirm}, now)
		return err
	}
	if err := add("1,500", "2026-04-01", false); err != nil {
		t.Fatal(err)
	}
	if err := add("2,000", "2026-12-05", false); err != nil {
		t.Fatal(err)
	}
	record(t, r, input("P001", "D0001", "2026-12-02"))
	record(t, r, input("P001", "D0001", "2026-12-05"))
	c, _ := r.MonthlyClaim("2026-12", SchemePMJAY, now)
	if c.TotalPaise != 350000 || !c.Complete {
		t.Fatalf("want ₹1,500 + ₹2,000 = 350000 paise, got %d (%s)", c.TotalPaise, c.Status)
	}
	// A correction of the 5 December rate reprices a recorded session: it must be named first.
	err := add("2,100", "2026-12-05", false)
	var rep *RepriceError
	if !errors.As(err, &rep) || len(rep.Sessions) != 1 || rep.Sessions[0].OldPaise != 200000 || rep.Months[0] != "2026-12" {
		t.Fatalf("reprice not named: %v", err)
	}
	if len(r.Rates) != 2 {
		t.Fatal("the refused rate was saved anyway")
	}
	if err := add("2,100", "2026-12-05", true); err != nil {
		t.Fatal(err)
	}
	c, _ = r.MonthlyClaim("2026-12", SchemePMJAY, now)
	if c.TotalPaise != 360000 {
		t.Fatalf("after correction %d", c.TotalPaise)
	}
}

func TestRateNeedsASource(t *testing.T) {
	r := centre(t)
	if _, err := r.AddRate(RateInput{Scheme: SchemePMJAY, Amount: "1500", EffectiveFrom: "2026-01-01", SourceVersion: "2026-01-01"}, now); err == nil {
		t.Fatal("a rate with no source was accepted")
	}
	if _, err := r.AddRate(RateInput{Scheme: "nhm", Amount: "1500", EffectiveFrom: "2026-01-01", Source: "x", SourceVersion: "2026-01-01"}, now); err == nil {
		t.Fatal("an unknown scheme was accepted")
	}
}

func TestEmptyMonthDoesNotReadAsAllClear(t *testing.T) {
	r := centre(t)
	c, _ := r.MonthlyClaim("2026-11", SchemePMNDP, now)
	if c.Complete || !strings.Contains(c.Status, "not a check that none took place") {
		t.Fatalf("%+v", c)
	}
	if _, err := r.MonthlyClaim("2026-13", SchemePMNDP, now); err == nil {
		t.Fatal("month 13 accepted")
	}
}

func TestClaimCSVLayoutAndFormulaGuard(t *testing.T) {
	r := centre(t)
	mustPatient(t, r, PatientInput{Name: "=HYPERLINK(1)", Scheme: SchemePMJAY, BeneficiaryID: "x", ConfirmSimilar: true})
	d, _ := r.LabelDialyzer(DialyzerInput{PatientID: "P003", Model: "F6", LabelledOn: "2026-12-01"}, now)
	record(t, r, input("P003", d.ID, "2026-12-02"))
	c, _ := r.MonthlyClaim("2026-12", SchemePMJAY, now)
	out := string(ClaimCSV(c))
	if !strings.Contains(out, "not the PM-JAY Transaction Management System format") || !strings.Contains(out, "'=HYPERLINK") {
		t.Fatal(out)
	}
}

// ---------- stock ----------

func TestStockIsReplayedFromEntries(t *testing.T) {
	r := centre(t)
	lines, _ := r.AddItem("Blood line set", "set", false, now)
	needle, _ := r.AddItem("AV fistula needle", "piece", false, now)
	dz, _ := r.AddItem("Dialyzer F6", "piece", false, now)
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "x", Kit: []KitLine{{lines.ID, 1}, {needle.ID, 2}}}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddMove(lines.ID, MoveReceipt, "10", "2026-12-01", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.AddMove(needle.ID, MoveReceipt, "3", "2026-12-01", "", now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.LabelDialyzer(DialyzerInput{PatientID: "P001", Model: "F6", LabelledOn: "2026-12-01", DrawItemID: dz.ID}, now); err != nil {
		t.Fatal(err)
	}
	a := record(t, r, input("P001", "D0002", "2026-12-02"))
	record(t, r, input("P001", "D0002", "2026-12-04"))
	st := r.Stock()
	if st[0].OnHand != 8 || st[1].OnHand != -1 || !st[1].Negative || st[2].OnHand != -1 {
		t.Fatalf("%+v", st)
	}
	r.VoidSession(a.ID, "duplicate entry", now)
	st = r.Stock()
	if st[0].OnHand != 9 || st[1].OnHand != 1 {
		t.Fatalf("voiding did not give the kit back: %+v", st)
	}
	if _, err := r.AddMove(needle.ID, MoveCorrectSub, "1", "", "", now); err == nil {
		t.Fatal("a count correction without a note was accepted")
	}
}

func TestLookAlikeNames(t *testing.T) {
	r := centre(t)
	_, err := r.SavePatient(PatientInput{Name: "A. Rao", Scheme: SchemePMJAY}, now)
	var alike *LookAlikeError
	if !errors.As(err, &alike) || alike.Names[0] != "P001 Asha Rao" {
		t.Fatalf("A. Rao vs Asha Rao: %v", err)
	}
	if _, err := r.SavePatient(PatientInput{Name: "asha  rao", Scheme: SchemePMJAY, ConfirmSimilar: true}, now); err != nil {
		t.Fatal("a confirmed second Asha Rao was refused")
	}
	r.AddItem("Blood line set", "set", false, now)
	if _, err := r.AddItem("blood-line  SET", "set", true, now); err == nil {
		t.Fatal("the same item typed two ways became two items")
	}
	if _, err := r.AddItem("Blood line", "set", false, now); err == nil {
		t.Fatal("a near-duplicate item was added without a question")
	}
}

// ---------- found in review ----------

func TestSameSessionTwiceIsRefused(t *testing.T) {
	r := centre(t)
	if _, err := r.AddRate(RateInput{Scheme: SchemePMJAY, Amount: "1,500", EffectiveFrom: "2026-01-01", Source: "State list", SourceVersion: "2026-01-01"}, now); err != nil {
		t.Fatal(err)
	}
	first := record(t, r, input("P001", "D0001", "2026-12-03"))
	if _, err := r.RecordSession(input("P001", "D0001", "2026-12-03"), now); err == nil || !strings.Contains(err.Error(), "already records") {
		t.Fatalf("a double-clicked save was recorded again: %v", err)
	}
	if c, _ := r.MonthlyClaim("2026-12", SchemePMJAY, now); c.TotalPaise != 150000 || uses(r, "D0001") != 1 {
		t.Fatalf("one session billed %d paise and counted %d uses", c.TotalPaise, uses(r, "D0001"))
	}
	fix := input("P001", "D0001", "2026-12-03")
	fix.Supersedes, fix.Reason = first.ID, "BP misread"
	record(t, r, fix) // correcting it on the same day is not a duplicate
	record(t, r, input("P001", "D0001", "2026-12-05"))
}

func TestDialyzerDiscardedTodayIsStoppedToday(t *testing.T) {
	r := centre(t)
	last := record(t, r, input("P001", "D0001", "2026-12-20"))
	if err := r.RetireDialyzer("D0001", "", "leak test failed", now); err != nil { // Discard records today, 2026-12-20
		t.Fatal(err)
	}
	c, err := r.CheckUse("D0001", "P001", "2026-12-20", 0, 0)
	if err != nil || c.OK {
		t.Fatalf("a dialyzer discarded today read OK to connect today: %+v %v", c, err)
	}
	fix := input("P001", "D0001", "2026-12-20")
	fix.Supersedes, fix.Reason = last.ID, "weight misread"
	record(t, r, fix) // the use already logged that day can still be corrected
}

func TestCorrectionKeepsTheKitAndFloorItWasRecordedWith(t *testing.T) {
	r := centre(t)
	lines, _ := r.AddItem("Blood line set", "set", false, now)
	saline, _ := r.AddItem("Saline bottle", "bottle", false, now)
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "x", KtVMin100: 140, KtVSource: "x", Kit: []KitLine{{lines.ID, 1}}}, now); err != nil {
		t.Fatal(err)
	}
	s := record(t, r, input("P001", "D0001", "2026-12-02"))
	if err := r.SetSettings(Settings{MaxUses: 5, MaxUsesSource: "x", KtVMin100: 120, KtVSource: "x", Kit: []KitLine{{lines.ID, 1}, {saline.ID, 1}}}, now); err != nil {
		t.Fatal(err)
	}
	fix := input("P001", "D0001", "2026-12-02")
	fix.Supersedes, fix.Reason, fix.Note = s.ID, "note typo", "fixed"
	c := record(t, r, fix)
	if st := r.Stock(); st[0].SessionDraws != 1 || st[1].SessionDraws != 0 {
		t.Fatalf("correcting a note drew a kit the session never used: %+v", st)
	}
	if c.KtVMin100 != 140 {
		t.Fatalf("a correction was judged against a later, relaxed floor: %d", c.KtVMin100)
	}
}

func TestLogURRMatchesTheFormPreview(t *testing.T) {
	r := centre(t)
	in := input("P001", "D0001", "2026-12-02")
	in.PreUrea, in.PostUrea = "97.1", "34.0" // 64.98%
	s := record(t, r, in)
	k, _ := SinglePoolKtV(s.PreUrea10, s.PostUrea10, s.Minutes, s.PreWeightG, s.PostWeightG)
	if v := r.Views("")[0]; v.URRTenths != k.URRTenths || v.URRTenths != 650 {
		t.Fatalf("log URR %d, form URR %d, want 650", v.URRTenths, k.URRTenths)
	}
}
