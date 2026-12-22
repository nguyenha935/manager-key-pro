package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// CÁC CÁCH DÙNG CHÙA VÀ LÀM SẬP mà bản audit ngày 2026-12-22 tái hiện được. Mỗi
// phép kiểm dựng lại đúng thao tác của người lạm dụng.

// TestKhoaTrenDiaChiKhongQuaDuocXacThuc: khoá nào xác thực nhận thì cổng nhận
// cũng phải thấy. Khoá chỉ nằm trên địa chỉ thì cổng nhận không có, nên xác
// thực không được nhận nó: nhận là phục vụ không hạn mức, không log.
func TestKhoaTrenDiaChiKhongQuaDuocXacThuc(t *testing.T) {
	h := newHarness(t)
	hỏi := func(headers, query map[string][]string) bool {
		t.Helper()
		out, err := h.app.Authenticate(mustJSON(t, map[string]any{
			"Method": "POST", "Path": "/v1/chat/completions", "Headers": headers, "Query": query}))
		if err != nil {
			t.Fatal(err)
		}
		return out.Authenticated
	}
	for _, tên := range []string{"key", "auth_token"} {
		if hỏi(nil, map[string][]string{tên: {h.plaintext}}) {
			t.Errorf("khoá ở ?%s= vẫn qua xác thực", tên)
		}
	}
	for tên, giá := range map[string]string{
		"Authorization": "Bearer " + h.plaintext, "X-Api-Key": h.plaintext, "X-Goog-Api-Key": h.plaintext,
	} {
		headers := map[string][]string{tên: {giá}}
		if !hỏi(headers, nil) {
			t.Errorf("khoá ở tiêu đề %s không qua được xác thực", tên)
		}
		raw, err := h.engine.Admit(mustJSON(t, map[string]any{
			"RequestID": "r-" + tên, "SourceFormat": "claude", "Model": testModel, "RequestedModel": testModel,
			"Headers": headers, "Body": []byte(`{}`), "Metadata": map[string]any{"request_path": "/v1/messages"}}))
		if err != nil || !đãChặn(raw) {
			t.Errorf("key không có gói gửi bằng %s mà cổng nhận không chặn: %s %v", tên, raw, err)
		}
	}
}

// TestViNhoHonChiPhiThiThuHetRoiChan: ví còn ít hơn một lượt gọi. Bản trước hoàn
// chỗ giữ rồi bỏ cả khoản, số dư đứng yên và lượt sau lại qua.
func TestViNhoHonChiPhiThiThuHetRoiChan(t *testing.T) {
	h := newHarness(t)
	h.allowOverflow()
	h.topUp(1_000_000)
	chạy := func(id string) bool {
		if đãChặn(h.admit(id, true, `{}`)) {
			return false
		}
		h.chạyMộtLượtLớn(id)
		return true
	}
	if !chạy("v1") {
		t.Fatal("ví còn tiền mà lượt đầu bị chặn")
	}
	if got := h.balance(); got != 0 {
		t.Fatalf("lượt tốn hơn số dư mà ví còn %d, muốn thu hết", got)
	}
	var cost, ví, nợ int64
	if err := h.db.SQL().QueryRow(`SELECT cost_micro, charged_wallet_micro, uncovered_micro
		FROM settlements WHERE request_id = 'v1'`).Scan(&cost, &ví, &nợ); err != nil {
		t.Fatal(err)
	}
	if ví != 1_000_000 || nợ != cost-ví || nợ <= 0 {
		t.Errorf("dòng chốt: tốn %d, ví trả %d, không thu được %d", cost, ví, nợ)
	}
	if h.balance() != 1_000_000+h.ledgerSum() {
		t.Errorf("sổ ví lệch số dư: %d so với %d", h.balance(), 1_000_000+h.ledgerSum())
	}
	if chạy("v2") {
		t.Error("ví đã cạn mà lượt sau vẫn được phục vụ")
	}
	// Tắt giữ chỗ là tin khách trả sau MỘT lượt, không phải phục vụ ví cạn.
	h.setHoldDefault("0")
	if chạy("v3") {
		t.Error("hệ số hold 0: ví cạn mà vẫn được phục vụ")
	}
}

// chạyMộtLượtLớn chốt một lượt tốn khoảng 5 credit.
func (h *harness) chạyMộtLượtLớn(id string) {
	h.t.Helper()
	h.chunk(id, 0, frameStart(100_000, 0))
	h.chunk(id, 1, frameText(strings.Repeat("chữ ", 100_000)))
	h.chunk(id, 2, frameDelta(180_000))
	h.chunk(id, 3, frameStop)
	h.complete(id, "succeeded", 200, "")
}

// TestLuotChotSauMocChuKyKhongBiXoa: lượt được nhận trước mốc đóng chu kỳ, chốt
// sau mốc. Phần dùng ấy thuộc chu kỳ mới và phải ở lại khi chu kỳ được đẩy.
func TestLuotChotSauMocChuKyKhongBiXoa(t *testing.T) {
	h := newHarness(t)
	const window = int64(3600_000)
	id := h.attachRolling(1_000, 1)
	if đãChặn(h.admit("c1", true, `{}`)) {
		t.Fatal("gói còn nguyên mà bị chặn")
	}
	h.expireCycle(id, window)
	h.chạyMộtLượtLớn("c1")
	if !đãChặn(h.admit("c2", true, `{}`)) {
		t.Fatal("lượt vượt trần vừa chốt vào chu kỳ mới bị xoá, lượt sau dùng miễn phí")
	}
	var used, sổ int64
	if err := h.db.SQL().QueryRow(`SELECT used_amount FROM key_packages WHERE id = ?`, id).Scan(&used); err != nil {
		t.Fatal(err)
	}
	if err := h.db.SQL().QueryRow(`SELECT COALESCE(SUM(delta),0) FROM quota_ledger WHERE key_package_id = ?`, id).Scan(&sổ); err != nil {
		t.Fatal(err)
	}
	if used <= 1_000 || sổ != used {
		t.Errorf("phần đã dùng %d, sổ %d", used, sổ)
	}
}

// TestTenModelQuaDaiBiTuChoiVaKhongGhiNguyenVan: tên model do khách gõ được ghi
// vào hàng request và dựng thành các tên gần giống ở bảng giá.
func TestTenModelQuaDaiBiTuChoiVaKhongGhiNguyenVan(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	bắtĐầu := time.Now()
	rec, _ := h.post(`{"model":"` + strings.Repeat("1.1-1/", 20_000) + `","input":"x"}`)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("tên model 120 KB trả %d: %s", rec.Code, rec.Body.String())
	}
	if lâu := time.Since(bắtĐầu); lâu > 2*time.Second {
		t.Errorf("từ chối mất %s, tên dài vẫn đi vào bảng giá", lâu)
	}
	var dài, chưaGiá int
	if err := h.db.SQL().QueryRow(`SELECT MAX(length(CAST(model_requested AS BLOB)) + length(CAST(model_resolved AS BLOB))) FROM requests`).Scan(&dài); err != nil {
		t.Fatal(err)
	}
	if err := h.db.SQL().QueryRow(`SELECT COUNT(*) FROM unpriced_models`).Scan(&chưaGiá); err != nil {
		t.Fatal(err)
	}
	if dài > 400 || chưaGiá != 0 {
		t.Errorf("hàng request giữ %d byte tên model, bảng chưa có giá thêm %d dòng", dài, chưaGiá)
	}
}

// TestKhongCoKeyThiThanKhongDuocXuLy: ba đường plugin tự phục vụ nằm ở cổng công
// khai. Không có key hợp lệ thì thân không được giải nén hay phân tích, và khách
// gửi thân lớn vẫn đọc được câu từ chối thay vì bị cắt kết nối giữa lúc gửi.
func TestKhongCoKeyThiThanKhongDuocXuLy(t *testing.T) {
	e, s := newEmbedHarness(t), newSystemOneHarness(t)
	_, rr := newRerankTestHarness(t)
	for đường, svc := range map[string]http.Handler{"/v1/embeddings": e.svc, "/v1/systemone": s.svc, "/v1/rerank": rr} {
		srv := httptest.NewServer(svc)
		t.Cleanup(srv.Close)
		for _, auth := range []string{"", "Authorization: Bearer sk-khong-co-that\r\n"} {
			// Thân hỏng gắn nhãn zstd: có ai giải nén hay phân tích nó trước khi
			// hỏi key thì câu trả lời là 400.
			const cỡ = 6 << 20
			c, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			_ = c.SetDeadline(time.Now().Add(10 * time.Second))
			// Gửi HẾT rồi mới đọc, như phần lớn trình khách đơn giản.
			if _, err = fmt.Fprintf(c, "POST %s HTTP/1.1\r\nHost: x\r\nContent-Encoding: zstd\r\n%sContent-Length: %d\r\n\r\n%s",
				đường, auth, cỡ, strings.Repeat("x", cỡ)); err != nil {
				t.Errorf("%s: máy chủ cắt kết nối lúc khách còn gửi: %v", đường, err)
			} else if res, err := http.ReadResponse(bufio.NewReader(c), nil); err != nil || res.StatusCode != http.StatusUnauthorized {
				t.Errorf("%s với %q: muốn 401, nhận %v %v", đường, auth, res, err)
			}
			_ = c.Close()
		}
	}
}

// TestThanNenKhongLamCanBoNho: thân 3,5 KB bung thành 31 MB, gửi dồn dập bằng một
// key ĐÃ KHOÁ. Mọi lượt đều bị từ chối, nhưng trước đó thân đã bung và nằm lại
// trong bộ nhớ của chính tiến trình CPA: 60 lượt đo được 3,5 GB.
func TestThanNenKhongLamCanBoNho(t *testing.T) {
	h := newSystemOneHarness(t)
	if _, err := h.db.SQL().Exec(`UPDATE keys SET status = 'disabled' WHERE id = ?`, h.keyID); err != nil {
		t.Fatal(err)
	}
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	nén := enc.EncodeAll([]byte(`{"model":"x","state":"`+strings.Repeat("a", 31<<20)+`","questions":{"q":{}}}`), nil)
	if len(nén) > 64<<10 {
		t.Fatalf("thân nén %d byte, phép kiểm cần một thân rất nhỏ", len(nén))
	}
	// Trần mềm ép bộ dọn rác chạy, nên số đo là phần thật sự còn đang giữ.
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(300 << 20))
	runtime.GC()
	var đỉnh uint64
	dừng, đoXong := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(đoXong)
		for {
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			đỉnh = max(đỉnh, m.HeapAlloc)
			select {
			case <-dừng:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	var nhóm sync.WaitGroup
	for i := 0; i < 60; i++ {
		nhóm.Add(1)
		go func() {
			defer nhóm.Done()
			if rec := h.postRaw(nén, map[string]string{"Content-Encoding": "zstd", "Content-Type": "application/json"}); rec.Code != http.StatusForbidden {
				t.Errorf("key đã khoá nhận %d: %s", rec.Code, rec.Body.String())
			}
		}()
	}
	nhóm.Wait()
	close(dừng)
	<-đoXong
	t.Logf("đỉnh %d MB", đỉnh>>20)
	if đỉnh > 600<<20 {
		t.Errorf("60 thân nén nhỏ chiếm %d MB bộ nhớ", đỉnh>>20)
	}
}

// TestThanNenVanDuocPhucVu: trần số lượt bung nén không được làm hỏng khách thật.
func TestThanNenVanDuocPhucVu(t *testing.T) {
	h := newSystemOneHarness(t)
	h.attachCredit(1_000_000_000)
	h.addSource(systemone.SourceInput{Name: "OpenCode", KeyFrom: h.cpaCred})
	enc, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	nén := enc.EncodeAll([]byte(thânJev), nil)
	for i := 0; i < 6; i++ {
		if rec := h.postRaw(nén, map[string]string{"Content-Encoding": "zstd", "Content-Type": "application/json"}); rec.Code != 200 {
			t.Fatalf("lượt nén thứ %d trả %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
}

// bỏNgang gửi một request rồi huỷ khi nhà cung cấp đã nhận lượt gọi.
func bỏNgang(t *testing.T, svc http.Handler, path, key, body string, đãTới <-chan struct{}) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	xong := make(chan struct{})
	go func() { defer close(xong); svc.ServeHTTP(rec, req) }()
	select {
	case <-đãTới:
	case <-time.After(5 * time.Second):
		t.Fatal("nhà cung cấp không nhận được lượt gọi")
	}
	cancel()
	<-xong
	return rec.Code
}

// TestKhachBoNgangKhongLamNguonNghi: một khách đóng kết nối không được làm
// credential nghỉ với các khách khác, và hàng request phải nói đúng là khách bỏ.
func TestKhachBoNgangKhongLamNguonNghi(t *testing.T) {
	đòi := func(t *testing.T, h *harness, svc http.Handler, path, body string, đãTới chan struct{}, giữ *bool) {
		t.Helper()
		*giữ = true
		if mã := bỏNgang(t, svc, path, h.plaintext, body, đãTới); mã != 499 {
			t.Errorf("lượt bỏ ngang trả %d, muốn 499", mã)
		}
		*giữ = false
		var code string
		if err := h.db.SQL().QueryRow(`SELECT error_code FROM requests ORDER BY rowid DESC LIMIT 1`).Scan(&code); err != nil || code != "client_canceled" {
			t.Errorf("lượt bỏ ngang ghi mã %q (%v), muốn client_canceled", code, err)
		}
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+h.plaintext)
		rec := httptest.NewRecorder()
		svc.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Errorf("khách kế tiếp nhận %d: %s", rec.Code, rec.Body.String())
		}
	}
	// chậm giữ lượt gọi đầu tới khi khách bỏ đi.
	chậm := func(đãTới chan struct{}, giữ *bool, r *http.Request) {
		if *giữ {
			đãTới <- struct{}{}
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		}
	}

	t.Run("embeddings", func(t *testing.T) {
		h := newEmbedHarness(t)
		h.attachCredit(1_000_000_000)
		đãTới, giữ := make(chan struct{}, 4), false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var c lượtGọiGiả
			_ = json.NewDecoder(r.Body).Decode(&c.Body)
			chậm(đãTới, &giữ, r)
			_, _ = w.Write([]byte(openaiTrảVector(c, true)))
		}))
		t.Cleanup(srv.Close)
		cfg := t.TempDir() + "/config.yaml"
		if err := writeFile(cfg, "port: 8317\nopenai-compatibility:\n  - name: mot\n    base-url: "+srv.URL+"/v1\n    api-key-entries:\n      - api-key: k\n    models:\n      - name: text-embedding-3-small\n"); err != nil {
			t.Fatal(err)
		}
		svc := embed.New(h.db, h.engine, func() string { return cfg })
		if _, err := svc.Scan(); err != nil {
			t.Fatal(err)
		}
		đòi(t, h.harness, svc, "/v1/embeddings", `{"model":"text-embedding-3-small","input":"x"}`, đãTới, &giữ)
	})
	t.Run("rerank", func(t *testing.T) {
		h, svc := newRerankTestHarness(t)
		h.attachCredit(1_000_000_000)
		h.giáModel(t, "rerank-v3.5")
		đãTới, giữ := make(chan struct{}, 4), false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = new(bytes.Buffer).ReadFrom(r.Body)
			chậm(đãTới, &giữ, r)
			_, _ = w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}],"meta":{"billed_units":{"search_units":1}}}`))
		}))
		t.Cleanup(srv.Close)
		if _, err := svc.SaveProvider(rerank.ProviderInput{Name: "Cohere", Dialect: rerank.DialectCohere, BaseURL: srv.URL,
			APIKey: "k1", Models: []catalog.ConfigModel{{Name: "rerank-v3.5"}}}); err != nil {
			t.Fatal(err)
		}
		svc.SyncNow(context.Background())
		đòi(t, h, svc, "/v1/rerank", `{"model":"rerank-v3.5","query":"q","documents":["a"]}`, đãTới, &giữ)
	})
	t.Run("systemone", func(t *testing.T) {
		h := newSystemOneHarness(t)
		h.attachCredit(1_000_000_000)
		đãTới, giữ := make(chan struct{}, 4), false
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var c lượtSystemOne
			_ = json.NewDecoder(r.Body).Decode(&c.Body)
			chậm(đãTới, &giữ, r)
			_, _ = w.Write([]byte(jevTrảLời(c)))
		}))
		t.Cleanup(srv.Close)
		h.addSource(systemone.SourceInput{Name: "Mot", KeyFrom: h.cpaCred, BaseURL: srv.URL})
		đòi(t, h.harness, h.svc, "/v1/systemone", thânJev, đãTới, &giữ)
	})
}

func (h *harness) giáModel(t *testing.T, model string) {
	t.Helper()
	if _, err := h.db.SQL().Exec(`INSERT INTO pricing (model, input_per_mtok, output_per_mtok, per_call_credit, origin, updated_at)
		VALUES (?, 0, 0, 2000, 'admin', ?)`, model, store.Now()); err != nil {
		t.Fatal(err)
	}
}
