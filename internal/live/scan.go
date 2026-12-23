package live

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/coder/websocket"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/scrub"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ScanReport là tóm tắt lượt quét cấu hình Gemini Live gần nhất.
type ScanReport struct {
	ScannedAt   int64  `json:"scanned_at"`
	Targets     int    `json:"targets"`
	Added       int    `json:"added"`
	Updated     int    `json:"updated"`
	Removed     int    `json:"removed"`
	ConfigError string `json:"config_error,omitempty"`
}

func (s *Service) targetMap() map[[2]string]extraprov.TargetRow {
	out := map[[2]string]extraprov.TargetRow{}
	if s == nil || s.DB == nil {
		return out
	}
	rows, err := extraprov.ListTargets(s.DB, extraprov.KindLive)
	if err != nil {
		return out
	}
	for _, tr := range rows {
		k := [2]string{tr.UnitID, strings.ToLower(tr.Model)}
		// Bí danh đổi mỗi chữ hoa thường thì có hai hàng; hàng đang hiện trên trang thắng
		// hàng chỉ còn để nhớ công tắc.
		if old, ok := out[k]; ok && old.SeenAt > 0 && tr.SeenAt == 0 {
			continue
		}
		out[k] = tr
	}
	return out
}

// Scan quét các model Gemini Live từ config.yaml và nguồn riêng mkp-live,
// đồng bộ vào extra_targets (kind = 'live'). Không mở kết nối mạng nào.
func (s *Service) Scan() (ScanReport, error) {
	now := store.Now()
	rep := ScanReport{ScannedAt: now}
	if s == nil || s.DB == nil {
		return rep, nil
	}
	// Đọc chặt, xem HostCache.Serving.
	host, err := s.hostCredentials()
	if errors.Is(err, errNoConfig) {
		err = nil
	}
	var units []extraprov.ScanUnit
	if err == nil {
		units, err = s.unitsFrom(host)
	}
	if err != nil {
		rep.ConfigError = err.Error()
		return rep, err
	}
	realtime, err := s.realtimeModels()
	if err != nil {
		return rep, err
	}
	marksList, err := extraprov.ListMarks(s.DB, extraprov.KindLive)
	if err != nil {
		return rep, err
	}
	marks := map[string]bool{}
	for _, m := range marksList {
		marks[strings.ToLower(m)] = true
	}

	unitsByID := make(map[string]extraprov.ScanUnit, len(units))
	var desired []extraprov.DesiredTarget
	seen := map[[2]string]bool{}
	for _, u := range units {
		unitsByID[u.UnitID] = u
		for _, m := range u.Models {
			name := strings.TrimSpace(m.Name)
			if name == "" || catalog.Excluded(u.Excluded, m) {
				continue
			}
			exposed := m.Exposed()
			key := [2]string{u.UnitID, strings.ToLower(exposed)}
			if seen[key] {
				continue
			}
			why := ""
			switch {
			case u.IsOwn:
				why = DetectedByOwn
			case marks[strings.ToLower(exposed)] || marks[strings.ToLower(name)]:
				why = DetectedByOperator
			case realtime[pricing.Canonical(name)] || realtime[pricing.Canonical(exposed)]:
				why = DetectedByRealtime
			case liveName(name) || liveName(exposed):
				why = DetectedByName
			default:
				continue
			}
			seen[key] = true
			desired = append(desired, extraprov.DesiredTarget{
				UnitID:     u.UnitID,
				Model:      exposed,
				Upstream:   name,
				Provider:   u.Provider,
				Dialect:    DialectGemini,
				DetectedBy: why,
			})
		}
	}

	sr, err := extraprov.SyncTargets(s.DB, extraprov.KindLive, desired, unitsByID, now)
	if err != nil {
		return rep, err
	}
	rep.Targets = sr.Total
	rep.Added = sr.Added
	rep.Updated = sr.Updated
	rep.Removed = sr.Removed
	return rep, nil
}

// Sync chỉ quét cấu hình vào extra_targets, TUYỆT ĐỐI không mở WebSocket nền.
func (s *Service) Sync(_ context.Context) {
	if s == nil {
		return
	}
	s.syncMu.Lock()
	defer s.syncMu.Unlock()
	s.syncing.Store(true)
	defer s.syncing.Store(false)
	rep, err := s.Scan()
	if err != nil && !errors.Is(err, errNoConfig) {
		logf("quét model Live: %v", err)
	}
	s.mu.Lock()
	s.last = rep
	s.mu.Unlock()
}

// SyncNow chạy ngay lượt quét cấu hình (không mở WebSocket nền).
func (s *Service) SyncNow(ctx context.Context) {
	s.Sync(ctx)
}

func (s *Service) SetEnabled(id, model string, on bool) error {
	if s == nil || s.DB == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	units, _, err := s.scanUnits()
	if err != nil {
		return err
	}
	return extraprov.SetEnabled(s.DB, extraprov.KindLive, units, id, model, on)
}

// SetMemberEnabled bật hoặc tắt đúng một khoá, xem extraprov.SetMemberEnabled.
func (s *Service) SetMemberEnabled(id, model string, on bool) error {
	if s == nil || s.DB == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	units, _, err := s.scanUnits()
	if err != nil {
		return err
	}
	return extraprov.SetMemberEnabled(s.DB, extraprov.KindLive, units, id, model, on)
}

func (s *Service) Mark(model string, on bool) error {
	if s == nil || s.DB == nil {
		return fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	return extraprov.SetMark(s.DB, extraprov.KindLive, model, on)
}

// Probe mở một kết nối WebSocket thật (chỉ khi người vận hành yêu cầu) gửi
// khung setup và chờ khung phản hồi đầu tiên, rồi đóng kết nối và lưu trạng thái.
func (s *Service) Probe(ctx context.Context, id, model string) (TargetView, error) {
	if s == nil || s.DB == nil {
		return TargetView{}, fmt.Errorf("chưa có kết nối cơ sở dữ liệu")
	}
	id = strings.TrimSpace(id)
	model = strings.TrimSpace(model)
	units, host, err := s.scanUnits()
	if err != nil {
		return TargetView{}, err
	}
	targets, err := extraprov.ListTargets(s.DB, extraprov.KindLive)
	if err != nil {
		return TargetView{}, err
	}
	unitByID := map[string]extraprov.ScanUnit{}
	for _, u := range units {
		unitByID[u.UnitID] = u
	}
	var chosen *extraprov.TargetRow
	var chosenUnit extraprov.ScanUnit
	for i := range targets {
		tr := targets[i]
		if !strings.EqualFold(tr.Model, model) {
			continue
		}
		u, ok := unitByID[tr.UnitID]
		if !ok {
			continue
		}
		if tr.UnitID == id || u.ContainsMember(id) {
			chosen = &targets[i]
			chosenUnit = u
			break
		}
	}
	if chosen == nil {
		return TargetView{}, invalid("không tìm thấy cặp Live %s / %s", id, model)
	}
	active := extraprov.ActiveMembers(chosenUnit, chosen.DisabledMembers)
	if len(active) == 0 {
		return TargetView{}, invalid("không có khoá đang bật nào để dò cho %s", chosen.Model)
	}

	setupPayload, _ := json.Marshal(map[string]any{
		"setup": map[string]any{
			"model": "models/" + chosen.Upstream,
		},
	})

	type answer struct {
		status int
		detail string
	}
	got, v := extraprov.ProbeKeys(ctx, active, func(mem extraprov.ResolvedMember) (answer, verdict) {
		cred := credFromUnitMember(chosenUnit, mem)
		dctx, cancel := context.WithTimeout(ctx, upstreamSetupWait)
		defer cancel()
		conn, hsStatus, errDial := s.dial(dctx, cred, host.ProxyURL, "v1beta")
		if errDial != nil {
			return answer{hsStatus, scrub.ScrubError(errDial.Error())}, classifyHandshake(hsStatus)
		}
		defer func() { _ = conn.CloseNow() }()
		if errW := conn.Write(dctx, websocket.MessageText, setupPayload); errW != nil {
			return answer{http.StatusBadGateway, scrub.ScrubError(errW.Error())}, verdictTransient
		}
		_, _, errR := conn.Read(dctx)
		if errR == nil {
			return answer{http.StatusOK, "setupComplete"}, extraprov.VerdictOK
		}
		code, reason := closeOf(errR)
		detail := scrub.ScrubError(reason)
		if detail == "" {
			detail = scrub.ScrubError(errR.Error())
		}
		return answer{statusOfClose(code), detail}, classifyClose(code, reason)
	})
	state := StateFailed
	switch v {
	case extraprov.VerdictOK:
		state = StateOK
	case verdictTransient:
		state = StatePending
	}
	status, detail := got.status, clipDetail(got.detail)

	now := store.Now()
	if errUpd := extraprov.RecordProbe(s.DB, extraprov.KindLive, chosen.UnitID, chosen.Model, extraprov.ProbeResult{
		Verdict: v, HTTPStatus: status, Detail: detail,
		Protocols: []extraprov.ProtocolRow{{
			Protocol: ProtocolBidi, State: state, HTTPStatus: status, Detail: detail, StateAt: now,
		}},
	}, now); errUpd != nil {
		return TargetView{}, errUpd
	}

	ov, errOv := s.Overview()
	if errOv != nil {
		return TargetView{}, errOv
	}
	for _, tv := range ov.Targets {
		if tv.CredentialID == chosen.UnitID && strings.EqualFold(tv.Model, chosen.Model) {
			return tv, nil
		}
	}
	return TargetView{
		CredentialID: chosen.UnitID, Provider: chosen.Provider, Model: chosen.Model,
		Upstream: chosen.Upstream, Dialect: DialectGemini, State: state,
		StateAt: now, HTTPStatus: status, Detail: detail,
	}, nil
}

// recordLiveOK đánh dấu cặp trong extra_targets là ok sau khi một phiên Live thật
// nhận setupComplete thành công (chỉ ghi nếu hàng đã tồn tại, chống mồ côi QA-73-1).
func (s *Service) recordLiveOK(unitID, baseModel string) {
	if s == nil || s.DB == nil || unitID == "" || baseModel == "" {
		return
	}
	now := store.Now()
	_ = extraprov.UpdateTargetOutcome(s.DB, extraprov.KindLive, unitID, baseModel,
		StateOK, http.StatusOK, "", 0, false, now, []extraprov.ProtocolRow{{
			Protocol:   ProtocolBidi,
			State:      StateOK,
			HTTPStatus: http.StatusOK,
			Detail:     "setupComplete",
			StateAt:    now,
		}})
}

func clipDetail(s string) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= 240 {
		return s
	}
	return string(r[:240]) + "…"
}
