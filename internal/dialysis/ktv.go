package dialysis

import (
	"fmt"
	"math"
)

// KtV is a single-pool Kt/V estimate and the urea reduction ratio worked out
// from the pre- and post-dialysis blood urea of one session.
type KtV struct {
	Hundredths int64  `json:"hundredths"` // spKt/V × 100, rounded half away from zero
	URRTenths  int64  `json:"urrTenths"`  // urea reduction ratio in tenths of a per cent
	Formula    string `json:"formula"`
}

// KtVFormula names the formula so every screen that shows a figure can say
// where it came from.
const KtVFormula = "Daugirdas second-generation spKt/V = −ln(R − 0.008 × t) + (4 − 3.5 × R) × UF ÷ W"

// SinglePoolKtV applies the Daugirdas second-generation formula (J Am Soc
// Nephrol 1993;4:1205–13):
//
//	spKt/V = −ln(R − 0.008·t) + (4 − 3.5·R) · UF / W
//
// R is post-urea ÷ pre-urea (the two must be in the same unit — BUN or urea,
// mg/dL or mmol/L — which is why the ratio, not either figure, is used), t is
// the session length in hours, UF the weight lost in kilograms and W the
// post-dialysis weight in kilograms.
//
// Inputs come as the tool stores them: urea in tenths, minutes, grams. A
// figure the formula cannot honestly produce is refused, not clamped.
func SinglePoolKtV(preUrea10, postUrea10, minutes, preWeightG, postWeightG int64) (KtV, error) {
	if preUrea10 <= 0 || postUrea10 <= 0 {
		return KtV{}, fmt.Errorf("both pre- and post-dialysis urea are needed to work out Kt/V")
	}
	if postUrea10 >= preUrea10 {
		return KtV{}, fmt.Errorf("post-dialysis urea (%s) is not lower than pre-dialysis urea (%s): check the two samples were not swapped, and that both are in the same unit", FormatFixed(postUrea10, 1), FormatFixed(preUrea10, 1))
	}
	if minutes <= 0 {
		return KtV{}, fmt.Errorf("the session length is needed to work out Kt/V")
	}
	if postWeightG <= 0 || preWeightG <= 0 {
		return KtV{}, fmt.Errorf("pre- and post-dialysis weights are needed to work out Kt/V")
	}
	r := float64(postUrea10) / float64(preUrea10)
	t := float64(minutes) / 60
	inner := r - 0.008*t
	if inner <= 0 {
		return KtV{}, fmt.Errorf("the urea ratio %.3f and a %d-minute session fall outside what the formula covers", r, minutes)
	}
	uf := float64(preWeightG-postWeightG) / 1000
	w := float64(postWeightG) / 1000
	v := -math.Log(inner) + (4-3.5*r)*uf/w
	if v <= 0 {
		return KtV{}, fmt.Errorf("the figures give a Kt/V of zero or less; check the weights and the urea values")
	}
	return KtV{
		Hundredths: int64(math.Round(v * 100)),
		URRTenths:  int64(math.Round((1 - r) * 1000)),
		Formula:    KtVFormula,
	}, nil
}
