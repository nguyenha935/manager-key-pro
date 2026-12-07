package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/usage"
)

// TestExtraProvGomCum5BTatKhoaLeDaLuot kiểm chứng phương án 5B qua chuỗi nhiều lượt:
// 3 khoá CPA cùng chữ ký gom thành 1 cụm -> tắt 1 khoá lẻ -> 6 lượt gọi liên tiếp
// chỉ đi qua 2 khoá còn bật, tuyệt đối không gọi khoá bị tắt.
func TestExtraProvGomCum5BTatKhoaLeDaLuot(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)

	var mu sync.Mutex
	keyHits := map[string]int{}
	google := &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		mu.Lock()
		keyHits[c.Key]++
		mu.Unlock()
		return 200, googleTrảVector(c)
	}}
	srv := httptest.NewServer(google)
	t.Cleanup(srv.Close)

	cfg := fmt.Sprintf(`port: 8317
gemini-api-key:
  - api-key: gkey-cluster-1
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
        alias: Gemini Embedding 2
  - api-key: gkey-cluster-2
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
        alias: Gemini Embedding 2
  - api-key: gkey-cluster-3
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
        alias: Gemini Embedding 2
`, srv.URL)
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('gemini-embedding-2', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}

	svc := embed.New(h.db, h.engine, func() string { return cfgPath })
	svc.Secret = h.app.Secret
	if _, err := svc.Scan(); err != nil {
		t.Fatalf("Scan: %v", err)
	}
	ov, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Targets) != 1 || !ov.Targets[0].IsCluster || !strings.HasPrefix(ov.Targets[0].CredentialID, "cluster:gemini:") || len(ov.Targets[0].Members) != 3 {
		t.Fatalf("gom cụm 5B sai: %+v", ov.Targets)
	}

	// Tìm ID khoá ứng với gkey-cluster-1 trong config để tắt đúng khoá đó.
	host, err := catalog.ReadHostCredentials(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	var offID string
	for _, c := range host.Credentials {
		if c.APIKey == "gkey-cluster-1" {
			offID = c.ID
			break
		}
	}
	if offID == "" {
		t.Fatal("không thấy ID của gkey-cluster-1")
	}
	if err := svc.SetEnabled(offID, "Gemini Embedding 2", false); err != nil {
		t.Fatalf("tắt khoá lẻ trong cụm: %v", err)
	}

	ov2, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if !ov2.Targets[0].Enabled {
		t.Fatalf("tắt 1 khoá lẻ không được tắt cả cụm: %+v", ov2.Targets[0])
	}
	enabledMembers := 0
	for _, m := range ov2.Targets[0].Members {
		if m.CredentialID == offID && m.Enabled {
			t.Fatalf("khoá %s phải ở trạng thái tắt", offID)
		}
		if m.Enabled {
			enabledMembers++
		}
	}
	if enabledMembers != 2 {
		t.Fatalf("số khoá còn bật = %d, muốn 2", enabledMembers)
	}

	eh := &embedHarness{harness: h, svc: svc}
	for i := 0; i < 6; i++ {
		rec, _ := eh.post(`{"model":"Gemini Embedding 2","input":"xin chào"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("lượt %d trả %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if keyHits["gkey-cluster-1"] != 0 {
		t.Fatalf("khoá đã tắt gkey-cluster-1 vẫn bị gọi %d lần: %+v", keyHits["gkey-cluster-1"], keyHits)
	}
	if keyHits["gkey-cluster-2"]+keyHits["gkey-cluster-3"] != 6 {
		t.Fatalf("tổng lượt gọi trên 2 khoá bật = %d, muốn 6: %+v", keyHits["gkey-cluster-2"]+keyHits["gkey-cluster-3"], keyHits)
	}
}

// TestExtraProvNguonRiengDaKhoaFailoverVaChotProvider6B kiểm chứng nguồn riêng
// đa khoá (2 khoá riêng) tự failover khi khoá 1 trả 429 và chốt sổ đúng Provider
// dạng mkp-embed-<hex12> (6B), kèm usage.Label hiển thị đúng tên nguồn.
func TestExtraProvNguonRiengDaKhoaFailoverVaChotProvider6B(t *testing.T) {
	h := newEmbedHarness(t)
	h.attachCredit(1_000_000_000)
	h.svc.Secret = h.app.Secret

	var mu sync.Mutex
	seenKeys := map[string]int{}
	srv := httptest.NewServer(&nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		mu.Lock()
		seenKeys[c.Key]++
		mu.Unlock()
		if c.Key == "own-key-bad-429" {
			return http.StatusTooManyRequests, `{"error":{"message":"rate limited"}}`
		}
		return http.StatusOK, openaiTrảVector(c, true)
	}})
	t.Cleanup(srv.Close)

	p, err := h.svc.SaveProvider(embed.ProviderInput{
		Name:    "Voyage Multi",
		Dialect: embed.DialectOpenAI,
		BaseURL: srv.URL + "/v1",
		Keys: []extraprov.KeyInput{
			{Label: "Chính", APIKey: "own-key-bad-429"},
			{Label: "Dự phòng", APIKey: "own-key-good-200"},
		},
		Models: []catalog.ConfigModel{{Name: "voyage-multi-4"}},
	})
	if err != nil {
		t.Fatalf("SaveProvider đa khoá: %v", err)
	}
	if !strings.HasPrefix(p.Provider, "mkp-embed-") || len(p.Keys) != 2 {
		t.Fatalf("nguồn đa khoá sai: %+v", p)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('voyage-multi-4', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	h.svc.SyncNow(context.Background())

	for i := 0; i < 4; i++ {
		rec, _ := h.post(`{"model":"voyage-multi-4","input":["câu kiểm tra"]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("lượt %d trả %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}
	id, kind, outcome, _, _ := h.lastRequest()
	s, ok := h.settlement(id, "served")
	if !ok || kind != "embed" || outcome != "ok" {
		t.Fatalf("kết quả chốt: ok=%v kind=%s outcome=%s", ok, kind, outcome)
	}
	if s.Provider != p.Provider {
		t.Fatalf("settlements.provider = %q, muốn %q (6B)", s.Provider, p.Provider)
	}
	var viewProv string
	if err := h.db.SQL().QueryRow(`SELECT provider FROM request_view WHERE request_id = ?`, id).Scan(&viewProv); err != nil {
		t.Fatal(err)
	}
	if viewProv != p.Provider {
		t.Fatalf("request_view.provider = %q, muốn %q", viewProv, p.Provider)
	}
	if lbl, _ := usage.Label(h.db, "provider", p.Provider); lbl != "Voyage Multi" {
		t.Fatalf("usage.Label(provider, %s) = %q, muốn Voyage Multi", p.Provider, lbl)
	}
	mu.Lock()
	defer mu.Unlock()
	if seenKeys["own-key-good-200"] < 4 {
		t.Fatalf("khoá tốt chưa phục vụ đủ 4 lượt sau failover: %+v", seenKeys)
	}
}

// TestExtraProvForceModelPrefixVaGiaiGia kiểm chứng hợp đồng CPA 8.1.2
// routing.force-model-prefix = true: gọi trần bị từ chối 404, gọi kèm prefix thành công
// và tính giá đúng theo tên có prefix.
func TestExtraProvForceModelPrefixVaGiaiGia(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)

	up := &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		if !strings.HasSuffix(c.Path, "/embeddings") {
			return 404, `{"error":{"message":"not found"}}`
		}
		return 200, openaiTrảVector(c, true)
	}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)

	cfg := fmt.Sprintf(`port: 8317
routing:
  force-model-prefix: true
openai-compatibility:
  - name: gateway
    prefix: teamA
    base-url: %s/v1
    api-key-entries:
      - api-key: okey-prefix
    models:
      - name: voyage-4
`, srv.URL)
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('teama/voyage-4', 2000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}

	svc := embed.New(h.db, h.engine, func() string { return cfgPath })
	svc.Secret = h.app.Secret
	h.app.Embed = svc
	h.engine.Gate = gateAdapter{db: h.db, servedByKind: h.app.servedByKind}
	if _, err := svc.Scan(); err != nil {
		t.Fatalf("Scan: %v", err)
	}

	eh := &embedHarness{harness: h, svc: svc}
	// 1. Gọi trần "voyage-4" khi force-model-prefix=true -> phải bị từ chối 404, 0 lượt gọi upstream.
	recBad, _ := eh.post(`{"model":"voyage-4","input":"xin chào"}`)
	if recBad.Code != http.StatusNotFound {
		t.Fatalf("gọi trần khi force-model-prefix=true trả %d (%s), muốn 404", recBad.Code, recBad.Body.String())
	}
	if len(up.gọi()) != 0 {
		t.Fatalf("gọi trần vẫn lọt ra upstream %d lần", len(up.gọi()))
	}

	// 2. Gọi có prefix "teamA/voyage-4" -> 200 OK, upstream nhận "voyage-4", chốt đúng đơn giá 2 micro/token.
	recOK, _ := eh.post(`{"model":"teamA/voyage-4","input":"xin chào"}`)
	if recOK.Code != http.StatusOK {
		t.Fatalf("gọi teamA/voyage-4 trả %d: %s", recOK.Code, recOK.Body.String())
	}
	calls := up.gọi()
	if len(calls) != 1 || calls[0].Body["model"] != "voyage-4" {
		t.Fatalf("lượt gọi upstream sai model: %+v", calls)
	}
	id, _, outcome, _, _ := eh.lastRequest()
	s, ok := h.settlement(id, "served")
	if !ok || outcome != "ok" || s.TotalTokens != 40 || s.CostMicro != 80 {
		t.Fatalf("dòng chốt với prefix: ok=%v outcome=%s s=%+v (muốn 40 token, 80 micro)", ok, outcome, s)
	}
}

// TestExtraProvQA741MuonCumChayQuaAccountRefVaDemUsage chứng minh nguồn riêng
// mượn cụm >= 2 khoá CPA vẫn đi qua được cổng gói khi AccountRef ghim đúng
// credential gốc "<source.Provider>:<source.ID>", được đếm đủ bởi
// plans.CredentialUsage / plans.SourceCapUsed và hiển thị nhãn thân thiện.
func TestExtraProvQA741MuonCumChayQuaAccountRefVaDemUsage(t *testing.T) {
	h := newHarness(t)

	up := &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		if !strings.HasSuffix(c.Path, "/embeddings") {
			return 404, `{"error":{"message":"not found"}}`
		}
		return 200, openaiTrảVector(c, true)
	}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)

	cfg := fmt.Sprintf(`port: 8317
gemini-api-key:
  - api-key: gkey-borrow-1
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
  - api-key: gkey-borrow-2
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
`, srv.URL)
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}

	svc := embed.New(h.db, h.engine, func() string { return cfgPath })
	svc.Secret = h.app.Secret
	h.app.Embed = svc
	h.engine.Gate = gateAdapter{db: h.db, servedByKind: h.app.servedByKind}

	p, err := svc.SaveProvider(embed.ProviderInput{
		Name:       "Voyage Borrow Cluster",
		Dialect:    embed.DialectOpenAI,
		BaseURL:    srv.URL + "/v1",
		BorrowRefs: []string{"gemini"},
		Models:     []catalog.ConfigModel{{Name: "voyage-borrow-4"}},
	})
	if err != nil {
		t.Fatalf("SaveProvider mượn cụm: %v", err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('voyage-borrow-4', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	svc.SyncNow(context.Background())

	total := int64(1_000_000_000)
	accountRef := p.Provider + ":" + p.ID
	grp, err := plans.Attach(h.db, plans.AttachInput{
		KeyID: h.keyID, UserID: h.userID, QuotaMode: plans.ModeLifetime,
		Lines:     []plans.Line{{Dimension: plans.DimensionCredit, TotalAmount: &total}},
		PkgRefs:   []string{accountRef},
		CreatedBy: "test",
	})
	if err != nil {
		t.Fatalf("Attach gói ghim AccountRef: %v", err)
	}

	eh := &embedHarness{harness: h, svc: svc}
	for i := 0; i < 2; i++ {
		rec, _ := eh.post(`{"model":"voyage-borrow-4","input":["câu kiểm tra mượn cụm"]}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("QA-74-1: lượt %d với AccountRef=%s trả %d: %s", i+1, accountRef, rec.Code, rec.Body.String())
		}
	}

	usedReq, err := plans.CredentialUsage(h.db, grp.ID, plans.Credential{
		AccountRef: accountRef, CapDimension: plans.DimensionRequest, CapAmount: 100, CapWindowHours: 24,
	})
	if err != nil || usedReq != 2 {
		t.Fatalf("QA-74-1: CredentialUsage(%s) = %d (%v), muốn 2", accountRef, usedReq, err)
	}
	capReq, err := plans.SourceCapUsed(h.db, plans.SourceCap{
		Ref: accountRef, Dimension: plans.DimensionRequest, Amount: 100, WindowHours: 24,
	}, store.Now())
	if err != nil || capReq != 2 {
		t.Fatalf("QA-74-1: SourceCapUsed(%s) = %d (%v), muốn 2", accountRef, capReq, err)
	}
	id, _, outcome, _, _ := eh.lastRequest()
	s, ok := h.settlement(id, "served")
	if !ok || outcome != "ok" || !strings.HasPrefix(s.AuthID, p.ID+":bm-") {
		t.Fatalf("QA-74-1: dòng chốt sai: ok=%v outcome=%s auth_id=%q", ok, outcome, s.AuthID)
	}
	if lbl, sub := usage.Label(h.db, "provider_key", s.AuthID); lbl != "Voyage Borrow Cluster · khoá mượn" || !strings.Contains(sub, p.Provider) {
		t.Fatalf("QA-74-1: usage.Label(provider_key, %s) = (%q, %q)", s.AuthID, lbl, sub)
	}
}

// TestExtraProvQA742EmbedClusterCoolingChiBaoKhiTatCaActiveNghi chứng minh khi
// chỉ 1/2 khoá trong cụm Gemini bị 429 vào cooling, TargetView.Cooling của hàng
// cụm phải bằng 0 (còn khoá rảnh), còn Members vẫn đánh dấu đúng 1 khoá cooling.
func TestExtraProvQA742EmbedClusterCoolingChiBaoKhiTatCaActiveNghi(t *testing.T) {
	h := newHarness(t)
	h.attachCredit(1_000_000_000)

	google := &nhàCungCấpGiả{trả: func(_ int, c lượtGọiGiả) (int, string) {
		if c.Key == "gkey-cool-1" {
			return http.StatusTooManyRequests, `{"error":{"message":"rate limited"}}`
		}
		return http.StatusOK, googleTrảVector(c)
	}}
	srv := httptest.NewServer(google)
	t.Cleanup(srv.Close)

	cfg := fmt.Sprintf(`port: 8317
gemini-api-key:
  - api-key: gkey-cool-1
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
  - api-key: gkey-cool-2
    base-url: %[1]s
    models:
      - name: gemini-embedding-2
`, srv.URL)
	cfgPath := filepath.Join(t.TempDir(), "config.yaml")
	if err := writeFile(cfgPath, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := h.db.SQL().Exec(`
		INSERT INTO pricing (model, input_per_mtok, output_per_mtok, origin, updated_at)
		VALUES ('gemini-embedding-2', 1000000, 0, 'admin', ?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	svc := embed.New(h.db, h.engine, func() string { return cfgPath })
	svc.Secret = h.app.Secret
	if _, err := svc.Scan(); err != nil {
		t.Fatalf("Scan: %v", err)
	}

	eh := &embedHarness{harness: h, svc: svc}
	for i := 0; i < 4; i++ {
		rec, _ := eh.post(`{"model":"gemini-embedding-2","input":"xin chào"}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("lượt %d trả %d: %s", i+1, rec.Code, rec.Body.String())
		}
	}

	ov, err := svc.Overview()
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Targets) != 1 || !ov.Targets[0].IsCluster || len(ov.Targets[0].Members) != 2 {
		t.Fatalf("cụm embed sai: %+v", ov.Targets)
	}
	coolCount := 0
	for _, mem := range ov.Targets[0].Members {
		if mem.Cooling {
			coolCount++
		}
	}
	if coolCount != 1 {
		t.Fatalf("muốn đúng 1 thành viên đang cooling, nhận %d (%+v)", coolCount, ov.Targets[0].Members)
	}
	if ov.Targets[0].Cooling != 0 {
		t.Fatalf("QA-74-2: chỉ 1/2 khoá cooling mà TargetView.Cooling = %d, muốn 0", ov.Targets[0].Cooling)
	}
}
