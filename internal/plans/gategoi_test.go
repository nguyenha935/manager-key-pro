package plans

import (
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestGanGoiGhiGateVaoGrant canh gate của gói đi vào GRANT chứ không vào hàng
// keys.
//
// Một key mang nhiều gói, nên gieo vào keys là gói sau ghi đè gói trước, và cả
// ý mỗi gói một phạm vi riêng sụp theo. Trước đợt này đường mua thêm không áp
// gì cả: gói mua thêm không mang theo quyền model của chính nó.
func TestGanGoiGhiGateVaoGrant(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key-gate")

	total := int64(1000)
	group, errAttach := Attach(db, AttachInput{
		KeyID: "key-gate", UserID: userID, QuotaMode: ModeLifetime,
		Lines: []Line{
			{Dimension: DimensionToken, TotalAmount: &total},
			{Dimension: DimensionRequest, TotalAmount: &total},
		},
		PkgModels: []string{"claude-opus-5", "gpt-5.6-terra"},
		PkgRPM:    42,
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}

	rows, errQuery := db.SQL().Query(
		`SELECT pkg_models, pkg_rpm FROM key_packages WHERE group_id = ?`, group.ID)
	if errQuery != nil {
		t.Fatalf("đọc gate: %v", errQuery)
	}
	defer func() { _ = rows.Close() }()
	đếm := 0
	for rows.Next() {
		var models string
		var rpm int
		if err := rows.Scan(&models, &rpm); err != nil {
			t.Fatalf("đọc dòng gate: %v", err)
		}
		đếm++
		// MỌI dòng của một grant phải mang CÙNG một gate: hai dòng nói hai con
		// số khác nhau là đúng cái tật mà SetGroupPriority phải tồn tại để
		// chặn cho group_priority.
		if rpm != 42 {
			t.Fatalf("rpm của gói = %d, muốn 42", rpm)
		}
		if got := decodeModels(models); len(got) != 2 || got[0] != "claude-opus-5" {
			t.Fatalf("danh sách model của gói = %v", got)
		}
	}
	if đếm != 2 {
		t.Fatalf("đọc ra %d dòng, muốn 2", đếm)
	}
}

// TestGanGoiKhongKhaiGateThiDeTrong canh chiều ngược: gói không có ý kiến thì
// grant không mang gate, và lớp key xử một mình.
func TestGanGoiKhongKhaiGateThiDeTrong(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key-khong-gate")
	total := int64(10)
	group, errAttach := Attach(db, AttachInput{
		KeyID: "key-khong-gate", UserID: userID, QuotaMode: ModeLifetime,
		Lines: []Line{{Dimension: DimensionToken, TotalAmount: &total}},
	})
	if errAttach != nil {
		t.Fatalf("gắn gói: %v", errAttach)
	}
	var models string
	var rpm int
	if err := db.SQL().QueryRow(
		`SELECT pkg_models, pkg_rpm FROM key_packages WHERE group_id = ?`,
		group.ID).Scan(&models, &rpm); err != nil {
		t.Fatalf("đọc gate: %v", err)
	}
	if rpm != 0 {
		t.Fatalf("rpm = %d, muốn 0", rpm)
	}
	if got := decodeModels(models); len(got) != 0 {
		t.Fatalf("danh sách model = %v, muốn rỗng", got)
	}
}

// TestManHinhGoiHienModelCuaGoi: gate model của gói phải tới được màn hình, ở
// CẢ HAI đường dựng (BuildView cho một key, ReadViews cho danh sách). Trước đợt
// này gate chỉ nằm trong key_packages và người mua không cách nào biết gói của
// mình chặn model nào.
func TestManHinhGoiHienModelCuaGoi(t *testing.T) {
	db := newTestDB(t)
	userID := seedKey(t, db, "key-xem-gate")
	total := int64(1000)
	if _, err := Attach(db, AttachInput{
		KeyID: "key-xem-gate", UserID: userID, QuotaMode: ModeLifetime,
		Lines:     []Line{{Dimension: DimensionToken, TotalAmount: &total}},
		PkgModels: []string{"claude-opus-5", "gpt-5.6-terra"},
	}); err != nil {
		t.Fatalf("gắn gói: %v", err)
	}
	facts := KeyFacts{ID: "key-xem-gate", Status: "active", ExpiresAt: -1}
	now := store.Now()
	một, errBuild := BuildView(db, facts, now)
	if errBuild != nil {
		t.Fatalf("BuildView: %v", errBuild)
	}
	nhiều, errRead := ReadViews(db, []KeyFacts{facts}, now)
	if errRead != nil {
		t.Fatalf("ReadViews: %v", errRead)
	}
	for tên, v := range map[string]View{"BuildView": một, "ReadViews": nhiều["key-xem-gate"]} {
		if len(v.Plans) != 1 || len(v.Plans[0].Models) != 2 || v.Plans[0].Models[1] != "gpt-5.6-terra" {
			t.Errorf("%s: model của gói = %+v", tên, v.Plans)
		}
	}
}
