package plans

// FromPackage dịch một gói trong danh mục thành lời gắn vào key.
//
// MỘT hàm cho mọi đường gắn gói: user mua ở trang người dùng, admin gắn thêm
// vào key, và admin tạo key kèm gói. Bản trước mỗi đường tự dựng lời gắn:
// trang quản trị chép các dòng ngay trong trình duyệt và API không có trường
// nào cho model hay rpm, nên gói admin gắn vào mất cả hai trong khi cùng gói
// ấy user mua thì đủ. Cùng một gói phải ra cùng một grant, bất kể ai gắn.
//
// Kiểu tổng suy ra từ chính các dòng: chỉ khi MỌI dòng có chu kỳ thì gói mới
// là gói làm mới theo chu kỳ. Một dòng không chu kỳ nằm trong gói rolling sẽ
// không bao giờ làm mới được.
//
// Hạn dùng áp cho CẢ HAI kiểu tổng, tính từ now. priority <= 0 lấy mặc định.
func FromPackage(pkg Package, windows []Window, keyID, userID, by string, priority int, now int64) AttachInput {
	mode := ModeRolling
	lines := make([]Line, 0, len(windows))
	for _, window := range windows {
		if window.WindowHours <= 0 {
			mode = ModeLifetime
		}
		lines = append(lines, Line{
			Dimension:   window.Dimension,
			TotalAmount: window.TotalAmount,
			WindowHours: window.WindowHours,
			ScopeModels: window.ScopeModels,
			ScopeRefs:   window.ScopeRefs,
		})
	}
	validUntil := NoDeadline
	if pkg.DurationDays > 0 {
		validUntil = now + pkg.DurationDays*24*60*60*1000
	}
	if priority <= 0 {
		priority = DefaultPriority
	}
	return AttachInput{
		KeyID:     keyID,
		UserID:    userID,
		PackageID: pkg.ID,
		QuotaMode: mode,
		// Gate của gói đi vào GRANT, không vào hàng keys: một key mang nhiều
		// gói, gieo vào keys là gói sau ghi đè gói trước.
		PkgModels:     pkg.AllowedModels,
		PkgRPM:        pkg.RPM,
		PkgRefs:       pkg.AllowedRefs,
		GroupPriority: priority,
		ValidUntil:    validUntil,
		Lines:         lines,
		CreatedBy:     by,
	}
}
