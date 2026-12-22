package scheduler

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestTranDemDungNhungKhoaDuocChay: khoá nào cổng chọn cho chạy theo một mục thì trần của mục ấy
// đếm đúng những lượt của khoá đó. Soi cả ba trần: gán trên key, của gói, và trên nguồn.
func TestTranDemDungNhungKhoaDuocChay(t *testing.T) {
	db := openTestDB(t, "key-1", "bam-1", nil)
	dòng := []struct{ ncc, mã string }{
		{"claude", "claude:apikey:a1a1a1a1a1a1"},
		{"claude", "claude:apikey:b2b2b2b2b2b2"},
		{"codex", "codex-mot.json"},
		{"mkp-embed-abcd1234abcd", "mkp-embed:abcd1234abcd"},
		{"mkp-embed-abcd1234abcd", "mkp-embed:abcd1234abcd:bm-aaaaaa"},
		{"mkp-embed-abcd1234abcd", "mkp-embed:abcd1234abcd:c3c3c3"},
		{"mkp-embed-abcd1234abce", "mkp-embed:abcd1234abce"},
		{"mkp-rerank-0123456789ab", "mkp-rerank:0123456789ab:bm-bbbbbb"},
	}
	now := store.Now()
	for i, d := range dòng {
		id := string(rune('a' + i))
		if _, err := db.SQL().Exec(`INSERT INTO requests (request_id, key_id, user_id, started_at) VALUES (?, 'key-1', 'user-1', ?)`, id, now); err != nil {
			t.Fatal(err)
		}
		// Mỗi dòng một luỹ thừa của hai, nên tổng nói được những dòng nào đã đếm.
		if _, err := db.SQL().Exec(`
			INSERT INTO settlements (request_id, attempt_key, key_id, user_id, group_id, kind, provider, auth_id,
				total_tokens, billed_tokens, multiplier, settled_at)
			VALUES (?, 'served', 'key-1', 'user-1', 'nhom-1', 'served', ?, ?, ?, ?, 1, ?)`,
			id, d.ncc, d.mã, 1<<i, 1<<i, now); err != nil {
			t.Fatal(err)
		}
	}
	mong := func(khớp func(ncc, mã string) bool) (tổng int64) {
		for i, d := range dòng {
			if khớp(d.ncc, d.mã) {
				tổng += 1 << i
			}
		}
		return tổng
	}
	for _, ref := range []string{
		"claude:apikey:a1a1a1a1a1a1", "a1a1a1a1a1a1", "claude:claude:apikey:a1a1a1a1a1a1", "codex-mot.json",
		"codex:codex-mot.json", "mkp-embed:abcd1234abcd", "mkp-embed:abcd1234abcd:c3c3c3",
		"mkp-embed-abcd1234abcd:mkp-embed:abcd1234abcd", "mkp-embed-abcd1234abcd:mkp-embed:abcd1234abcd:c3c3c3",
		"mkp-embed:mkp-embed:abcd1234abcd", "mkp-rerank:0123456789ab",
	} {
		muốn := mong(func(ncc, mã string) bool { return candidateMatches(mã, ref, ncc) })
		if muốn == 0 {
			t.Fatalf("tiền đề sai: %s không cho khoá nào chạy", ref)
		}
		if got, err := BindingUsage(db, "key-1", Binding{AccountRef: ref, CapDimension: "token"}); err != nil || got != muốn {
			t.Errorf("trần gán trên key %s đếm %b, khoá được chạy là %b (%v)", ref, got, muốn, err)
		}
	}
	for _, ref := range []string{
		"claude", "claude:claude:apikey:a1a1a1a1a1a1", "codex:codex-mot.json", "mkp-embed", "mkp-embed-abcd1234abcd",
		"mkp-embed-abcd1234abcd:mkp-embed:abcd1234abcd", "mkp-embed-abcd1234abcd:mkp-embed:abcd1234abcd:c3c3c3",
		"mkp-embed:mkp-embed:abcd1234abcd",
	} {
		muốn := mong(func(ncc, mã string) bool { return plans.RefMatches([]string{ref}, ncc, mã) })
		if muốn == 0 {
			t.Fatalf("tiền đề sai: %s không khớp khoá nào", ref)
		}
		gói, err := plans.CredentialUsage(db, "nhom-1", plans.Credential{AccountRef: ref, CapDimension: "token"})
		if err != nil || gói != muốn {
			t.Errorf("trần của gói %s đếm %b, muốn %b (%v)", ref, gói, muốn, err)
		}
		nguồn, err := plans.SourceCapUsed(db, plans.SourceCap{Ref: ref, Dimension: "token", WindowHours: 1}, now)
		if err != nil || nguồn != muốn {
			t.Errorf("trần trên nguồn %s đếm %b, muốn %b (%v)", ref, nguồn, muốn, err)
		}
	}
}
