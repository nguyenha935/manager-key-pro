package scheduler

import (
	"testing"
)

// ALLOWLIST GHIM ĐƯỢC TỪNG CREDENTIAL, không chỉ tên nhà cung cấp.
//
// Trước bản này allowlist chỉ lưu được tên provider, nên một key muốn dùng đúng MỘT
// trong 7 credential codex thì không khai được. Trang admin lại hiện một dòng cho mỗi
// credential trong khi giá trị chọn là tên provider — 23 ô cho 11 giá trị thật, tick
// cái nào cũng như nhau.

func TestPinnedCredentialWinsInMixedMode(t *testing.T) {
	db := newDB(t)
	// Ghim ĐÚNG một credential codex.
	key := seedKey(t, db, []string{"codex:auth-2"})
	got := HandlePick(db, PickRequest{
		// Chế độ mixed: host để Provider rỗng, provider thật nằm ở từng candidate.
		Candidates: []AuthCandidate{
			cand("auth-1", "codex"),
			cand("auth-2", "codex"),
			cand("auth-3", "codex"),
		},
	}, key.KeyHash)
	if got.Refuse {
		t.Fatalf("bị từ chối trong khi credential được ghim CÓ trong danh sách: %+v", got)
	}
	if got.Resp.AuthID != "auth-2" {
		t.Fatalf("chọn %q, muốn auth-2 — credential được ghim là cái duy nhất được phép",
			got.Resp.AuthID)
	}
}

// GHIM CŨNG PHẢI CHẶN TRÊN ĐƯỜNG MỘT-PROVIDER.
//
// Host gửi kèm Provider cho phần lớn request. Bản đầu con chỉ cắt candidate ở chế độ
// mixed, nên đường này bỏ qua mục ghim và cho cả 7 credential codex đi qua — cùng một
// allowlist mà hai đường thi hành khác nhau.
func TestPinnedCredentialAlsoNarrowsSingleProviderPath(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"codex:auth-2"})
	got := HandlePick(db, PickRequest{
		Provider: "codex", // host đã biết provider
		Candidates: []AuthCandidate{
			cand("auth-1", "codex"),
			cand("auth-2", "codex"),
		},
	}, key.KeyHash)
	if got.Refuse {
		t.Fatalf("từ chối oan: %+v", got)
	}
	if got.Resp.AuthID != "auth-2" {
		t.Fatalf("chọn %q, muốn auth-2 — mục ghim phải cắt cả đường một-provider",
			got.Resp.AuthID)
	}
}

// Không credential nào khớp mục ghim thì phải TỪ CHỐI, không lặng lẽ đi qua cái khác.
func TestPinnedCredentialMissingRefuses(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"codex:auth-khong-ton-tai"})
	got := HandlePick(db, PickRequest{
		Provider:   "codex",
		Candidates: []AuthCandidate{cand("auth-1", "codex")},
	}, key.KeyHash)
	if !got.Refuse {
		t.Fatalf("credential được ghim không có mặt mà vẫn cho đi: %+v", got)
	}
	if got.Code != "provider_not_allowed" || got.Status != 403 {
		t.Errorf("mã từ chối = %q status = %d", got.Code, got.Status)
	}
}

// TÊN PROVIDER THUẦN VẪN PHẢI HOẠT ĐỘNG NGUYÊN VẸN.
//
// Mọi key đang chạy đều khai theo dạng đó. Đổi ý nghĩa của dữ liệu cũ là chặn oan
// lưu lượng thật.
func TestPlainProviderEntryStillAllowsEveryCredential(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"codex"})
	for _, id := range []string{"auth-1", "auth-2", "auth-3"} {
		got := HandlePick(db, PickRequest{
			Provider:   "codex",
			Candidates: []AuthCandidate{cand(id, "codex")},
		}, key.KeyHash)
		if got.Refuse {
			t.Fatalf("tên provider thuần phải cho MỌI credential, %s bị chặn: %+v", id, got)
		}
	}
}

// TRỘN HAI DẠNG: cho cả một nhà cung cấp, và ghim một credential của nhà cung cấp khác.
func TestMixedPlainAndPinnedEntries(t *testing.T) {
	db := newDB(t)
	key := seedKey(t, db, []string{"kiro", "codex:auth-2"})

	// kiro: mọi credential đi qua.
	if got := HandlePick(db, PickRequest{
		Provider:   "kiro",
		Candidates: []AuthCandidate{cand("kiro-9", "kiro")},
	}, key.KeyHash); got.Refuse {
		t.Errorf("kiro khai thuần mà credential bị chặn: %+v", got)
	}
	// codex: chỉ auth-2.
	got := HandlePick(db, PickRequest{
		Candidates: []AuthCandidate{cand("auth-1", "codex"), cand("auth-2", "codex")},
	}, key.KeyHash)
	if got.Refuse || got.Resp.AuthID != "auth-2" {
		t.Errorf("codex ghim auth-2, nhận %+v", got)
	}
	// Nhà cung cấp không khai: vẫn phải từ chối.
	if got := HandlePick(db, PickRequest{
		Provider:   "claude",
		Candidates: []AuthCandidate{cand("claude-1", "claude")},
	}, key.KeyHash); !got.Refuse {
		t.Errorf("nhà cung cấp không khai mà cho đi: %+v", got)
	}
}

// TÁCH TÊN PHẢI ĐÚNG với id chứa nhiều dấu hai chấm.
//
// id credential của CPA có dạng "claude:apikey:8da3a8c3" — tách từ phải sang là cắt
// sai, nên phải tách ở dấu ":" ĐẦU TIÊN.
func TestSplitProviderEntryHandlesColonsInsideID(t *testing.T) {
	prov, cred := splitProviderEntry("claude:claude:apikey:8da3a8c3")
	if prov != "claude" || cred != "claude:apikey:8da3a8c3" {
		t.Fatalf("tách ra (%q, %q), muốn (claude, claude:apikey:8da3a8c3)", prov, cred)
	}
	prov, cred = splitProviderEntry("codex")
	if prov != "codex" || cred != "" {
		t.Fatalf("tên thuần tách ra (%q, %q), muốn (codex, rỗng)", prov, cred)
	}
}

// Ghim credential có id nhiều dấu hai chấm phải chọn đúng cái đó — đây là hình dạng
// id THẬT của CPA, không phải trường hợp bịa.
func TestPinnedCredentialWithRealCPAIDShape(t *testing.T) {
	db := newDB(t)
	const realID = "claude:apikey:8da3a8c3a25b"
	key := seedKey(t, db, []string{"claude:" + realID})
	got := HandlePick(db, PickRequest{
		Candidates: []AuthCandidate{
			cand("claude:apikey:khac", "claude"),
			cand(realID, "claude"),
		},
	}, key.KeyHash)
	if got.Refuse {
		t.Fatalf("từ chối oan: %+v", got)
	}
	if got.Resp.AuthID != realID {
		t.Fatalf("chọn %q, muốn %q", got.Resp.AuthID, realID)
	}
}
