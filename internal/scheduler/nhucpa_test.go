package scheduler

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Chọn giống máy chủ trong tập đã cắt: xem nhucpa.go. Các phép kiểm dựng danh
// sách ứng viên ĐÚNG như máy chủ v8.0.2 gửi: sắp theo ID, trộn mọi bậc ưu tiên.

func đặtChiếnLược(t *testing.T, v string) {
	t.Helper()
	cũ := chiếnLượcMáyChủ
	chiếnLượcMáyChủ = func() string { return v }
	t.Cleanup(func() { chiếnLượcMáyChủ = cũ })
}

func kiro(id string, priority int, weight string) Candidate {
	c := Candidate{ID: id, Provider: "kiro", Priority: priority}
	if weight != "" {
		c.Attributes = map[string]string{"weight": weight}
	}
	return c
}

// lượtTrộn là một lượt chế độ trộn (Provider rỗng): ba tài khoản kiro sắp theo
// ID và một credential claude mà danh sách cho phép của key cắt ra.
func lượtTrộn(cands ...Candidate) PickRequest {
	return PickRequest{Model: "claude-opus-5.5",
		Candidates: append(cands, Candidate{ID: "claude-x", Provider: "claude"})}
}

func đếm(t *testing.T, db *store.DB, keyHash string, req PickRequest, n int) map[string]int {
	t.Helper()
	counts := map[string]int{}
	for i := 0; i < n; i++ {
		resp, refusal, err := HandlePick(db, req, keyHash)
		if err != nil || refusal != nil || !resp.Handled {
			t.Fatalf("lượt %d: resp=%+v refusal=%v err=%v", i, resp, refusal, err)
		}
		counts[resp.AuthID]++
	}
	return counts
}

// ĐÂY LÀ LỖI ĐÃ CHẠY TRÊN BẢN THẬT: key chỉ được dùng kiro, mọi lượt dồn vào
// tài khoản có ID nhỏ nhất. Bản trước cho 30/0/0.
func TestDanhSachChoPhepXoayDeuNhuMayChu(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	db := openTestDB(t, "key-kiro", "hash-kiro", []string{"kiro"})
	req := lượtTrộn(kiro("kiro-a", 0, ""), kiro("kiro-b", 0, ""), kiro("kiro-c", 0, ""))
	counts := đếm(t, db, "hash-kiro", req, 30)
	if counts["kiro-a"] != 10 || counts["kiro-b"] != 10 || counts["kiro-c"] != 10 {
		t.Fatalf("chia lượt = %v, muốn 10/10/10", counts)
	}
}

// Chia theo trọng số của tệp xác thực, cùng phép xoay mượt của máy chủ: 3/1/1
// thì mỗi năm lượt có ba lượt vào credential nặng nhất, KHÔNG dồn thành khối.
func TestTrongSoChiaDungTiLeVaKhongDonKhoi(t *testing.T) {
	đặtChiếnLược(t, xoayTrọngSố)
	db := openTestDB(t, "key-ts", "hash-ts", []string{"kiro"})
	req := lượtTrộn(kiro("kiro-a", 0, "1"), kiro("kiro-b", 0, "3"), kiro("kiro-c", 0, ""))
	var dãy []string
	counts := map[string]int{}
	for i := 0; i < 50; i++ {
		resp, refusal, err := HandlePick(db, req, "hash-ts")
		if err != nil || refusal != nil {
			t.Fatalf("lượt %d: refusal=%v err=%v", i, refusal, err)
		}
		counts[resp.AuthID]++
		dãy = append(dãy, resp.AuthID)
	}
	if counts["kiro-b"] != 30 || counts["kiro-a"] != 10 || counts["kiro-c"] != 10 {
		t.Fatalf("chia lượt = %v, muốn kiro-b 30, kiro-a 10, kiro-c 10", counts)
	}
	for i := 2; i < len(dãy); i++ {
		if dãy[i] == "kiro-b" && dãy[i-1] == "kiro-b" && dãy[i-2] == "kiro-b" {
			t.Fatalf("ba lượt liền vào kiro-b ở lượt %d: phép xoay mượt không dồn khối, dãy %v", i, dãy[:10])
		}
	}
}

// Chỉ bậc ưu tiên CAO NHẤT được chọn. Máy chủ gửi cả bậc dưới vì plugin khai
// scheduler_across_priorities; bậc dưới chỉ tới lượt khi bậc trên vắng mặt.
func TestChiChonBacUuTienCaoNhat(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	db := openTestDB(t, "key-bac", "hash-bac", []string{"kiro"})
	req := lượtTrộn(kiro("kiro-a", 5, ""), kiro("kiro-b", 10, ""), kiro("kiro-c", 10, ""))
	counts := đếm(t, db, "hash-bac", req, 20)
	if counts["kiro-a"] != 0 || counts["kiro-b"] != 10 || counts["kiro-c"] != 10 {
		t.Fatalf("chia lượt = %v, muốn kiro-a 0 (bậc 5), kiro-b và kiro-c mỗi cái 10 (bậc 10)", counts)
	}
	// Bậc trên đang nghỉ thì máy chủ không gửi nó, và bậc dưới tới lượt.
	chỉBậcDưới := lượtTrộn(kiro("kiro-a", 5, ""))
	if resp, refusal, err := HandlePick(db, chỉBậcDưới, "hash-bac"); err != nil || refusal != nil || resp.AuthID != "kiro-a" {
		t.Fatalf("bậc trên vắng mặt: resp=%+v refusal=%v err=%v, muốn kiro-a", resp, refusal, err)
	}
}

// fill-first của máy chủ lấy ứng viên đầu theo ID.
func TestFillFirstLayUngVienDau(t *testing.T) {
	đặtChiếnLược(t, lấpĐầy)
	db := openTestDB(t, "key-ff", "hash-ff", []string{"kiro"})
	req := lượtTrộn(kiro("kiro-c", 0, ""), kiro("kiro-a", 0, ""), kiro("kiro-b", 0, ""))
	if counts := đếm(t, db, "hash-ff", req, 10); counts["kiro-a"] != 10 {
		t.Fatalf("chia lượt = %v, muốn cả 10 lượt vào kiro-a", counts)
	}
}

// Một ứng viên biến khỏi danh sách (đang nghỉ, đã thử) thì vòng xoay đi tiếp từ
// đúng chỗ, không quay về đầu. Hai ca: ứng viên vắng là ca kế tiếp (lượt 2), và
// ứng viên vắng CHÍNH LÀ lần chọn trước (lượt 5) - ca sau mới phân biệt được
// phép "lấy ID kế tiếp" với phép "tìm lần chọn trước theo vị trí".
func TestXoayDiTiepKhiUngVienVangMat(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	db := openTestDB(t, "key-vang", "hash-vang", []string{"kiro"})
	đủ := lượtTrộn(kiro("kiro-a", 0, ""), kiro("kiro-b", 0, ""), kiro("kiro-c", 0, ""))
	thiếuB := lượtTrộn(kiro("kiro-a", 0, ""), kiro("kiro-c", 0, ""))
	var dãy []string
	for _, req := range []PickRequest{đủ, thiếuB, đủ, đủ, thiếuB, đủ} {
		resp, _, _ := HandlePick(db, req, "hash-vang")
		dãy = append(dãy, resp.AuthID)
	}
	muốn := []string{"kiro-a", "kiro-c", "kiro-a", "kiro-b", "kiro-c", "kiro-a"}
	for i := range muốn {
		if dãy[i] != muốn[i] {
			t.Fatalf("dãy chọn = %v, muốn %v", dãy, muốn)
		}
	}
}

// Trọng số không dương hoặc hỏng thì bị loại, như máy chủ. Cả bậc không còn ai
// thì TỪ CHỐI: trả rỗng là máy chủ chọn lại trên cả tập gốc, qua cả claude-x.
func TestTrongSoKhongDuongBiLoai(t *testing.T) {
	đặtChiếnLược(t, xoayTrọngSố)
	db := openTestDB(t, "key-w0", "hash-w0", []string{"kiro"})
	req := lượtTrộn(kiro("kiro-a", 0, "0"), kiro("kiro-b", 0, "nope"), kiro("kiro-c", 0, "2"))
	if counts := đếm(t, db, "hash-w0", req, 6); counts["kiro-c"] != 6 {
		t.Fatalf("chia lượt = %v, muốn cả 6 lượt vào kiro-c: hai cái kia có trọng số không dùng được", counts)
	}
	hết := lượtTrộn(kiro("kiro-a", 0, "0"), kiro("kiro-b", 0, "-1"))
	resp, refusal, err := HandlePick(db, hết, "hash-w0")
	if err != nil || resp.Handled || refusal == nil ||
		refusal.Code != outcome.CodeAllowedUnavailable || refusal.HTTPStatus != 503 {
		t.Fatalf("resp=%+v refusal=%+v err=%v, muốn từ chối %s/503", resp, refusal, err, outcome.CodeAllowedUnavailable)
	}
}

// Chế độ "Dùng mặc định của CPA" của chức năng gán chọn giống máy chủ trong
// tập đã gán. Bản trước dồn cả 30 lượt vào credential đầu.
func TestCheDoCPACuaGanXoayNhuMayChu(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	db := openTestDB(t, "key-gan-cpa", "hash-gan-cpa", nil)
	for _, ref := range []string{"kiro-a", "kiro-b", "kiro-c"} {
		addBinding(t, db, "key-gan-cpa", ref, 100, 0, true)
	}
	req := PickRequest{Provider: "kiro", Model: "claude-opus-5.5", Candidates: []Candidate{
		kiro("kiro-a", 0, ""), kiro("kiro-b", 0, ""), kiro("kiro-c", 0, ""), kiro("kiro-khong-gan", 0, ""),
	}}
	counts := đếm(t, db, "hash-gan-cpa", req, 30)
	if counts["kiro-a"] != 10 || counts["kiro-b"] != 10 || counts["kiro-c"] != 10 {
		t.Fatalf("chia lượt = %v, muốn 10/10/10 và không lượt nào ra ngoài tập đã gán", counts)
	}
}

// Trạng thái xoay giữ riêng theo model: hai model của cùng một key không làm
// lệch vòng của nhau.
func TestTrangThaiXoayRiengTheoModel(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	db := openTestDB(t, "key-model", "hash-model", []string{"kiro"})
	opus := lượtTrộn(kiro("kiro-a", 0, ""), kiro("kiro-b", 0, ""))
	sonnet := opus
	sonnet.Model = "claude-sonnet-5"
	var dãy []string
	for _, req := range []PickRequest{opus, sonnet, opus, sonnet} {
		resp, _, _ := HandlePick(db, req, "hash-model")
		dãy = append(dãy, resp.AuthID)
	}
	if dãy[0] != "kiro-a" || dãy[1] != "kiro-a" || dãy[2] != "kiro-b" || dãy[3] != "kiro-b" {
		t.Fatalf("dãy chọn = %v, muốn mỗi model tự xoay: a, a, b, b", dãy)
	}
}

func ghiDanhMục(t *testing.T, db *store.DB, id, provider, status string) {
	t.Helper()
	now := store.Now()
	if _, err := db.SQL().Exec(`INSERT INTO upstream_accounts (id, provider, status, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?)`, id, provider, status, now, now); err != nil {
		t.Fatalf("ghi danh mục %s: %v", id, err)
	}
}

// Danh sách cho phép trỏ tới credential CÓ THẬT mà máy chủ không đưa ra cái nào
// thì đó là "đang không dùng được" (503), không phải "không được phép" (403).
// Credential đã gỡ khỏi máy chủ thì vẫn là 403.
func TestDuocPhepMaDangNghiLa503(t *testing.T) {
	for _, tc := range []struct {
		tên, trạngThái string
		mã             outcome.Code
		mãHTTP         int
	}{
		{"còn trong danh mục", "active", outcome.CodeAllowedUnavailable, 503},
		{"đã gỡ khỏi máy chủ", "gone", outcome.CodeProviderNotAllowed, 403},
	} {
		t.Run(tc.tên, func(t *testing.T) {
			db := openTestDB(t, "key-nghi", "hash-nghi", []string{"kiro"})
			ghiDanhMục(t, db, "kiro-a", "kiro", tc.trạngThái)
			req := PickRequest{Model: "claude-opus-5.5", Candidates: []Candidate{{ID: "claude-x", Provider: "claude"}}}
			resp, refusal, err := HandlePick(db, req, "hash-nghi")
			if err != nil || resp.Handled || refusal == nil || refusal.Code != tc.mã || refusal.HTTPStatus != tc.mãHTTP {
				t.Fatalf("resp=%+v refusal=%+v err=%v, muốn %s/%d", resp, refusal, err, tc.mã, tc.mãHTTP)
			}
		})
	}
}

func TestChuanHoaChienLuocNhuMayChu(t *testing.T) {
	for raw, muốn := range map[string]string{
		"": xoayVòng, "round-robin": xoayVòng, "lạ": xoayVòng,
		"weighted-round-robin": xoayTrọngSố, " WRR ": xoayTrọngSố, "weightedroundrobin": xoayTrọngSố,
		"fill-first": lấpĐầy, "ff": lấpĐầy, "FillFirst": lấpĐầy,
	} {
		if got := chuẩnHoáChiếnLược(raw); got != muốn {
			t.Errorf("chuẩnHoáChiếnLược(%q) = %q, muốn %q", raw, got, muốn)
		}
	}
}

// Đọc routing.strategy từ chính tệp cấu hình, và đọc lại khi tệp đổi.
func TestDocChienLuocTuTepCauHinh(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	ghi := func(nộiDung string, lúc time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(nộiDung), 0o600); err != nil {
			t.Fatalf("ghi tệp: %v", err)
		}
		if err := os.Chtimes(path, lúc, lúc); err != nil {
			t.Fatalf("đặt mốc sửa: %v", err)
		}
	}
	gốc := time.Now().Add(-time.Hour)
	ghi("port: 8317\nrouting:\n  strategy: \"weighted-round-robin\"\n", gốc)
	if got := chiếnLượcTừTệp(path); got != xoayTrọngSố {
		t.Fatalf("đọc = %q, muốn %q", got, xoayTrọngSố)
	}
	ghi("server:\n  port: 8317\nrouting:\n  strategy: fill-first\n", gốc.Add(time.Minute))
	if got := chiếnLượcTừTệp(path); got != lấpĐầy {
		t.Fatalf("tệp đổi mà vẫn đọc giá trị cũ: %q, muốn %q", got, lấpĐầy)
	}
	ghi("port: 8317\n", gốc.Add(2*time.Minute))
	if got := chiếnLượcTừTệp(path); got != xoayVòng {
		t.Fatalf("không khai routing thì = %q, muốn mặc định %q", got, xoayVòng)
	}
	if got := chiếnLượcTừTệp(filepath.Join(t.TempDir(), "khong-co.yaml")); got != xoayVòng {
		t.Fatalf("không có tệp thì = %q, muốn %q", got, xoayVòng)
	}
}
