package api

import (
	"encoding/json"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Modal chi tiết một request đọc tiền và kết quả của TỪNG lượt gọi từ máy chủ.
// Mỗi ca dưới đây dựng đúng một hình dạng đo được trên dữ liệu thật.

type luotGoi struct {
	key, auth, model, alias, match string
	failed                         bool
	input                          int64
	at                             int64
}

type dongChot struct {
	key, kind, auth, model string
	cost                   int64
}

type chiTiet struct {
	Log         logRow          `json:"log"`
	Attempts    []attemptRow    `json:"attempts"`
	Settlements []settlementRow `json:"settlements"`
	Served      int64           `json:"served_attempt_id"`
	Unattached  int64           `json:"unattached_micro"`
	Unrecorded  *unrecordedCall `json:"unrecorded_call"`
	TraceGroup  json.RawMessage `json:"trace_group"`
}

// dựngChuỗi dựng một request đã chốt cùng các lượt gọi và dòng chốt của nó.
func dựngChuỗi(t *testing.T, db *store.DB, rid, outcome, code string, lượt []luotGoi, dòng []dongChot) {
	t.Helper()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.SQL().Exec(query, args...); err != nil {
			t.Fatalf("dựng dữ liệu thử: %v", err)
		}
	}
	now := store.Now()
	exec(`INSERT OR IGNORE INTO users (id, username, referral_code, created_at) VALUES ('u1','an','REF1',?)`, now)
	exec(`INSERT OR IGNORE INTO keys (id, user_id, key_hash, key_cipher, key_nonce, created_at, updated_at)
		VALUES ('k1','u1','hash',X'00',X'00',?,?)`, now, now)
	exec(`INSERT INTO requests (request_id, key_id, user_id, model_requested, model_resolved,
			started_at, finalized_at, outcome, error_code)
		VALUES (?,'k1','u1','claude-sonnet-4-5','claude-sonnet-4-5',?,?,?,?)`, rid, now, now, outcome, code)
	for _, l := range lượt {
		failed := 0
		if l.failed {
			failed = 1
		}
		exec(`INSERT INTO attempts (request_id, attempt_key, key_id, auth_id, provider, model, alias,
				failed, input, total, requested_at, match_method, received_at)
			VALUES (?,?,'k1',?,'kiro',?,?,?,?,?,?,?,?)`,
			rid, l.key, l.auth, l.model, l.alias, failed, l.input, l.input, l.at, l.match, l.at+10)
	}
	for _, d := range dòng {
		exec(`INSERT INTO settlements (request_id, attempt_key, kind, key_id, user_id, model, auth_id,
				cost_micro, settled_at)
			VALUES (?,?,?,'k1','u1',?,?,?,?)`, rid, d.key, d.kind, d.model, d.auth, d.cost, now)
	}
}

func đọcChiTiết(t *testing.T, app *App, rid string) chiTiet {
	t.Helper()
	status, body := call(t, app, "GET", "/logs/attempts?request_id="+rid, nil)
	if status != 200 {
		t.Fatalf("GET /logs/attempts trả %d: %s", status, body)
	}
	var out chiTiet
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("đọc chi tiết: %v", err)
	}
	// Bất biến của mọi ca: tiền các lượt cộng tiền ở mức request bằng tiền
	// của request.
	var tổng int64
	for _, a := range out.Attempts {
		tổng += a.CostMicro
	}
	if tổng+out.Unattached != out.Log.CostMicro {
		t.Fatalf("tiền các lượt %d + mức request %d khác chi phí request %d",
			tổng, out.Unattached, out.Log.CostMicro)
	}
	if out.TraceGroup != nil {
		t.Fatalf("còn trả trace_group: %s", out.TraceGroup)
	}
	return out
}

// TestLuotKhongCoChuMangTienVaKetQuaCuaRequest dựng lại một request thật:
// lượt gọi Kiro thành công theo mã request gốc, khách không nhận chữ nào, dòng
// chính hoàn nguyên và dòng thu chiều vào 43.836 micro. Bản trước hiện lượt ấy
// "Thành công" với $0 trong khi request "Thất bại" và đã thu.
func TestLuotKhongCoChuMangTienVaKetQuaCuaRequest(t *testing.T) {
	app := newTestApp(t)
	cre := "kiro-builder-id-d-0000000000-11111111.json"
	dựngChuỗi(t, app.DB, "r9e", "failed", "no_output",
		[]luotGoi{{key: cre + "@1000", auth: cre, model: "claude-sonnet-4.5", alias: "claude-sonnet-4-5",
			match: "trace_id", input: 14612, at: 1000}},
		[]dongChot{
			{key: "served", kind: "released", auth: cre, model: "claude-sonnet-4-5"},
			{key: "consumed", kind: "consumed_no_output", auth: cre, model: "claude-sonnet-4-5", cost: 43836},
		})

	d := đọcChiTiết(t, app, "r9e")
	a := d.Attempts[0]
	if a.CostMicro != 43836 || a.Verdict != verdictRequest {
		t.Fatalf("lượt gọi %d micro, kết quả %q: muốn 43836 và %q", a.CostMicro, a.Verdict, verdictRequest)
	}
	if d.Served != a.ID {
		t.Fatalf("lượt đã phục vụ %d, muốn %d", d.Served, a.ID)
	}
	for _, s := range d.Settlements {
		if s.AttemptID != a.ID {
			t.Fatalf("dòng %s gắn về lượt %d, muốn %d", s.AttemptKey, s.AttemptID, a.ID)
		}
	}
}

// TestLuotHongRoiThanhCong: lượt đầu hỏng trên một credential, máy chủ thử lại
// credential khác và lượt ấy phục vụ. Chỉ lượt sau mang tiền.
func TestLuotHongRoiThanhCong(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r2", "ok", "",
		[]luotGoi{
			{key: "A@1000", auth: "A", model: "m", alias: "m", match: "trace_id", failed: true, at: 1000},
			{key: "B@2000", auth: "B", model: "m", alias: "m", match: "trace_id", input: 900, at: 2000},
		},
		[]dongChot{{key: "served", kind: "served", auth: "B", model: "m", cost: 5000}})

	d := đọcChiTiết(t, app, "r2")
	if d.Attempts[0].Verdict != verdictFailed || d.Attempts[0].CostMicro != 0 {
		t.Fatalf("lượt hỏng: %q %d", d.Attempts[0].Verdict, d.Attempts[0].CostMicro)
	}
	if d.Attempts[1].Verdict != verdictRequest || d.Attempts[1].CostMicro != 5000 {
		t.Fatalf("lượt phục vụ: %q %d", d.Attempts[1].Verdict, d.Attempts[1].CostMicro)
	}
}

// TestLogCuKhongGhepChacThiTienOMucRequest: log trước phép ghép theo mã
// request gốc. Lượt gọi ghép bằng credential và thời điểm có thể là lượt của
// request bên cạnh, nên tiền nằm ở mức request và lượt nói rõ nó chưa ghép chắc.
func TestLogCuKhongGhepChacThiTienOMucRequest(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r3", "ok", "",
		[]luotGoi{{key: "A@1000", auth: "A", model: "m", alias: "m", match: "auth_id", input: 900, at: 1000}},
		[]dongChot{{key: "served", kind: "served", auth: "A", model: "m", cost: 4200}})

	d := đọcChiTiết(t, app, "r3")
	if d.Unattached != 4200 || d.Attempts[0].CostMicro != 0 || d.Attempts[0].Verdict != verdictUnlinked {
		t.Fatalf("mức request %d, lượt %d %q", d.Unattached, d.Attempts[0].CostMicro, d.Attempts[0].Verdict)
	}
	if d.Settlements[0].AttemptID != 0 {
		t.Fatalf("dòng chốt gắn về lượt %d", d.Settlements[0].AttemptID)
	}
}

// TestLuotDutRiengCoDongChotCuaNo: lượt hỏng trên credential khác đã trả chữ
// nên reconcileAttempt chốt riêng nó, khoá bằng attempt_key của chính lượt ấy.
func TestLuotDutRiengCoDongChotCuaNo(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r4", "ok", "",
		[]luotGoi{
			{key: "A@1000", auth: "A", model: "m", alias: "m", match: "trace_id", failed: true, input: 50, at: 1000},
			{key: "B@2000", auth: "B", model: "m", alias: "m", match: "trace_id", input: 900, at: 2000},
		},
		[]dongChot{
			{key: "A@1000", kind: "interrupted", auth: "A", model: "m", cost: 300},
			{key: "served", kind: "served", auth: "B", model: "m", cost: 1000},
		})

	d := đọcChiTiết(t, app, "r4")
	if d.Attempts[0].Verdict != verdictInterrupted || d.Attempts[0].CostMicro != 300 {
		t.Fatalf("lượt đứt: %q %d", d.Attempts[0].Verdict, d.Attempts[0].CostMicro)
	}
	if d.Attempts[1].Verdict != verdictRequest || d.Attempts[1].CostMicro != 1000 {
		t.Fatalf("lượt phục vụ: %q %d", d.Attempts[1].Verdict, d.Attempts[1].CostMicro)
	}
}

// TestDutSauKhiCoChuMaLuotBaoHong: request bị ngắt sau khi có chữ và máy chủ
// báo lượt gọi duy nhất là hỏng. Lượt ấy ghép theo mã request gốc, tức chính
// nó đã gửi chữ rồi mới đứt; tiền đi theo nó.
func TestDutSauKhiCoChuMaLuotBaoHong(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r5", "canceled", "interrupted_after_output",
		[]luotGoi{{key: "A@1000", auth: "A", model: "m", alias: "m", match: "trace_id", failed: true, at: 1000}},
		[]dongChot{{key: "served", kind: "interrupted", auth: "A", model: "m", cost: 28511}})

	d := đọcChiTiết(t, app, "r5")
	if d.Attempts[0].Verdict != verdictRequest || d.Attempts[0].CostMicro != 28511 {
		t.Fatalf("lượt: %q %d", d.Attempts[0].Verdict, d.Attempts[0].CostMicro)
	}
}

// TestDongThuChieuVaoGhiTenGuiDi: trước 2026-09-25 17:09 dòng thu chiều vào
// ghi tên gửi nhà cung cấp chứ không phải tên phía máy chủ. Đo được 37 trên 95
// dòng như vậy; chúng vẫn phải gắn về đúng lượt.
func TestDongThuChieuVaoGhiTenGuiDi(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r6", "failed", "no_output",
		[]luotGoi{{key: "A@1000", auth: "A", model: "claude-sonnet-4.5", alias: "claude-sonnet-4-5",
			match: "auth_id", input: 3407, at: 1000}},
		[]dongChot{
			{key: "served", kind: "released", auth: "A", model: "claude-sonnet-4-5"},
			{key: "consumed", kind: "consumed_no_output", auth: "A", model: "claude-sonnet-4.5", cost: 10221},
		})

	d := đọcChiTiết(t, app, "r6")
	if d.Attempts[0].CostMicro != 10221 || d.Attempts[0].Verdict != verdictRequest {
		t.Fatalf("lượt: %q %d", d.Attempts[0].Verdict, d.Attempts[0].CostMicro)
	}
}

// TestHangLogDocLuotDaPhucVu: hai lượt thành công, lượt ghép theo mã request
// gốc tới TRƯỚC. Cột host_* và tên gửi nhà cung cấp phải đọc từ nó, không từ
// lượt tới sau cùng như bản trước.
func TestHangLogDocLuotDaPhucVu(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r7", "ok", "",
		[]luotGoi{
			{key: "A@1000", auth: "A", model: "gui-di", alias: "m", match: "trace_id", input: 900, at: 1000},
			{key: "A@5000", auth: "A", model: "khac", alias: "m", match: "auth_id", input: 111, at: 5000},
		},
		[]dongChot{{key: "served", kind: "served", auth: "A", model: "m", cost: 1000}})

	d := đọcChiTiết(t, app, "r7")
	if d.Log.HostMatch != "trace_id" || d.Log.HostInput != 900 || d.Log.SentModel != "gui-di" {
		t.Fatalf("hàng log đọc lượt %q, vào %d, tên %q", d.Log.HostMatch, d.Log.HostInput, d.Log.SentModel)
	}
	if d.Attempts[1].Verdict != verdictUnused {
		t.Fatalf("lượt không phục vụ: %q", d.Attempts[1].Verdict)
	}
}

// TestLuotKhongCoBanGhiVanHienRa: luồng relaygate đứt sau khi có chữ, máy
// chủ không gửi bản ghi mức dùng nào. Đo ngày 2026-09-26: 11 request như vậy,
// modal nói "Không ghi nhận lượt gọi nào" cho một request đã chạy và đã thu.
// Request bị chặn ở cổng thì không lên nhà cung cấp, nên không có lượt nào.
func TestLuotKhongCoBanGhiVanHienRa(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r10", "canceled", "interrupted_after_output", nil,
		[]dongChot{{key: "served", kind: "interrupted", auth: "relay:1", model: "m", cost: 7300}})
	if _, err := app.DB.SQL().Exec(`UPDATE requests SET selected_auth_id = 'relay:1',
		auth_provider = 'openai-compatible-relaygate', http_status = 0 WHERE request_id = 'r10'`); err != nil {
		t.Fatal(err)
	}
	d := đọcChiTiết(t, app, "r10")
	u := d.Unrecorded
	// Nhãn là đúng nhãn chụp của request, ở đây rỗng: máy chủ không tự lấp đuôi
	// mã băm nữa, trang tự gọi tên credential chưa có nhãn (credName).
	if u == nil || u.AuthID != "relay:1" || u.CostMicro != 7300 || u.AuthLabel != "" {
		t.Fatalf("lời gọi không có bản ghi: %+v", u)
	}

	dựngChuỗi(t, app.DB, "r11", "failed", "accounting_unavailable", nil, nil)
	if d := đọcChiTiết(t, app, "r11"); d.Unrecorded != nil {
		t.Fatalf("request chặn ở cổng mà vẫn có lời gọi: %+v", d.Unrecorded)
	}
}

// TestCongCuTrongLuotKhongDoiKetQuaCuaLuot: lượt gọi đã phục vụ có chạy công cụ tạo
// ảnh. Tiền ảnh cộng vào chính lượt ấy, và lượt vẫn mang kết quả của request chứ
// không thành lượt bị đứt như dòng của một lượt khác.
func TestCongCuTrongLuotKhongDoiKetQuaCuaLuot(t *testing.T) {
	app := newTestApp(t)
	dựngChuỗi(t, app.DB, "r-anh", "ok", "",
		[]luotGoi{{key: "A@1000", auth: "A", model: "m", alias: "m", match: "trace_id", input: 900, at: 1000}},
		[]dongChot{
			{key: "served", kind: "served", auth: "A", model: "m", cost: 1000},
			{key: "A@1000#model-anh", kind: "tool", auth: "A", model: "model-anh", cost: 4000},
		})

	d := đọcChiTiết(t, app, "r-anh")
	if a := d.Attempts[0]; a.Verdict != verdictRequest || a.CostMicro != 5000 || d.Unattached != 0 {
		t.Fatalf("lượt %q %d micro, mức request %d; muốn %q, 5000 và 0", a.Verdict, a.CostMicro, d.Unattached, verdictRequest)
	}
	for _, s := range d.Settlements {
		if s.AttemptID != d.Attempts[0].ID {
			t.Errorf("dòng %s gắn về lượt %d", s.AttemptKey, s.AttemptID)
		}
	}
}
