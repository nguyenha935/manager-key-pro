package core

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Kết quả của lượt đếm token: hook trả lời ghi số, hook kết thúc ghi lỗi, và
// không đường nào đi tới cửa tính tiền. Xem request/count.go.

// countRow đọc những gì màn hình log đọc cho một lượt đếm.
type countRow struct {
	HTTPStatus int
	AuthID     string
	Detail     string
	Tokens     *int64
}

func (h *harness) countRow(requestID string) countRow {
	h.t.Helper()
	var r countRow
	if err := h.db.SQL().QueryRow(`
		SELECT r.http_status, r.selected_auth_id, r.error_detail,
		       (SELECT c.input_tokens FROM request_count_results c WHERE c.request_id = r.request_id)
		  FROM requests r WHERE r.request_id = ?`, requestID).
		Scan(&r.HTTPStatus, &r.AuthID, &r.Detail, &r.Tokens); err != nil {
		h.t.Fatalf("đọc lượt đếm %s: %v", requestID, err)
	}
	return r
}

// khôngTínhTiền khẳng định lượt đếm không để lại dấu nào trong sổ tiền.
func (h *harness) khôngTínhTiền(requestID string) {
	h.t.Helper()
	if n := h.countSettlements(requestID); n != 0 {
		h.t.Errorf("lượt đếm sinh %d dòng chốt, muốn 0", n)
	}
	if got := h.usedAmount(); got != 0 {
		h.t.Errorf("lượt đếm tiêu %d hạn mức, muốn 0", got)
	}
	if got := h.holdStatus(requestID); got != "" {
		h.t.Errorf("lượt đếm tạo phần giữ chỗ trạng thái %q", got)
	}
}

func TestLuotDemLoiGhiMaHTTPVaMaLoi(t *testing.T) {
	for _, tc := range []struct {
		tên, host string
		status    int
		lỗi       string
		mã        outcome.Code
	}{
		{"nhà cung cấp từ chối", "failed", 400, "prompt is too long", outcome.CodeUpstreamRejected},
		{"quá tải", "failed", 529, "overloaded", outcome.CodeUpstreamOverloaded},
		{"khách huỷ", "canceled", 0, "context canceled", outcome.CodeClientCanceled},
	} {
		t.Run(tc.tên, func(t *testing.T) {
			h := newHarness(t)
			h.attachCredit(10_000_000)
			h.admitCount("d1")
			h.complete("d1", tc.host, tc.status, tc.lỗi)

			row := h.requestRow("d1")
			if !row.HasFinal || row.Outcome != "failed" || row.ErrorCode != string(tc.mã) {
				t.Fatalf("lượt đếm = %+v, muốn đã đóng, failed, mã %s", row, tc.mã)
			}
			if row.FinalizedBy != "complete" {
				t.Errorf("đóng tại %q, muốn complete", row.FinalizedBy)
			}
			c := h.countRow("d1")
			if c.HTTPStatus != tc.status || c.Tokens != nil {
				t.Errorf("mã HTTP %d, số %v; muốn %d và không có số", c.HTTPStatus, c.Tokens, tc.status)
			}
			if c.Detail != tc.lỗi {
				t.Errorf("câu lỗi %q, muốn %q", c.Detail, tc.lỗi)
			}
			h.khôngTínhTiền("d1")
			if n := h.engine.InFlight(); n != 0 {
				t.Errorf("còn %d request trong bộ nhớ, muốn 0", n)
			}
		})
	}
}

func TestLuotDemDocHaiHinhDangThan(t *testing.T) {
	for _, tc := range []struct {
		tên, thân string
		số        int64
		có        bool
	}{
		{"Claude", `{"input_tokens":8538}`, 8538, true},
		{"Gemini", `{"totalTokens":77,"promptTokensDetails":[{"modality":"TEXT","tokenCount":77}]}`, 77, true},
		{"không đếm được gì", `{"input_tokens":0}`, 0, true},
		{"thân lạ", `{"foo":1}`, 0, false},
		{"không phải JSON", `oops`, 0, false},
	} {
		t.Run(tc.tên, func(t *testing.T) {
			h := newHarness(t)
			h.admitCount("d1")
			h.body("d1", 200, tc.thân)

			row := h.requestRow("d1")
			if row.Outcome != "ok" || row.ErrorCode != "" || row.FinalizedBy != "body" {
				t.Fatalf("lượt đếm = %+v, muốn ok tại body", row)
			}
			c := h.countRow("d1")
			if c.HTTPStatus != 200 {
				t.Errorf("mã HTTP %d, muốn 200", c.HTTPStatus)
			}
			switch {
			case tc.có && (c.Tokens == nil || *c.Tokens != tc.số):
				t.Errorf("số token %v, muốn %d", c.Tokens, tc.số)
			case !tc.có && c.Tokens != nil:
				t.Errorf("số token %d, muốn không có số", *c.Tokens)
			}
		})
	}
}

// Thân trả về mã lỗi thì lượt đếm thất bại, kể cả khi thân mang một con số.
func TestLuotDemThanMaLoiLaThatBai(t *testing.T) {
	h := newHarness(t)
	h.admitCount("d1")
	h.body("d1", 500, `{"input_tokens":12}`)

	row := h.requestRow("d1")
	if row.Outcome != "failed" || row.ErrorCode != string(outcome.CodeUpstreamError) {
		t.Fatalf("lượt đếm = %+v, muốn failed upstream_error", row)
	}
	if c := h.countRow("d1"); c.HTTPStatus != 500 || c.Tokens != nil {
		t.Errorf("mã HTTP %d, số %v; muốn 500 và không có số", c.HTTPStatus, c.Tokens)
	}
}

// Credential, khung luồng, và lượt kết thúc tới sau đều không chạm lượt đếm.
func TestLuotDemKhongNhanCredentialKhungLuongHayKetThucMuon(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(10_000_000)
	h.admitCount("d1")

	h.picked("d1", "claude:oauth:A")
	// Khung cuối của luồng là đường tới cửa tính tiền. Bản không gác sẽ chốt
	// 100 token vào và 20 ra của một câu nhắc chưa từng gửi đi.
	h.chunk("d1", 0, frameStart(100, 0))
	h.chunk("d1", 1, frameDelta(20))
	h.chunk("d1", 2, frameStop)
	if row := h.requestRow("d1"); row.HasFinal {
		t.Fatalf("khung luồng đã đóng lượt đếm: %+v", row)
	}

	h.body("d1", 200, `{"input_tokens":8538}`)
	trước := h.requestRow("d1")
	h.complete("d1", "failed", 502, "đứt")
	sau := h.requestRow("d1")
	if sau != trước {
		t.Errorf("lượt kết thúc tới sau đổi hàng: %+v thành %+v", trước, sau)
	}

	c := h.countRow("d1")
	if c.AuthID != "" {
		t.Errorf("lượt đếm ghi credential %q, muốn rỗng", c.AuthID)
	}
	if c.Tokens == nil || *c.Tokens != 8538 {
		t.Errorf("số token %v, muốn 8538", c.Tokens)
	}
	h.khôngTínhTiền("d1")
}

// Cổng chọn credential của chính plugin từ chối thì lượt đếm mang đúng mã ấy,
// không phải mã đổ cho nhà cung cấp.
func TestLuotDemMangMaTuChoiCuaCongChonCredential(t *testing.T) {
	h := newHarness(t)
	h.admitCount("d1")
	if !h.engine.NoteSchedulerRefusal("d1", outcome.CodeBindingUnavailable) {
		t.Fatal("không gắn được mã từ chối vào lượt đếm đang chạy")
	}
	h.complete("d1", "failed", 503, "no credential")

	if row := h.requestRow("d1"); row.ErrorCode != string(outcome.CodeBindingUnavailable) {
		t.Fatalf("mã lỗi %q, muốn %s", row.ErrorCode, outcome.CodeBindingUnavailable)
	}
}

// Lượt đếm còn treo khi tiến trình dừng được đóng ở lần khởi động sau, không
// sinh dòng tiền nào.
func TestDongLuotDemConTreoLucKhoiDong(t *testing.T) {
	h := newHarness(t)
	h.admitCount("d1")

	n, err := h.engine.CloseOrphans()
	if err != nil {
		t.Fatalf("đóng request còn treo: %v", err)
	}
	if n != 1 {
		t.Errorf("đóng %d request, muốn 1", n)
	}
	row := h.requestRow("d1")
	if !row.HasFinal || row.Outcome != "failed" ||
		row.ErrorCode != string(outcome.CodePluginRestarted) || row.FinalizedBy != "boot" {
		t.Fatalf("lượt đếm = %+v, muốn failed plugin_restarted tại boot", row)
	}
	h.khôngTínhTiền("d1")
}

// TestLuotDemMatCaHaiHookDuocVongDonDong: máy chủ huỷ được cả hook thân lẫn hook kết thúc.
// Lượt đếm không ai đóng thì hiện "đang chạy" mãi, và phép chờ máy im trước lúc deploy
// không bao giờ thấy máy rảnh.
func TestLuotDemMatCaHaiHookDuocVongDonDong(t *testing.T) {
	h := newHarness(t)
	h.admitCount("d1")
	if n := h.engine.SettleStale(store.Now(), request.StaleAfter); n != 0 {
		t.Fatalf("vòng dọn đóng %d lượt vừa tới, muốn 0", n)
	}
	if n := h.engine.SettleStale(store.Now()+2*request.StaleAfter.Milliseconds(), request.StaleAfter); n != 1 {
		t.Errorf("vòng dọn đóng %d lượt im quá hạn, muốn 1", n)
	}
	if r := h.requestRow("d1"); r.Outcome != "failed" || r.FinalizedBy != "stale" {
		t.Errorf("lượt đếm = %+v, muốn failed tại stale", r)
	}
	if n := h.engine.InFlight(); n != 0 {
		t.Errorf("còn %d request trong bộ nhớ, muốn 0", n)
	}
	h.khôngTínhTiền("d1")
}

// TestLuotDemGhiHongThiDongLai: cơ sở dữ liệu bận đúng lúc ghi kết quả. Kết quả chỉ nằm
// trong bộ nhớ, nên lần ghi sau, đi từ đường nào, cũng phải ghi đúng kết quả ấy: hook
// kết thúc tới sau không mang số token.
func TestLuotDemGhiHongThiDongLai(t *testing.T) {
	for tên, ghiLại := range map[string]func(h *harness){
		"hook kết thúc": func(h *harness) { h.complete("d1", "succeeded", 200, "") },
		"vòng dọn": func(h *harness) {
			if n := h.engine.SettleStale(store.Now(), request.StaleAfter); n != 1 {
				h.t.Errorf("vòng dọn đóng %d lượt, muốn 1", n)
			}
		},
		"tắt plugin": func(h *harness) { h.engine.Flush() },
	} {
		t.Run(tên, func(t *testing.T) {
			h := newHarness(t)
			h.admitCount("d1")
			chặn := func(câu string) {
				if _, err := h.db.SQL().Exec(câu); err != nil {
					t.Fatal(err)
				}
			}
			chặn(`CREATE TRIGGER ban BEFORE UPDATE ON requests BEGIN SELECT RAISE(ABORT, 'database is locked'); END`)
			h.body("d1", 200, `{"input_tokens":8538}`)
			h.complete("d1", "succeeded", 200, "")
			if h.requestRow("d1").HasFinal {
				t.Fatal("tiền đề sai: hai lần ghi đầu phải hỏng")
			}
			chặn(`DROP TRIGGER ban`)

			ghiLại(h)
			if r := h.requestRow("d1"); r.Outcome != "ok" || r.FinalizedBy != "body" {
				t.Errorf("lượt đếm = %+v, muốn ok tại body", r)
			}
			if c := h.countRow("d1"); c.Tokens == nil || *c.Tokens != 8538 {
				t.Errorf("số token %v, muốn 8538", c.Tokens)
			}
			if n := h.engine.InFlight(); n != 0 {
				t.Errorf("còn %d request trong bộ nhớ, muốn 0", n)
			}
			h.khôngTínhTiền("d1")
		})
	}
}
