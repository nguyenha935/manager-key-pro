package store

import "testing"

// TestValidateUsernameBlocksMarkupBreakers khoá đúng lỗ đã có thật.
//
// esc() của trang admin chỉ đổi & < > " — KHÔNG đổi dấu nháy đơn. Trang thì nhét
// username vào thuộc tính onclick="rechargeUser('u_x','<tên>')", nên một tên có
// dấu ' làm vỡ cú pháp JS của cả hàng nút: nút không chạy và không có lỗi nào hiện
// ra. Trước hàm này username không bị kiểm một ký tự nào.
func TestValidateUsernameBlocksMarkupBreakers(t *testing.T) {
	bad := []string{
		"", "   ",
		"O'Brien",    // dấu nháy đơn: vỡ onclick
		`say "hi"`,   // nháy kép: vỡ thuộc tính
		"a<b",        // mở thẻ
		"a>b",        // đóng thẻ
		`back\slash`, // vỡ chuỗi JS
		"tick`name",  // template literal
		"dòng\nmới",  // ký tự điều khiển
		"tab\there",
	}
	for _, name := range bad {
		if errName := ValidateUsername(name); errName == nil {
			t.Errorf("nhận username phá cú pháp: %q", name)
		}
	}

	// Danh sách CẤM, không phải danh sách cho phép: tên tiếng Việt có dấu, có
	// khoảng trắng, có emoji đều đang dùng thật và không được gãy vì một lần siết.
	good := []string{
		"alice", "nguyen_ha", "Nguyễn Hà", "user.name+tag@example.com",
		"khách hàng số 1", "team 🚀", "a", "user-2026",
	}
	for _, name := range good {
		if errName := ValidateUsername(name); errName != nil {
			t.Errorf("từ chối username hợp lệ %q: %v", name, errName)
		}
	}

	// Trần 64 ký tự đếm theo RUNE, không theo byte: 40 chữ có dấu là 40 ký tự với
	// người dùng nhưng khoảng 80 byte, và đếm theo byte sẽ từ chối oan.
	fortyVi := ""
	for i := 0; i < 40; i++ {
		fortyVi += "ữ"
	}
	if errName := ValidateUsername(fortyVi); errName != nil {
		t.Errorf("đếm theo byte thay vì rune: %v", errName)
	}
	long := ""
	for i := 0; i < 65; i++ {
		long += "a"
	}
	if errName := ValidateUsername(long); errName == nil {
		t.Error("nhận username dài quá 64 ký tự")
	}
}

// TestCreateRejectsMarkupBreakingUsername đo đúng cái chốt, không đo hàm rời.
//
// Kiểm ở tầng HTTP là chưa đủ vì có hai đường tạo user (management API và portal
// signup). Test này gọi thẳng Create để nếu ai bỏ lời gọi trong Create thì đỏ ở
// đây, chứ không đỏ ở một chỗ nào xa hơn — hoặc không đỏ ở đâu cả.
func TestCreateRejectsMarkupBreakingUsername(t *testing.T) {
	db := udTestDB(t)
	if _, err := db.Users().Create("O'Brien", "hash", "", "user"); err == nil {
		t.Fatal("Create nhận username có dấu nháy đơn: tên đó làm vỡ cú pháp onclick của cả hàng nút")
	}
	if _, err := db.Users().Create("", "hash", "", "user"); err == nil {
		t.Fatal("Create nhận username rỗng")
	}
	u, err := db.Users().Create("Nguyễn Hà", "hash", "", "user")
	if err != nil {
		t.Fatalf("Create từ chối tên tiếng Việt hợp lệ: %v", err)
	}
	if u.Username != "Nguyễn Hà" {
		t.Fatalf("username = %q, muốn %q", u.Username, "Nguyễn Hà")
	}
}
