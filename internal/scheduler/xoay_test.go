package scheduler

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// ba ứng viên sắp theo ID, đúng như máy chủ đưa sang.
var baCred = PickRequest{
	Provider: "codex",
	Candidates: []Candidate{
		{ID: "cred-a", Provider: "codex"},
		{ID: "cred-b", Provider: "codex"},
		{ID: "cred-c", Provider: "codex"},
	},
}

func đặtCàiĐặt(t *testing.T, db *store.DB, key, value string) {
	t.Helper()
	if _, err := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value); err != nil {
		t.Fatalf("ghi cài đặt %s: %v", key, err)
	}
}

// ghiBểCạn ghi một bể hạn mức mà nhà cung cấp khai đã dùng hết, còn trong hạn.
func ghiBểCạn(t *testing.T, db *store.DB, authID string) {
	t.Helper()
	now := store.Now()
	o := quota.FromRemainingPercent(0, quota.DimPercent)
	o.AuthID = authID
	o.Scope = "primary"
	o.ResetAt = now + 3_600_000
	if err := quota.Save(db, o, now); err != nil {
		t.Fatalf("ghi bể cạn cho %s: %v", authID, err)
	}
}

// ---------------------------------------------------------------- việc 1

// KEY CHỈ CÓ DANH SÁCH CHO PHÉP THÌ CHỌN GIỐNG MÁY CHỦ TRONG PHẦN CÒN LẠI.
//
// Phép kiểm cũ ở đây đòi cả 100 lượt vào cred-b, "ứng viên đứng đầu thứ tự máy
// chủ". Thứ tự ấy chỉ là thứ tự ID, và phép kiểm đã khoá đúng lỗi dồn mọi lượt
// vào một tài khoản. Nay phần còn lại được xoay như máy chủ xoay.
func TestDanhSáchChoPhépXoayTrongPhầnCònLại(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	// Danh sách cắt cred-a ra, để lại cred-b và cred-c.
	db := openTestDB(t, "key-ds", "hash-ds", []string{"codex:cred-b", "codex:cred-c"})
	counts := pickCounts(t, db, "hash-ds", baCred)
	if counts["cred-a"] != 0 || counts["cred-b"] != 50 || counts["cred-c"] != 50 {
		t.Fatalf("chia lượt = %v, muốn cred-a 0, cred-b và cred-c mỗi cái 50", counts)
	}
}

// Danh sách cho phép mà KHÔNG cắt gì thì trả máy chủ tự chọn, không chen vào.
func TestDanhSáchKhôngCắtGìThìMáyChủTựChọn(t *testing.T) {
	db := openTestDB(t, "key-du", "hash-du", []string{"codex"})
	resp, refusal, errPick := HandlePick(db, baCred, "hash-du")
	if errPick != nil || refusal != nil {
		t.Fatalf("refusal=%v err=%v", refusal, errPick)
	}
	if resp.Handled {
		t.Fatal("danh sách không cắt ai thì phải để máy chủ tự chọn")
	}
}

// Chức năng gán credential VẪN tự xoay được, đó là chỗ duy nhất nó được phép.
func TestGánCredentialVẫnXoayĐược(t *testing.T) {
	db := openTestDB(t, "key-gan", "hash-gan", nil)
	setBindingMode(t, db, "key-gan", "plugin", "round-robin")
	addBinding(t, db, "key-gan", "cred-a", 100, 0, true)
	addBinding(t, db, "key-gan", "cred-b", 100, 1, true)
	counts := pickCounts(t, db, "hash-gan", baCred)
	if counts["cred-a"] != 50 || counts["cred-b"] != 50 {
		t.Fatalf("chia lượt = %v, muốn 50/50: việc 1 không được làm mất phần"+
			" tự xoay của chức năng gán", counts)
	}
}

// ---------------------------------------------------------------- việc 2

// MẶC ĐỊNH TẮT. Không có hàng cài đặt nào thì nút coi như tắt, và một
// credential nhà cung cấp khai đã cạn vẫn đi qua như trước.
func TestNútBỏQuaCạnMặcĐịnhTắt(t *testing.T) {
	db := openTestDB(t, "key-tat", "hash-tat", nil)
	ghiBểCạn(t, db, "cred-a")
	resp, refusal, errPick := HandlePick(db, baCred, "hash-tat")
	if errPick != nil || refusal != nil {
		t.Fatalf("refusal=%v err=%v", refusal, errPick)
	}
	if resp.Handled {
		t.Fatal("nút đang tắt mà plugin vẫn chen vào chọn")
	}
}

// Bật nút thì credential đã cạn bị bỏ qua, và phần còn lại được chọn giống máy
// chủ. Phép kiểm cũ đòi cả 100 lượt vào cred-b, tức khoá đúng lỗi dồn lượt.
func TestBậtNútThìBỏQuaCredentialĐãCạn(t *testing.T) {
	đặtChiếnLược(t, xoayVòng)
	db := openTestDB(t, "key-bat", "hash-bat", nil)
	đặtCàiĐặt(t, db, SettingBỏQuaĐãCạn, "true")
	ghiBểCạn(t, db, "cred-a")
	counts := pickCounts(t, db, "hash-bat", baCred)
	if counts["cred-a"] != 0 || counts["cred-b"] != 50 || counts["cred-c"] != 50 {
		t.Errorf("chia lượt = %v, muốn cred-a 0 (đã cạn), cred-b và cred-c mỗi cái 50", counts)
	}
}

// CẠN CẢ THÌ VẪN THỬ. Nút bật lên để tiết kiệm lượt gọi chắc chắn bị từ chối,
// không phải để cắt lưu lượng: lọc tới rỗng thì giữ nguyên danh sách và trả
// máy chủ tự chọn.
func TestCạnCảThìVẫnThử(t *testing.T) {
	db := openTestDB(t, "key-cancả", "hash-cancả", nil)
	đặtCàiĐặt(t, db, SettingBỏQuaĐãCạn, "true")
	for _, id := range []string{"cred-a", "cred-b", "cred-c"} {
		ghiBểCạn(t, db, id)
	}
	resp, refusal, errPick := HandlePick(db, baCred, "hash-cancả")
	if errPick != nil || refusal != nil {
		t.Fatalf("refusal=%v err=%v", refusal, errPick)
	}
	if resp.Handled {
		t.Fatal("cạn cả mà vẫn cắt: nút này không được biến thành nút cắt lưu lượng")
	}
}

// Bể đã qua mốc làm mới thì hạn mức đã về đầy, bỏ qua theo nó là chặn oan trọn
// một kỳ mới.
func TestBểHếtHạnKhôngLàmBỏQua(t *testing.T) {
	db := openTestDB(t, "key-hethan", "hash-hethan", nil)
	đặtCàiĐặt(t, db, SettingBỏQuaĐãCạn, "true")
	now := store.Now()
	o := quota.FromRemainingPercent(0, quota.DimPercent)
	o.AuthID = "cred-a"
	o.ResetAt = now - 1000
	if err := quota.Save(db, o, now-60_000); err != nil {
		t.Fatalf("ghi hạn mức: %v", err)
	}
	resp, _, errPick := HandlePick(db, baCred, "hash-hethan")
	if errPick != nil {
		t.Fatalf("lỗi: %v", errPick)
	}
	if resp.Handled {
		t.Fatal("bể đã qua mốc làm mới mà vẫn bỏ qua credential")
	}
}

// Nhà cung cấp KHÔNG khai con số thì không bỏ qua. Đọc một API im lặng thành
// "còn 0 phần trăm" là bỏ qua sạch mọi credential của nhà cung cấp ấy.
func TestKhôngKhaiSốThìKhôngBỏQua(t *testing.T) {
	db := openTestDB(t, "key-imlang", "hash-imlang", nil)
	đặtCàiĐặt(t, db, SettingBỏQuaĐãCạn, "true")
	now := store.Now()
	o := quota.NoReading(quota.DimPercent)
	o.AuthID = "cred-a"
	o.ResetAt = now + 3_600_000
	if err := quota.Save(db, o, now); err != nil {
		t.Fatalf("ghi hạn mức: %v", err)
	}
	resp, _, errPick := HandlePick(db, baCred, "hash-imlang")
	if errPick != nil {
		t.Fatalf("lỗi: %v", errPick)
	}
	if resp.Handled {
		t.Fatal("nhà cung cấp không khai số mà vẫn bỏ qua credential")
	}
}

// NÚT NÀY KHÔNG BAO GIỜ ĐƯỢC LÀ NGUYÊN NHÂN CỦA MỘT LẦN 503.
//
// Đường sai đã tránh: lọc credential đã cạn TRƯỚC khi khớp ràng buộc. Key ở
// đây gán ĐÚNG cred-a, và cred-a đã cạn; cắt nó ở tầng ứng viên thì không còn
// ràng buộc nào khớp, và một nút bật lên để tiết kiệm lượt gọi biến thành một
// lần từ chối cho cả key.
func TestNútBỏQuaCạnKhôngGâyRaTừChối(t *testing.T) {
	db := openTestDB(t, "key-503", "hash-503", nil)
	đặtCàiĐặt(t, db, SettingBỏQuaĐãCạn, "true")
	addBinding(t, db, "key-503", "cred-a", 100, 0, true)
	ghiBểCạn(t, db, "cred-a")

	resp, refusal, errPick := HandlePick(db, baCred, "hash-503")
	if errPick != nil {
		t.Fatalf("lỗi: %v", errPick)
	}
	if refusal != nil {
		t.Fatalf("từ chối %+v: nút bỏ qua không được là nguyên nhân của 503", refusal)
	}
	if resp.AuthID != "cred-a" {
		t.Fatalf("chọn %q, muốn cred-a: nó là credential duy nhất được gán, và"+
			" cạn cả thì vẫn thử", resp.AuthID)
	}
}

// Trong các credential ĐÃ GÁN, nút vẫn bỏ qua cái đã cạn khi còn cái khác.
func TestTrongCredentialĐãGánVẫnBỏQuaCáiCạn(t *testing.T) {
	db := openTestDB(t, "key-gan-can", "hash-gan-can", nil)
	đặtCàiĐặt(t, db, SettingBỏQuaĐãCạn, "true")
	setBindingMode(t, db, "key-gan-can", "plugin", "round-robin")
	addBinding(t, db, "key-gan-can", "cred-a", 100, 0, true)
	addBinding(t, db, "key-gan-can", "cred-b", 100, 1, true)
	ghiBểCạn(t, db, "cred-a")
	counts := pickCounts(t, db, "hash-gan-can", baCred)
	if counts["cred-a"] != 0 || counts["cred-b"] != 100 {
		t.Fatalf("chia lượt = %v, muốn cả 100 lượt vào cred-b", counts)
	}
}
