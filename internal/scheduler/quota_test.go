package scheduler

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Cửa quan trọng nhất của cả nhánh: nhà cung cấp KHÔNG khai con số thì KHÔNG
// được chặn. Đọc một API im lặng thành "còn 0 phần trăm" sẽ chặn sạch mọi
// credential của nhà cung cấp ấy.
func TestKhôngKhaiSốThìKhôngChặn(t *testing.T) {
	db := mởDBTrần(t)
	o := quota.NoReading(quota.DimPercent)
	o.AuthID = "cre-1"
	o.ResetAt = store.Now() + 3_600_000
	if err := quota.Save(db, o, store.Now()); err != nil {
		t.Fatalf("ghi hạn mức: %v", err)
	}
	if !quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 90}) {
		t.Error("nhà cung cấp không khai số mà vẫn bị chặn")
	}
}

func TestChưaCóBểNàoThìKhôngChặn(t *testing.T) {
	db := mởDBTrần(t)
	if !quotaPercentCònChỗ(db, Binding{AccountRef: "chua-do", CapKind: "quota_percent", CapAmount: 50}) {
		t.Error("chưa dò lần nào mà đã chặn — phút đầu sau khi đặt trần luôn trống")
	}
}

func TestTớiTrầnThìChặn(t *testing.T) {
	db := mởDBTrần(t)
	now := store.Now()
	o := quota.FromRemainingPercent(5, quota.DimPercent) // đã dùng 95 phần trăm
	o.AuthID = "cre-1"
	o.Scope = "primary"
	o.ResetAt = now + 3_600_000
	if err := quota.Save(db, o, now); err != nil {
		t.Fatalf("ghi hạn mức: %v", err)
	}
	if quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 90}) {
		t.Error("đã dùng 95 phần trăm mà trần 90 không chặn")
	}
	if !quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 99}) {
		t.Error("đã dùng 95 phần trăm mà trần 99 lại chặn")
	}
}

// Bể đã qua mốc làm mới thì hạn mức đã về đầy. Chặn theo con số của kỳ trước là
// chặn oan trọn một kỳ mới.
func TestQuaMốcLàmMớiThìKhôngChặn(t *testing.T) {
	db := mởDBTrần(t)
	now := store.Now()
	o := quota.FromRemainingPercent(0, quota.DimPercent) // đã cạn hẳn
	o.AuthID = "cre-1"
	o.ResetAt = now - 1000 // mốc đã qua
	if err := quota.Save(db, o, now-60_000); err != nil {
		t.Fatalf("ghi hạn mức: %v", err)
	}
	if !quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 90}) {
		t.Error("bể đã qua mốc làm mới mà vẫn chặn")
	}
}

// Nhiều bể: BẤT KỲ bể còn hạn nào tới trần là chặn. Cửa sổ 5 giờ cạn thì
// credential không phục vụ được ngay bây giờ, dù cửa sổ tuần còn dư.
func TestMộtBểCạnThìChặnDùBểKhácCònDư(t *testing.T) {
	db := mởDBTrần(t)
	now := store.Now()
	for _, c := range []struct {
		scope     string
		remaining float64
	}{
		{"weekly", 80}, // đã dùng 20 phần trăm
		{"5h", 2},      // đã dùng 98 phần trăm
	} {
		o := quota.FromRemainingPercent(c.remaining, quota.DimPercent)
		o.AuthID = "cre-1"
		o.Scope = c.scope
		o.ResetAt = now + 3_600_000
		if err := quota.Save(db, o, now); err != nil {
			t.Fatalf("ghi hạn mức %s: %v", c.scope, err)
		}
	}
	if quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 90}) {
		t.Error("bể 5 giờ đã dùng 98 phần trăm mà không chặn")
	}
}

// Bể HẾT HẠN cạn không được kéo theo bể còn hạn đang dư.
func TestBểHếtHạnKhôngLàmChặnBểCònHạn(t *testing.T) {
	db := mởDBTrần(t)
	now := store.Now()
	cạn := quota.FromRemainingPercent(0, quota.DimPercent)
	cạn.AuthID = "cre-1"
	cạn.Scope = "5h"
	cạn.ResetAt = now - 1000
	if err := quota.Save(db, cạn, now-60_000); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	dư := quota.FromRemainingPercent(70, quota.DimPercent)
	dư.AuthID = "cre-1"
	dư.Scope = "weekly"
	dư.ResetAt = now + 86_400_000
	if err := quota.Save(db, dư, now); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	if !quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 90}) {
		t.Error("bể đã hết hạn kéo theo cả credential dù bể còn hạn đang dư 70 phần trăm")
	}
}

// Trần chưa có con số là trần chưa đặt xong, không phải trần bằng không.
func TestTrầnKhôngCóConSốThìKhôngChặn(t *testing.T) {
	db := mởDBTrần(t)
	now := store.Now()
	o := quota.FromRemainingPercent(0, quota.DimPercent)
	o.AuthID = "cre-1"
	o.ResetAt = now + 3_600_000
	if err := quota.Save(db, o, now); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	if !quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 0}) {
		t.Error("trần bằng 0 mà chặn — đó là trần chưa đặt xong")
	}
}

// Trần tuyệt đối vẫn quy ra phần trăm và vẫn chặn, vì đó là cách mọi nhà cung
// cấp cho số tuyệt đối đi vào cùng một cửa.
func TestTrầnTuyệtĐốiQuyRaPhầnTrămVàChặn(t *testing.T) {
	db := mởDBTrần(t)
	now := store.Now()
	o := quota.FromUsedTotal(48, 50, quota.DimRequest) // 96 phần trăm
	o.AuthID = "cre-1"
	o.Scope = "CREDIT"
	o.ResetAt = now + 3_600_000
	if err := quota.Save(db, o, now); err != nil {
		t.Fatalf("ghi: %v", err)
	}
	if quotaPercentCònChỗ(db, Binding{AccountRef: "cre-1", CapKind: "quota_percent", CapAmount: 95}) {
		t.Error("48 trên 50 là 96 phần trăm mà trần 95 không chặn")
	}
}

func mởDBTrần(t *testing.T) *store.DB {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatalf("mở cơ sở dữ liệu: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}
