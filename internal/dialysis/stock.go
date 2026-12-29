package dialysis

import (
	"fmt"
	"strings"
	"time"
)

// Item is one consumable the centre stocks, counted in whole units of its own.
type Item struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Unit      string `json:"unit"`
	CreatedAt string `json:"createdAt"`
}

// Move kinds. Every quantity is stored positive; the kind says which way it went.
const (
	MoveReceipt    = "receipt"           // came in
	MoveIssue      = "issue"             // went out other than through a session kit (spillage, a ward loan)
	MoveCorrectAdd = "correction-add"    // a physical count found more than the book
	MoveCorrectSub = "correction-remove" // a physical count found less than the book
)

// Move is one stock entry. Session kits and labelled dialyzers draw stock too,
// but those draws are worked out from the sessions and dialyzers themselves,
// so voiding a session gives its consumables back without a second entry.
type Move struct {
	ID         int    `json:"id"`
	ItemID     string `json:"itemId"`
	Kind       string `json:"kind"`
	Qty        int64  `json:"qty"`
	Date       Date   `json:"date"`
	RecordedAt string `json:"recordedAt"`
	Note       string `json:"note"`
}

// AddItem adds a consumable. A name that matches one already listed once
// case, spaces and punctuation are ignored is refused outright: two lines for
// one thing would split its stock in two.
func (r *Register) AddItem(name, unit string, confirmSimilar bool, now time.Time) (Item, error) {
	name = strings.Join(strings.Fields(name), " ")
	unit = strings.TrimSpace(unit)
	if Key(name) == "" {
		return Item{}, fmt.Errorf("the item's name is needed")
	}
	if unit == "" {
		return Item{}, fmt.Errorf("say what one unit of %s is (piece, set, cartridge, vial)", name)
	}
	var alike []string
	for _, it := range r.Items {
		if Key(it.Name) == Key(name) {
			return Item{}, fmt.Errorf("%q is already listed as %q", name, it.Name)
		}
		if LookAlike(it.Name, name) || strings.Contains(Key(it.Name), Key(name)) || strings.Contains(Key(name), Key(it.Name)) {
			alike = append(alike, it.Name)
		}
	}
	if len(alike) > 0 && !confirmSimilar {
		return Item{}, &LookAlikeError{What: "item", Names: alike}
	}
	it := Item{ID: fmt.Sprintf("I%02d", len(r.Items)+1), Name: name, Unit: unit, CreatedAt: stamp(now)}
	r.Items = append(r.Items, it)
	r.log(now, "Consumable %s %q (%s) added", it.ID, it.Name, it.Unit)
	return it, nil
}

func (r *Register) item(id string) *Item {
	for i := range r.Items {
		if r.Items[i].ID == id {
			return &r.Items[i]
		}
	}
	return nil
}

// AddMove records stock coming in or going out.
func (r *Register) AddMove(itemID, kind, qtyText, dateText, note string, now time.Time) (Move, error) {
	it := r.item(itemID)
	if it == nil {
		return Move{}, fmt.Errorf("choose the item")
	}
	switch kind {
	case MoveReceipt, MoveIssue, MoveCorrectAdd, MoveCorrectSub:
	default:
		return Move{}, fmt.Errorf("choose whether stock came in, went out, or is a count correction")
	}
	qty, _, err := field("Quantity", qtyText, 0, 1, 1000000, true)
	if err != nil {
		return Move{}, err
	}
	on, err := dayOrToday(dateText, now)
	if err != nil {
		return Move{}, err
	}
	note = strings.TrimSpace(note)
	if (kind == MoveCorrectAdd || kind == MoveCorrectSub || kind == MoveIssue) && note == "" {
		return Move{}, fmt.Errorf("say why: an issue or a count correction needs a note")
	}
	m := Move{ID: len(r.Moves) + 1, ItemID: it.ID, Kind: kind, Qty: qty, Date: on, RecordedAt: stamp(now), Note: note}
	r.Moves = append(r.Moves, m)
	return m, nil
}

// StockLine is one item's book stock, worked out from every entry.
type StockLine struct {
	Item
	Received      int64 `json:"received"`
	Issued        int64 `json:"issued"`
	SessionDraws  int64 `json:"sessionDraws"`
	DialyzerDraws int64 `json:"dialyzerDraws"`
	Corrections   int64 `json:"corrections"` // net, signed
	OnHand        int64 `json:"onHand"`
	Negative      bool  `json:"negative"`
}

// Stock replays receipts, issues, corrections, the kits of the sessions that
// count and the dialyzers labelled from stock. A negative figure is reported
// as it is: it means something was used that was never booked in.
func (r *Register) Stock() []StockLine {
	lines := make([]StockLine, len(r.Items))
	at := map[string]*StockLine{}
	for i, it := range r.Items {
		lines[i] = StockLine{Item: it}
		at[it.ID] = &lines[i]
	}
	for _, m := range r.Moves {
		l := at[m.ItemID]
		if l == nil {
			continue
		}
		switch m.Kind {
		case MoveReceipt:
			l.Received += m.Qty
		case MoveIssue:
			l.Issued += m.Qty
		case MoveCorrectAdd:
			l.Corrections += m.Qty
		case MoveCorrectSub:
			l.Corrections -= m.Qty
		}
	}
	for _, s := range r.EffectiveSessions() {
		for _, k := range s.Kit {
			if l := at[k.ItemID]; l != nil {
				l.SessionDraws += k.Qty
			}
		}
	}
	for _, d := range r.Dialyzers {
		if l := at[d.DrawItemID]; l != nil {
			l.DialyzerDraws++
		}
	}
	for i := range lines {
		l := &lines[i]
		l.OnHand = l.Received - l.Issued - l.SessionDraws - l.DialyzerDraws + l.Corrections
		l.Negative = l.OnHand < 0
	}
	return lines
}
