package billing

import (
	"encoding/json"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// PriceSnapshot freezes the effective rate and multiplier at admission.
// Reservations created before this field existed remain legacy and continue
// through the old path without being repriced.
type PriceSnapshot struct {
	Model             string  `json:"model"`
	InputPerMtok      float64 `json:"input_per_mtok"`
	OutputPerMtok     float64 `json:"output_per_mtok"`
	ReasoningPerMtok  float64 `json:"reasoning_per_mtok"`
	CacheReadPerMtok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMtok float64 `json:"cache_write_per_mtok"`
	PerCallCredit     float64 `json:"per_call_credit"`
	HoldMultiplier    float64 `json:"hold_multiplier"`
	Origin            string  `json:"origin"`
	Revision          string  `json:"pricing_revision"`
	Multiplier        float64 `json:"multiplier"`
}

func snapshotFromResolved(model string, r pricing.ResolvedPrice, multiplier float64) PriceSnapshot {
	return PriceSnapshot{Model: model, InputPerMtok: r.InputPerMtok, OutputPerMtok: r.OutputPerMtok, ReasoningPerMtok: r.ReasoningPerMtok, CacheReadPerMtok: r.CacheReadPerMtok, CacheWritePerMtok: r.CacheWritePerMtok, PerCallCredit: r.PerCallCredit, HoldMultiplier: r.HoldMultiplier, Origin: r.Origin, Revision: r.Revision, Multiplier: multiplier}
}

func priceFromSnapshot(s PriceSnapshot) Price {
	return Price{Model: s.Model, InputPerMtok: s.InputPerMtok, OutputPerMtok: s.OutputPerMtok, ReasoningPerMtok: s.ReasoningPerMtok, CacheReadPerMtok: s.CacheReadPerMtok, CacheWritePerMtok: s.CacheWritePerMtok, PerCallCredit: s.PerCallCredit, HoldMultiplier: s.HoldMultiplier}
}

func marshalSnapshot(s PriceSnapshot) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func unmarshalSnapshot(raw string) (PriceSnapshot, error) {
	var s PriceSnapshot
	err := json.Unmarshal([]byte(raw), &s)
	return s, err
}
