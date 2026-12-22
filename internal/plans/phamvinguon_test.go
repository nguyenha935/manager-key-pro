package plans

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestRefMatchesHaiHinhDang(t *testing.T) {
	refs := []string{"kiro", "codex:a.json", "claude:claude:apikey:fd74"}
	cases := []struct {
		provider, id string
		want         bool
	}{
		{"kiro", "bat-ky.json", true},
		{"codex", "a.json", true},
		{"codex", "b.json", false},
		{"claude", "claude:apikey:fd74", true},
		{"", "a.json", false},
		{"gemini", "", false},
	}
	for _, c := range cases {
		if got := RefMatches(refs, c.provider, c.id); got != c.want {
			t.Errorf("RefMatches(%s, %s) = %v, muốn %v", c.provider, c.id, got, c.want)
		}
	}
}

func dòngNguồn(id, ref string, total, used int64) KeyPackage {
	p := dòng(id, "", total, used)
	if ref != "" {
		p.ScopeRefs = []string{ref}
	}
	return p
}

// Dòng theo nguồn đầy KHÔNG chặn nhóm: nó chỉ loại nguồn của nó. Dòng chung đầy
// thì chặn.
func TestRouteForDongTheoNguon(t *testing.T) {
	g := Group{Members: []KeyPackage{dòngNguồn("chung", "", 1000, 0), dòngNguồn("kiro", "kiro", 10, 10)}}
	r := g.RouteFor(1, "m", "m")
	if !r.Serves || !r.Common || len(r.FullRefs) != 1 || r.FullRefs[0] != "kiro" || len(r.OpenRefs) != 0 {
		t.Fatalf("route %+v, muốn phục vụ, có dòng chung, kiro đầy", r)
	}
	g.Members[0].UsedRaw = 1000
	if g.RouteFor(1, "m", "m").Serves {
		t.Fatal("dòng chung đầy mà nhóm vẫn nhận lượt")
	}
}

// Nhóm chỉ có dòng theo nguồn: nhận lượt khi còn ít nhất một nguồn còn chỗ, và
// lượt chỉ chạy được trên các nguồn ấy.
func TestRouteForChiCoDongTheoNguon(t *testing.T) {
	g := Group{Members: []KeyPackage{dòngNguồn("kiro", "kiro", 10, 0), dòngNguồn("codex", "codex", 10, 10)}}
	r := g.RouteFor(1, "m", "m")
	if !r.Serves || r.Common || len(r.OpenRefs) != 1 || r.OpenRefs[0] != "kiro" {
		t.Fatalf("route %+v, muốn phục vụ qua kiro", r)
	}
	g.Members[0].UsedRaw = 10
	if g.RouteFor(1, "m", "m").Serves {
		t.Fatal("mọi nguồn đều đầy mà nhóm vẫn nhận lượt")
	}
}

func TestAppliesToCallKhopNguon(t *testing.T) {
	p := dòngNguồn("kiro", "kiro", 10, 0)
	if !p.AppliesToCall("m", "m", "kiro", "x.json") {
		t.Fatal("dòng nguồn kiro không tính cho lượt chạy trên kiro")
	}
	if p.AppliesToCall("m", "m", "codex", "x.json") {
		t.Fatal("dòng nguồn kiro tính cho lượt chạy trên codex")
	}
	if !dòngNguồn("chung", "", 10, 0).AppliesToCall("m", "m", "codex", "x.json") {
		t.Fatal("dòng chung không tính cho mọi nguồn")
	}
}

func TestTranTrenNguonKiemHinhDang(t *testing.T) {
	ok := SourceCap{Ref: "kiro", Dimension: DimensionCredit, Amount: 1, WindowHours: 24}
	if err := ValidateSourceCap(ok); err != nil {
		t.Fatalf("trần hợp lệ bị từ chối: %v", err)
	}
	for _, bad := range []SourceCap{
		{Ref: "", Dimension: DimensionCredit, Amount: 1, WindowHours: 24},
		{Ref: "kiro", Dimension: "lạ", Amount: 1, WindowHours: 24},
		{Ref: "kiro", Dimension: DimensionCredit, Amount: 0, WindowHours: 24},
		{Ref: "kiro", Dimension: DimensionCredit, Amount: 1, WindowHours: 0},
	} {
		if ValidateSourceCap(bad) == nil {
			t.Errorf("trần sai hình dạng mà qua: %+v", bad)
		}
	}
}

func TestOwnProvider6BHelpersVaRefMatches(t *testing.T) {
	k, src, ok := OwnProviderSourceID("mkp-systemone-b2b2b2b2b2b2")
	if !ok || k != "systemone" || src != "mkp-systemone:b2b2b2b2b2b2" {
		t.Fatalf("OwnProviderSourceID = (%q, %q, %v)", k, src, ok)
	}
	if _, _, ok := OwnProviderSourceID("mkp-systemone:b2b2b2b2b2b2"); ok {
		t.Fatal("OwnProviderSourceID không được khớp chuỗi có dấu hai chấm")
	}
	if p, ok := ProviderFromOwnAuthID("mkp-embed:d6d6d6d6d6d6:k2abcd"); !ok || p != "mkp-embed-d6d6d6d6d6d6" {
		t.Fatalf("ProviderFromOwnAuthID = (%q, %v)", p, ok)
	}
	if !IsLegacyOwnFamily("mkp-rerank") || IsLegacyOwnFamily("mkp-rerank-abc") {
		t.Fatal("IsLegacyOwnFamily sai")
	}

	// Nhánh chuẩn mới: đúng 1 khoá cụ thể không ăn lan sang khoá #2 cùng nguồn.
	key1Ref := []string{"mkp-embed-d6d6d6d6d6d6:mkp-embed:d6d6d6d6d6d6"}
	if !RefMatches(key1Ref, "mkp-embed-d6d6d6d6d6d6", "mkp-embed:d6d6d6d6d6d6") {
		t.Fatal("nhánh mới không khớp khoá #1")
	}
	if RefMatches(key1Ref, "mkp-embed-d6d6d6d6d6d6", "mkp-embed:d6d6d6d6d6d6:k2abcd") {
		t.Fatal("nhánh mới ăn lan sang khoá #2 cùng nguồn")
	}
	// Cả nguồn riêng: khớp cả khoá #1 lẫn khoá #2.
	srcRef := []string{"mkp-embed-d6d6d6d6d6d6"}
	if !RefMatches(srcRef, "mkp-embed-d6d6d6d6d6d6", "mkp-embed:d6d6d6d6d6d6:k2abcd") {
		t.Fatal("ref cả nguồn không khớp khoá #2")
	}
	// Nhánh họ cũ tương thích ngược: mkp-rerank:mkp-rerank:r1 khớp cả r1 lẫn r1:sub.
	legacyRef := []string{"mkp-rerank:mkp-rerank:r1"}
	if !RefMatches(legacyRef, "mkp-rerank-r1", "mkp-rerank:r1") {
		t.Fatal("nhánh họ cũ không khớp mkp-rerank-r1")
	}
	if !RefMatches(legacyRef, "mkp-rerank-r1", "mkp-rerank:r1:k2abcd") {
		t.Fatal("nhánh họ cũ không khớp khoá con r1:k2abcd")
	}
	if RefMatches(legacyRef, "mkp-rerank-r2", "mkp-rerank:r2") {
		t.Fatal("nhánh họ cũ khớp nhầm sang nguồn r2")
	}
}

func TestOwnProvider6BCredentialUsageVaSourceCapUsed(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "plans6b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := store.Now()
	// Chèn 3 dòng chốt: 1 lịch sử họ cũ (Jev), 1 mới (Jev khoá #2), 1 lịch sử nguồn khác (OpenCode).
	for _, r := range []struct {
		req, prov, auth string
		tokens          int64
	}{
		{"r1", "mkp-systemone", "mkp-systemone:b2b2b2b2b2b2", 100},
		{"r2", "mkp-systemone-b2b2b2b2b2b2", "mkp-systemone:b2b2b2b2b2b2:k2abcd", 200},
		{"r3", "mkp-systemone", "mkp-systemone:b3b3b3b3b3b3", 500},
	} {
		if _, err := db.SQL().Exec(`
			INSERT INTO requests
				(request_id, key_id, user_id, model_requested, model_resolved, auth_provider, selected_auth_id, started_at, finalized_at, outcome)
			VALUES (?, 'k1', 'u1', 'jev-1', 'jev-1', ?, ?, ?, ?, 'ok')`,
			r.req, r.prov, r.auth, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements
				(request_id, attempt_key, key_id, user_id, group_id, kind, provider, auth_id,
				 model, total_tokens, billed_tokens, billed_requests,
				 cost_micro, multiplier, settled_at)
			VALUES (?, 'served', 'k1', 'u1', 'grp1', 'served', ?, ?, 'jev-1', ?, ?, 1, 1000, 1, ?)`,
			r.req, r.prov, r.auth, r.tokens, r.tokens, now); err != nil {
			t.Fatal(err)
		}
	}

	// CredentialUsage cho cả nguồn Jev phải cộng r1 (100) + r2 (200) = 300, KHÔNG dính OpenCode (500).
	gotJev, err := CredentialUsage(db, "grp1", Credential{
		AccountRef: "mkp-systemone-b2b2b2b2b2b2", CapDimension: DimensionToken, CapAmount: 1000, CapWindowHours: 24,
	})
	if err != nil || gotJev != 300 {
		t.Fatalf("CredentialUsage(Jev) = %d (%v), muốn 300", gotJev, err)
	}
	// Riêng khoá #1 của Jev: chỉ 100.
	gotKey1, err := CredentialUsage(db, "grp1", Credential{
		AccountRef: "mkp-systemone-b2b2b2b2b2b2:mkp-systemone:b2b2b2b2b2b2", CapDimension: DimensionToken, CapAmount: 1000, CapWindowHours: 24,
	})
	if err != nil || gotKey1 != 100 {
		t.Fatalf("CredentialUsage(Jev key1) = %d (%v), muốn 100", gotKey1, err)
	}
	// SourceCapUsed cho cả nguồn Jev = 300; cho họ cũ mkp-systemone = 800.
	capJev, err := SourceCapUsed(db, SourceCap{Ref: "mkp-systemone-b2b2b2b2b2b2", Dimension: DimensionToken, Amount: 1000, WindowHours: 24}, now)
	if err != nil || capJev != 300 {
		t.Fatalf("SourceCapUsed(Jev) = %d (%v), muốn 300", capJev, err)
	}
	capFam, err := SourceCapUsed(db, SourceCap{Ref: "mkp-systemone", Dimension: DimensionToken, Amount: 1000, WindowHours: 24}, now)
	if err != nil || capFam != 800 {
		t.Fatalf("SourceCapUsed(mkp-systemone) = %d (%v), muốn 800", capFam, err)
	}
}

func TestQA741VirtualBorrowRefMatchesVaUsageVaSourceCap(t *testing.T) {
	key1Ref := []string{"mkp-embed-aabbcc112233:mkp-embed:aabbcc112233"}
	if !RefMatches(key1Ref, "mkp-embed-aabbcc112233", "mkp-embed:aabbcc112233:bm-010203") {
		t.Fatal("QA-74-1: ref khoá gốc nguồn riêng không khớp khoá mượn ảo :bm-")
	}
	if RefMatches(key1Ref, "mkp-embed-aabbcc112233", "mkp-embed:aabbcc112233:b11223") {
		t.Fatal("QA-74-1: ref khoá gốc nguồn riêng ăn lan sang khoá riêng phụ :b11223")
	}
	key2Ref := []string{"mkp-embed-aabbcc112233:mkp-embed:aabbcc112233:b11223"}
	if RefMatches(key2Ref, "mkp-embed-aabbcc112233", "mkp-embed:aabbcc112233:bm-010203") {
		t.Fatal("QA-74-1: ref khoá phụ #2 lại khớp nhầm khoá mượn ảo :bm-")
	}

	db, err := store.Open(filepath.Join(t.TempDir(), "qa741.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	now := store.Now()
	for _, r := range []struct {
		req, auth string
		tokens    int64
	}{
		{"q1", "mkp-embed:aabbcc112233", 100},
		{"q2", "mkp-embed:aabbcc112233:bm-010203", 250},
		{"q3", "mkp-embed:aabbcc112233:b11223", 400},
	} {
		if _, err := db.SQL().Exec(`
			INSERT INTO requests
				(request_id, key_id, user_id, model_requested, model_resolved, auth_provider, selected_auth_id, started_at, finalized_at, outcome)
			VALUES (?, 'k1', 'u1', 'emb-1', 'emb-1', 'mkp-embed-aabbcc112233', ?, ?, ?, 'ok')`,
			r.req, r.auth, now, now); err != nil {
			t.Fatal(err)
		}
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements
				(request_id, attempt_key, key_id, user_id, group_id, kind, provider, auth_id,
				 model, total_tokens, billed_tokens, billed_requests,
				 cost_micro, multiplier, settled_at)
			VALUES (?, 'served', 'k1', 'u1', 'grp1', 'served', 'mkp-embed-aabbcc112233', ?, 'emb-1', ?, ?, 1, 1000, 1, ?)`,
			r.req, r.auth, r.tokens, r.tokens, now); err != nil {
			t.Fatal(err)
		}
	}

	gotRoot, err := CredentialUsage(db, "grp1", Credential{
		AccountRef: "mkp-embed-aabbcc112233:mkp-embed:aabbcc112233", CapDimension: DimensionToken, CapAmount: 1000, CapWindowHours: 24,
	})
	if err != nil || gotRoot != 350 {
		t.Fatalf("QA-74-1: CredentialUsage(root) = %d (%v), muốn 350 (100+250, không dính 400)", gotRoot, err)
	}
	gotSub, err := CredentialUsage(db, "grp1", Credential{
		AccountRef: "mkp-embed-aabbcc112233:mkp-embed:aabbcc112233:b11223", CapDimension: DimensionToken, CapAmount: 1000, CapWindowHours: 24,
	})
	if err != nil || gotSub != 400 {
		t.Fatalf("QA-74-1: CredentialUsage(subkey2) = %d (%v), muốn 400", gotSub, err)
	}
	gotAll, err := CredentialUsage(db, "grp1", Credential{
		AccountRef: "mkp-embed-aabbcc112233", CapDimension: DimensionToken, CapAmount: 1000, CapWindowHours: 24,
	})
	if err != nil || gotAll != 750 {
		t.Fatalf("QA-74-1: CredentialUsage(all) = %d (%v), muốn 750", gotAll, err)
	}

	capRoot, err := SourceCapUsed(db, SourceCap{Ref: "mkp-embed-aabbcc112233:mkp-embed:aabbcc112233", Dimension: DimensionToken, Amount: 1000, WindowHours: 24}, now)
	if err != nil || capRoot != 350 {
		t.Fatalf("QA-74-1: SourceCapUsed(root) = %d (%v), muốn 350", capRoot, err)
	}
	capSub, err := SourceCapUsed(db, SourceCap{Ref: "mkp-embed-aabbcc112233:mkp-embed:aabbcc112233:b11223", Dimension: DimensionToken, Amount: 1000, WindowHours: 24}, now)
	if err != nil || capSub != 400 {
		t.Fatalf("QA-74-1: SourceCapUsed(subkey2) = %d (%v), muốn 400", capSub, err)
	}
	capAll, err := SourceCapUsed(db, SourceCap{Ref: "mkp-embed-aabbcc112233", Dimension: DimensionToken, Amount: 1000, WindowHours: 24}, now)
	if err != nil || capAll != 750 {
		t.Fatalf("QA-74-1: SourceCapUsed(all) = %d (%v), muốn 750", capAll, err)
	}
}

func TestQA741VirtualBorrowSourceIDBien(t *testing.T) {
	cases := []struct {
		in      string
		wantSrc string
		wantOK  bool
	}{
		{"mkp-embed:aabbcc112233:bm-010203", "mkp-embed:aabbcc112233", true},
		{"mkp-rerank:112233445566:bm-abcdef", "mkp-rerank:112233445566", true},
		{"mkp-live:deadbeef0001:bm-998877", "mkp-live:deadbeef0001", true},
		{"mkp-systemone:b2b2b2b2b2b2:bm-123456", "mkp-systemone:b2b2b2b2b2b2", true},
		{"mkp-embed:aabbcc112233:b11223", "", false},
		{"mkp-embed:aabbcc112233:bm-", "", false},
		{"mkp-embed:aabbcc112233:bm-a:b", "", false},
		{"mkp-embed:aabbcc112233", "", false},
		{"gemini:apikey:bm-010203", "", false},
		{"mkp-embed::bm-010203", "", false},
	}
	for _, tc := range cases {
		gotSrc, gotOK := VirtualBorrowSourceID(tc.in)
		if gotOK != tc.wantOK || gotSrc != tc.wantSrc {
			t.Errorf("VirtualBorrowSourceID(%q) = (%q, %v), muốn (%q, %v)", tc.in, gotSrc, gotOK, tc.wantSrc, tc.wantOK)
		}
	}
}
