package core

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

var testOwnSecret = []byte("0123456789abcdef0123456789abcdef")

type openAIListResp struct {
	Object string `json:"object"`
	Data   []struct {
		ID      string `json:"id"`
		Object  string `json:"object"`
		Created int64  `json:"created"`
		OwnedBy string `json:"owned_by"`
	} `json:"data"`
}

func themKeyThu(t *testing.T, db *store.DB, id, plain string, allowedModels, allowedProviders []string, overflow bool) {
	t.Helper()
	now := store.Now()
	rawM, _ := json.Marshal(allowedModels)
	rawP, _ := json.Marshal(allowedProviders)
	ov := 0
	if overflow {
		ov = 1
	}
	if _, err := db.SQL().Exec(`
		INSERT INTO keys (id, user_id, key_hash, key_cipher, key_nonce,
		                  allowed_models, allowed_providers, overflow_to_wallet, created_at, updated_at)
		VALUES (?,?,?,?,?,?,?,?,?,?)`,
		id, "u1", crypto.HashKey(plain), []byte{1}, []byte{2},
		string(rawM), string(rawP), ov, now, now); err != nil {
		t.Fatalf("thêm key %s: %v", id, err)
	}
}

func payloadDayDu(t *testing.T, kind, format, model string, headers map[string][]string, body string) []byte {
	t.Helper()
	m := map[string]any{
		"RequestID":      "khong-co-trong-bo-nho",
		"SourceFormat":   format,
		"Model":          model,
		"RequestedModel": "",
		"RequestHeaders": headers,
		"Body":           []byte(body),
		"StatusCode":     200,
	}
	if kind != "" {
		m["Kind"] = kind
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("dựng payload: %v", err)
	}
	return raw
}

func giaiOpenAI(t *testing.T, ra []byte) openAIListResp {
	t.Helper()
	var out openAIListResp
	if err := json.Unmarshal([]byte(đọcThân(t, ra)), &out); err != nil {
		t.Fatalf("giải OpenAI list: %v (%s)", err, đọcThân(t, ra))
	}
	return out
}

// TestDanhSachModelHopNhat4DuongNguonRieng kiểm hợp nhất model nguồn riêng của
// cả 4 đường (Embeddings, Rerank, Gemini Live, Decision) vào OpenAI /v1/models
// kể cả với key không giới hạn model và khi CPA trả data rỗng.
func TestDanhSachModelHopNhat4DuongNguonRieng(t *testing.T) {
	a := dựngApp(t, nil)

	// 1. Embeddings Voyage (1 khoá riêng).
	_, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "Voyage AI",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1",
		Models:  []catalog.ConfigModel{{Name: "voyage-4"}},
		Keys:    []extraprov.KeyInput{{Label: "v1", APIKey: "pa-voyage-secret-1111"}},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu Voyage: %v", err)
	}

	// 2. Embeddings Cloudflare (2 khoá riêng có Account ID riêng) + Rerank Cloudflare mượn 2 khoá đó.
	cfEmbed, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "Cloudflare",
		Dialect: "openai",
		BaseURL: extraprov.CloudflareAccountTemplate + "/v1",
		Models:  []catalog.ConfigModel{{Name: "@cf/baai/bge-m3", Alias: "bge-m3"}},
		Keys: []extraprov.KeyInput{
			{Label: "cf1", APIKey: "cf-tok-1111111111111111", BaseURL: "https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai/v1"},
			{Label: "cf2", APIKey: "cf-tok-2222222222222222", BaseURL: "https://api.cloudflare.com/client/v4/accounts/fedcba9876543210fedcba9876543210/ai/v1"},
		},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu CF embed: %v", err)
	}
	_, err = extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindRerank, extraprov.SourceInput{
		Name:       "Cloudflare Rerank",
		Dialect:    "cloudflare",
		BaseURL:    "",
		Models:     []catalog.ConfigModel{{Name: "@cf/baai/bge-reranker-base", Alias: "bge-reranker-base"}},
		BorrowRefs: []string{cfEmbed.Provider},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu CF rerank: %v", err)
	}

	// 3. Gemini Live nguồn riêng.
	_, err = extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindLive, extraprov.SourceInput{
		Name:    "Gemini Live Rieng",
		Dialect: "gemini",
		BaseURL: extraprov.GeminiBaseURL,
		Models:  []catalog.ConfigModel{{Name: "gemini-live-own"}},
		Keys:    []extraprov.KeyInput{{Label: "g1", APIKey: "AIzaSy-live-secret-1111"}},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu Live: %v", err)
	}

	// 4. Decision TypeSafe (Jev).
	_, err = extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindSystemOne, extraprov.SourceInput{
		Name:    "Jev",
		BaseURL: "https://api.typesafe.ai",
		Models:  []catalog.ConfigModel{{Name: "jev-latest"}},
		Keys:    []extraprov.KeyInput{{Label: "j1", APIKey: "ts-jev-secret-1111"}},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu SystemOne: %v", err)
	}

	// (a) CPA trả 1 model chat, key không giới hạn -> phải trả cả model CPA lẫn đủ 5 model nguồn riêng.
	body := `{"object":"list","data":[{"id":"gpt-5.6-terra","object":"model","created":1700000000,"owned_by":"openai"}]}`
	ra, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", bearer(), body))
	if !đãXử {
		t.Fatal("phải hợp nhất model nguồn riêng khi key không giới hạn")
	}
	got := giaiOpenAI(t, ra)
	byID := map[string]struct {
		obj     string
		created int64
		ownedBy string
	}{}
	for _, m := range got.Data {
		byID[m.ID] = struct {
			obj     string
			created int64
			ownedBy string
		}{m.Object, m.Created, m.OwnedBy}
	}
	wantOwned := map[string]string{
		"gpt-5.6-terra":     "openai",
		"voyage-4":          "voyage",
		"bge-m3":            "cloudflare",
		"bge-reranker-base": "cloudflare",
		"gemini-live-own":   "google",
		"jev-latest":        "typesafe",
	}
	for id, wantOwner := range wantOwned {
		info, ok := byID[id]
		if !ok {
			t.Fatalf("thiếu model %q trong phản hồi: %+v", id, got.Data)
		}
		if info.obj != "model" {
			t.Errorf("model %q object = %q, muốn model", id, info.obj)
		}
		if info.created <= 0 {
			t.Errorf("model %q created = %d, muốn > 0", id, info.created)
		}
		if info.ownedBy != wantOwner {
			t.Errorf("model %q owned_by = %q, muốn %q", id, info.ownedBy, wantOwner)
		}
		if strings.HasPrefix(info.ownedBy, "mkp-") {
			t.Errorf("model %q lộ mã nội bộ owned_by = %q", id, info.ownedBy)
		}
	}

	// (b) CPA trả data rỗng -> vẫn chèn đủ model nguồn riêng.
	raEmpty, okEmpty := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", bearer(), `{"object":"list","data":[]}`))
	if !okEmpty {
		t.Fatal("CPA trả data rỗng nhưng vẫn phải chèn model nguồn riêng")
	}
	gotEmpty := giaiOpenAI(t, raEmpty)
	if len(gotEmpty.Data) != 5 {
		t.Fatalf("data rỗng sau hợp nhất có %d mục, muốn 5: %+v", len(gotEmpty.Data), gotEmpty.Data)
	}
}

// TestChuoiNhieuLuot_MuonNhieuKhoa_VaModelKepQA1 kiểm chuỗi 3 lượt (T2) + QA-1:
// model kép gemini-decision-1 (vừa trong host_models CPA vừa ở nguồn riêng mượn nhiều khoá)
// và bge-reranker-base (chỉ ở nguồn riêng mượn nhiều khoá) sau khi chạy thật sinh :bm-* và
// FlushModelSources vẫn không bị biến mất và không che khuất gợiÝ CPA của gemini-decision-1.
func TestChuoiNhieuLuot_MuonNhieuKhoa_VaModelKepQA1(t *testing.T) {
	a := dựngApp(t, nil)
	now := store.Now()

	// Credential CPA sống cho gemini và claude + host_models ghi nhận gemini-decision-1 từ CPA.
	for _, c := range [][2]string{{"gemini:apikey:g1", "gemini"}, {"claude:apikey:c1", "claude"}} {
		if _, err := a.DB.SQL().Exec(
			`INSERT INTO upstream_accounts (id, provider, status, disabled, first_seen, last_seen) VALUES (?,?,'active',0,?,?)`,
			c[0], c[1], now, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := a.DB.SQL().Exec(
		`INSERT INTO host_models (model, owned_by, provider_hint, seen_at) VALUES ('gemini-decision-1','google','gemini',?)`, now); err != nil {
		t.Fatal(err)
	}

	// Nguồn riêng chứa 2 khoá gốc để cho nguồn Rerank và nguồn SystemOne mượn (>= 2 khoá -> sinh :bm-*).
	cfSrc, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "CF Base",
		Dialect: "openai",
		BaseURL: extraprov.CloudflareAccountTemplate + "/v1",
		Models:  []catalog.ConfigModel{{Name: "@cf/baai/bge-m3", Alias: "bge-m3"}},
		Keys: []extraprov.KeyInput{
			{Label: "k1", APIKey: "tok-a-1111111111111111", BaseURL: "https://api.cloudflare.com/client/v4/accounts/0123456789abcdef0123456789abcdef/ai/v1"},
			{Label: "k2", APIKey: "tok-b-2222222222222222", BaseURL: "https://api.cloudflare.com/client/v4/accounts/fedcba9876543210fedcba9876543210/ai/v1"},
		},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu CF Base: %v", err)
	}
	rrSrc, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindRerank, extraprov.SourceInput{
		Name:       "CF Rerank",
		Dialect:    "cloudflare",
		BaseURL:    "",
		Models:     []catalog.ConfigModel{{Name: "@cf/baai/bge-reranker-base", Alias: "bge-reranker-base"}},
		BorrowRefs: []string{cfSrc.Provider},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu CF Rerank: %v", err)
	}
	sysSrc, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindSystemOne, extraprov.SourceInput{
		Name:       "Gemini Decision Own",
		BaseURL:    extraprov.GeminiBaseURL,
		Models:     []catalog.ConfigModel{{Name: "gemini-decision-1"}},
		BorrowRefs: []string{cfSrc.Provider},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatalf("lưu SystemOne: %v", err)
	}

	themKeyThu(t, a.DB, "k-gem", "sk-only-gemini", nil, []string{"gemini"}, true)
	themKeyThu(t, a.DB, "k-own", "sk-only-sys-own", nil, []string{sysSrc.Provider}, true)
	themKeyThu(t, a.DB, "k-cla", "sk-only-claude", nil, []string{"claude"}, true)

	cpaBody := `{"object":"list","data":[{"id":"gemini-decision-1","object":"model","created":1700000001,"owned_by":"google"}]}`

	listIDs := func(keyPlain string) []string {
		t.Helper()
		hdr := map[string][]string{"Authorization": {"Bearer " + keyPlain}}
		ra, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", hdr, cpaBody))
		if !đãXử {
			var orig openAIListResp
			_ = json.Unmarshal([]byte(cpaBody), &orig)
			out := make([]string, 0, len(orig.Data))
			for _, d := range orig.Data {
				out = append(out, d.ID)
			}
			return out
		}
		got := giaiOpenAI(t, ra)
		out := make([]string, 0, len(got.Data))
		for _, d := range got.Data {
			out = append(out, d.ID)
		}
		return out
	}
	countOf := func(ids []string, target string) int {
		n := 0
		for _, id := range ids {
			if id == target {
				n++
			}
		}
		return n
	}

	// Lượt 1: Trước khi có request thật -> key không giới hạn thấy đủ, không nhân đôi gemini-decision-1.
	t1 := listIDs(khoáThử)
	if countOf(t1, "gemini-decision-1") != 1 || countOf(t1, "bge-reranker-base") != 1 {
		t.Fatalf("Lượt 1 sai: %v", t1)
	}

	// Lượt 2: Ghi nhận request chạy thật sinh mã mượn ảo ":bm-" + xả FlushModelSources (giống production).
	for i, row := range [][4]string{
		{"req-sys-1", "gemini-decision-1", sysSrc.ID + ":bm-0130a0", sysSrc.Provider},
		{"req-sys-2", "gemini-decision-1", sysSrc.ID + ":bm-3f4818", sysSrc.Provider},
		{"req-rr-1", "bge-reranker-base", rrSrc.ID + ":bm-0d1f22", rrSrc.Provider},
		{"req-rr-2", "bge-reranker-base", rrSrc.ID + ":bm-11c017", rrSrc.Provider},
	} {
		if _, err := a.DB.SQL().Exec(`
			INSERT INTO requests (request_id, key_id, user_id, started_at, model_requested, model_resolved, selected_auth_id, auth_provider)
			VALUES (?, 'k1', 'u1', ?, ?, ?, ?, ?)`,
			row[0], now+int64(i), row[1], row[1], row[2], row[3]); err != nil {
			t.Fatal(err)
		}
	}
	if err := catalog.FlushModelSources(a.DB, now+5000); err != nil {
		t.Fatalf("FlushModelSources: %v", err)
	}

	// Lượt 3: Kiểm đủ 4 vai quyền sau khi model_sources đã chứa :bm-*.
	t3All := listIDs(khoáThử)
	if countOf(t3All, "gemini-decision-1") != 1 || countOf(t3All, "bge-reranker-base") != 1 {
		t.Fatalf("Lượt 3 (Mọi model) mất hoặc nhân đôi model: %v", t3All)
	}
	t3Gem := listIDs("sk-only-gemini")
	if countOf(t3Gem, "gemini-decision-1") != 1 || countOf(t3Gem, "bge-reranker-base") != 0 {
		t.Fatalf("Lượt 3 (AllowedProviders=[gemini], QA-1) sai: %v", t3Gem)
	}
	t3Own := listIDs("sk-only-sys-own")
	if countOf(t3Own, "gemini-decision-1") != 1 || countOf(t3Own, "bge-reranker-base") != 0 {
		t.Fatalf("Lượt 3 (AllowedProviders=[sysOwn]) sai: %v", t3Own)
	}
	t3Cla := listIDs("sk-only-claude")
	if countOf(t3Cla, "gemini-decision-1") != 0 || countOf(t3Cla, "bge-reranker-base") != 0 {
		t.Fatalf("Lượt 3 (AllowedProviders=[claude]) lộ model không có quyền: %v", t3Cla)
	}
}

// TestDanhSachModel_QuyenKeyGoi_HaiNguonTrungModel_VaQA2ChuKeyKhoa canh gói giới hạn
// nguồn, hai nguồn riêng cùng phục vụ 1 model, nguồn tắt hết khoá, và QA-2 (chủ key bị khoá).
func TestDanhSachModel_QuyenKeyGoi_HaiNguonTrungModel_VaQA2ChuKeyKhoa(t *testing.T) {
	a := dựngApp(t, nil)
	now := store.Now()
	if _, err := a.DB.SQL().Exec(
		`INSERT INTO upstream_accounts (id, provider, status, disabled, first_seen, last_seen) VALUES ('codex:1','codex','active',0,?,?)`,
		now, now); err != nil {
		t.Fatal(err)
	}

	// Hai nguồn riêng A và B cùng phục vụ "bge-m3"; nguồn C tắt hết khoá riêng phục vụ "dead-embed".
	_, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "SourceA",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1",
		Models:  []catalog.ConfigModel{{Name: "bge-m3"}},
		Keys:    []extraprov.KeyInput{{Label: "a1", APIKey: "pa-aaa-1111"}},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	srcB, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "SourceB",
		Dialect: "openai",
		BaseURL: "https://api.cohere.com",
		Models:  []catalog.ConfigModel{{Name: "bge-m3"}},
		Keys:    []extraprov.KeyInput{{Label: "b1", APIKey: "co-bbb-2222"}},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "SourceDead",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1",
		Models:  []catalog.ConfigModel{{Name: "dead-embed"}},
		Keys:    []extraprov.KeyInput{{Label: "d1", APIKey: "pa-ddd-3333", Disabled: true}},
	}, extraprov.SaveOptions{})
	if err != nil {
		t.Fatal(err)
	}

	// Key chỉ dùng gói giới hạn codex (tắt ví) -> không được thấy bge-m3 hay dead-embed.
	themKeyThu(t, a.DB, "k-pkg", "sk-pkg-codex", nil, nil, false)
	if _, err := plans.Attach(a.DB, plans.AttachInput{
		KeyID:     "k-pkg",
		UserID:    "u1",
		CreatedBy: "thu",
		QuotaMode: plans.ModeLifetime,
		PkgRefs:   []string{"codex"},
		Lines:     []plans.Line{{Dimension: plans.DimensionCredit}},
	}); err != nil {
		t.Fatal(err)
	}
	body := `{"object":"list","data":[{"id":"gpt-5","object":"model","created":1700000000,"owned_by":"openai"}]}`
	raPkg, okPkg := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "",
		map[string][]string{"Authorization": {"Bearer sk-pkg-codex"}}, body))
	if okPkg {
		gotPkg := giaiOpenAI(t, raPkg)
		for _, m := range gotPkg.Data {
			if m.ID == "bge-m3" || m.ID == "dead-embed" {
				t.Fatalf("gói chỉ codex vẫn lộ model nguồn riêng %q: %+v", m.ID, gotPkg.Data)
			}
		}
	}

	// Key chỉ cho phép SourceB -> vẫn thấy bge-m3 (từ nguồn B) và KHÔNG thấy dead-embed.
	themKeyThu(t, a.DB, "k-srcb", "sk-only-srcb", nil, []string{srcB.Provider}, true)
	raB, okB := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "",
		map[string][]string{"Authorization": {"Bearer sk-only-srcb"}}, `{"object":"list","data":[]}`))
	if !okB {
		t.Fatal("key có quyền SourceB phải thấy bge-m3")
	}
	gotB := giaiOpenAI(t, raB)
	if len(gotB.Data) != 1 || gotB.Data[0].ID != "bge-m3" {
		t.Fatalf("key chỉ SourceB nhận %+v, muốn đúng [bge-m3]", gotB.Data)
	}

	// Key không giới hạn cũng KHÔNG được thấy dead-embed (mọi khoá riêng đã tắt).
	raAll, okAll := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", bearer(), `{"object":"list","data":[]}`))
	if !okAll {
		t.Fatal("key không giới hạn phải thấy bge-m3")
	}
	gotAll := giaiOpenAI(t, raAll)
	for _, m := range gotAll.Data {
		if m.ID == "dead-embed" {
			t.Fatalf("nguồn tắt hết khoá riêng vẫn lộ dead-embed: %+v", gotAll.Data)
		}
	}

	// QA-2: Chủ key bị khoá -> phải ẩn toàn bộ model CPA lẫn nguồn riêng (data: []).
	if _, err := a.DB.SQL().Exec(`UPDATE users SET status = 'suspended' WHERE id = 'u1'`); err != nil {
		t.Fatal(err)
	}
	raLock, okLock := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", bearer(), body))
	if !okLock {
		t.Fatal("chủ key bị khoá phải lọc sạch danh sách model")
	}
	gotLock := giaiOpenAI(t, raLock)
	if len(gotLock.Data) != 0 {
		t.Fatalf("chủ key bị khoá vẫn thấy model: %+v", gotLock.Data)
	}
}

// TestDanhSachModel_ChongTuMoiVaKhongChenSaiDinhDang canh khoá chống vòng tự mồi
// X-MKP-Internal-Sync, Kind != model_list, không chèn vào Codex/Grok Shell/Gemini/Anthropic,
// và cập nhật first_id/last_id khi lọc danh sách Anthropic.
func TestDanhSachModel_ChongTuMoiVaKhongChenSaiDinhDang(t *testing.T) {
	a := dựngApp(t, []string{"claude-b", "voyage-4"})
	if _, err := extraprov.SaveSource(a.DB, testOwnSecret, extraprov.KindEmbed, extraprov.SourceInput{
		Name:    "Voyage AI",
		Dialect: "openai",
		BaseURL: "https://api.voyageai.com/v1",
		Models:  []catalog.ConfigModel{{Name: "voyage-4"}},
		Keys:    []extraprov.KeyInput{{Label: "v1", APIKey: "pa-voyage-1111"}},
	}, extraprov.SaveOptions{}); err != nil {
		t.Fatal(err)
	}

	if _, err := a.DB.SQL().Exec(`INSERT INTO host_models (model, owned_by, provider_hint, seen_at) VALUES ('claude-b','anthropic','claude',?)`, store.Now()); err != nil {
		t.Fatal(err)
	}
	openAIBody := `{"object":"list","data":[{"id":"claude-b","object":"model","owned_by":"anthropic"}]}`

	// 1. Header nội bộ X-MKP-Internal-Sync: 1 -> nhường hoàn toàn (không tự mồi host_models).
	hdrSync := map[string][]string{
		"Authorization":       {"Bearer " + khoáThử},
		"X-MKP-Internal-Sync": {"1"},
	}
	if _, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", hdrSync, openAIBody)); đãXử {
		t.Fatal("yêu cầu mang X-MKP-Internal-Sync phải nhường hoàn toàn")
	}
	if okChat, _ := a.servedByKind(request.KindChat, "voyage-4"); okChat {
		t.Fatal("voyage-4 không được phép đi qua đường KindChat")
	}

	// 2. Kind == "execution" -> không bao giờ chạm thân.
	if _, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "execution", "openai", "", bearer(), openAIBody)); đãXử {
		t.Fatal("Kind=execution không được đụng vào thân")
	}

	// 3. Grok Shell (User-Agent chứa grok-shell, kể cả data rỗng) -> không chèn model nguồn riêng.
	hdrGrok := map[string][]string{
		"Authorization": {"Bearer " + khoáThử},
		"User-Agent":    {"grok-shell/0.9"},
	}
	if _, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", hdrGrok, `{"object":"list","data":[]}`)); đãXử {
		t.Fatal("Grok Shell data rỗng không được chèn model nguồn riêng")
	}
	grokNonEmpty := `{"object":"list","data":[{"id":"claude-b","model":"claude-b","api_backend":"responses"}]}`
	if _, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", bearer(), grokNonEmpty)); đãXử {
		t.Fatal("Grok Shell có api_backend không được chèn model nguồn riêng")
	}

	// 4. Codex CLI ("models" + "slug") -> không chèn model nguồn riêng.
	codexBody := `{"models":[{"slug":"claude-b","display_name":"Claude B"}]}`
	if _, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "openai", "", bearer(), codexBody)); đãXử {
		t.Fatal("Codex CLI không được chèn model nguồn riêng")
	}

	// 5. Gemini (SourceFormat="gemini") -> không chèn model nguồn riêng.
	gemBody := `{"models":[{"name":"models/claude-b"}]}`
	if _, đãXử := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "gemini", "", bearer(), gemBody)); đãXử {
		t.Fatal("Gemini /v1beta/models không được chèn model nguồn riêng")
	}

	// 6. Anthropic (SourceFormat="claude"): KHÔNG chèn voyage-4, và phải cập nhật first_id/last_id khi lọc.
	anthBody := `{"data":[{"id":"claude-a"},{"id":"claude-b"},{"id":"claude-c"}],"first_id":"claude-a","last_id":"claude-c","has_more":false}`
	raAnth, okAnth := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "claude", "", bearer(), anthBody))
	if !okAnth {
		t.Fatal("Anthropic phải lọc bỏ claude-a và claude-c")
	}
	var anthOut struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		FirstID string `json:"first_id"`
		LastID  string `json:"last_id"`
		HasMore bool   `json:"has_more"`
	}
	if err := json.Unmarshal([]byte(đọcThân(t, raAnth)), &anthOut); err != nil {
		t.Fatalf("giải thân Anthropic: %v", err)
	}
	if len(anthOut.Data) != 1 || anthOut.Data[0].ID != "claude-b" {
		t.Fatalf("Anthropic data = %+v, muốn chỉ [claude-b] (không chèn voyage-4)", anthOut.Data)
	}
	if anthOut.FirstID != "claude-b" || anthOut.LastID != "claude-b" {
		t.Fatalf("Anthropic first_id=%q last_id=%q, muốn đều là claude-b", anthOut.FirstID, anthOut.LastID)
	}

	// Anthropic bị lọc sạch thành rỗng -> first_id="" và last_id="".
	anthEmptySrc := `{"data":[{"id":"claude-a"}],"first_id":"claude-a","last_id":"claude-a","has_more":false}`
	raAnth2, okAnth2 := a.lọcDanhSáchModel(payloadDayDu(t, "model_list", "claude", "", bearer(), anthEmptySrc))
	if !okAnth2 {
		t.Fatal("Anthropic phải lọc bỏ claude-a")
	}
	var anthOut2 struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
		FirstID string `json:"first_id"`
		LastID  string `json:"last_id"`
	}
	if err := json.Unmarshal([]byte(đọcThân(t, raAnth2)), &anthOut2); err != nil {
		t.Fatalf("giải thân Anthropic rỗng: %v", err)
	}
	if len(anthOut2.Data) != 0 || anthOut2.FirstID != "" || anthOut2.LastID != "" {
		t.Fatalf("Anthropic rỗng: data=%+v first_id=%q last_id=%q", anthOut2.Data, anthOut2.FirstID, anthOut2.LastID)
	}
}
