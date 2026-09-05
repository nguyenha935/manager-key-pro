package plugin

import (
	"encoding/json"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
)

// handleSchedulerPick applies per-key upstream account bindings (design §2.4).
// Only requests carrying an MKP key are handled; everything else falls through
// to the host scheduler so non-plugin traffic is untouched.
func handleSchedulerPick(payload []byte) ([]byte, error) {
	if app == nil {
		return okEnvelopeJSON(`{"Handled":false}`)
	}
	var req scheduler.PickRequest
	if errUnmarshal := json.Unmarshal(payload, &req); errUnmarshal != nil {
		return okEnvelopeJSON(`{"Handled":false}`)
	}
	plaintext := extractKey(req.Options.Headers, nil)
	if plaintext == "" {
		return okEnvelopeJSON(`{"Handled":false}`)
	}
	// Feed the upstream-account catalog. Fire-and-forget: the pick path must
	// never wait on a catalog write, and every pick is throttled per provider
	// inside HarvestCandidates anyway.
	if len(req.Candidates) > 0 {
		go catalog.HarvestCandidates(app.db, req)
	}
	decision := scheduler.HandlePick(app.db, req, crypto.HashKey(plaintext))
	if decision.Refuse {
		// Từ chối phải đi bằng ENVELOPE LỖI. Một PickResponse rỗng bị host đọc
		// thành "plugin không xử lý" và nó tự chọn credential — xem chú thích ở
		// scheduler.Decision.
		log.Printf("[mkp] pick refused: %s (%s) provider=%q model=%q",
			decision.Code, decision.Reason, req.Provider, req.Model)
		return errorEnvelopeStatus(decision.Code, decision.Reason, decision.Status), nil
	}
	return okEnvelopeJSON(scheduler.MarshalPick(decision.Resp))
}
