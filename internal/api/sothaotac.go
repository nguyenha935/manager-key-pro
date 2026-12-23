package api

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
)

// CHỮ CỦA SỔ THAO TÁC.
//
// Sổ là nơi duy nhất trả lời "ai đổi giá này, từ bao nhiêu", nên mỗi tuyến ghi ra đúng
// những ô nó vừa đổi, cũ → mới, bằng chữ và đơn vị của màn hình. Không tuyến nào được
// đưa mật khẩu, token hay chuỗi key vào đây: sổ giữ vĩnh viễn.

// sổĐổi gom những ô đã đổi của một lần ghi.
type sổĐổi []string

func (s *sổĐổi) ô(tên, cũ, mới string) {
	if cũ == mới {
		return
	}
	*s = append(*s, tên+" "+cũMới(cũ, mới))
}

// cũMới viết hai giá trị khác nhau của một ô. Chữ dài mà giống nhau quá nửa phần được hiện
// thì bỏ phần đầu chung, để chỗ khác không nằm sau chỗ cắt.
func cũMới(cũ, mới string) string {
	a, b := []rune(cũ), []rune(mới)
	chung := 0
	for chung < min(len(a), len(b)) && a[chung] == b[chung] {
		chung++
	}
	if max(len(a), len(b)) > auditTextMax && chung > auditTextMax/2 {
		cũ, mới = "…"+string(a[chung:]), "…"+string(b[chung:])
	}
	return auditText(cũ) + " → " + auditText(mới)
}

// danhSách so hai danh sách như tập hợp, vì đổi thứ tự không đổi gì. Còn mục chung thì chỉ
// ghi mục thêm và mục bỏ, không còn thì ghi trọn cũ → mới, với rỗng là chữ của danh sách
// không có mục nào. Không cắt: mục bị giấu có thể chính là 0.0.0.0/0.
func (s *sổĐổi) danhSách(tên, rỗng string, cũ, mới []string) {
	cũ, mới = tậpMục(cũ), tậpMục(mới)
	ngoài := func(a, b []string) []string {
		return slices.DeleteFunc(slices.Clone(a), func(mục string) bool { return slices.Contains(b, mục) })
	}
	thêm, bỏ := ngoài(mới, cũ), ngoài(cũ, mới)
	if len(thêm) == 0 && len(bỏ) == 0 {
		return
	}
	if len(thêm) == len(mới) && len(bỏ) == len(cũ) {
		*s = append(*s, tên+" "+cmp.Or(strings.Join(cũ, ", "), rỗng)+" → "+cmp.Or(strings.Join(mới, ", "), rỗng))
		return
	}
	var việc []string
	if len(thêm) > 0 {
		việc = append(việc, "thêm "+strings.Join(thêm, ", "))
	}
	if len(bỏ) > 0 {
		việc = append(việc, "bỏ "+strings.Join(bỏ, ", "))
	}
	*s = append(*s, tên+" "+strings.Join(việc, " và "))
}

// tậpMục xếp thứ tự và bỏ mục trùng. Mục trống vẫn là một mục: cổng coi danh sách có nó là
// có giới hạn.
func tậpMục(danhSách []string) []string {
	out := make([]string, 0, len(danhSách))
	for _, mục := range danhSách {
		out = append(out, cmp.Or(strings.TrimSpace(mục), auditText("")))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func (s sổĐổi) String() string {
	if len(s) == 0 {
		return "không đổi gì"
	}
	return strings.Join(s, "; ")
}

func (s *sổĐổi) giá(cũ, mới priceRow) {
	s.ô("vào", giáSổ(cũ.InputPerMtok), giáSổ(mới.InputPerMtok))
	s.ô("ra", giáSổ(cũ.OutputPerMtok), giáSổ(mới.OutputPerMtok))
	s.ô("suy luận", giáSuyLuận(cũ), giáSuyLuận(mới))
	s.ô("đọc cache", giáSổ(cũ.CacheReadPerMtok), giáSổ(mới.CacheReadPerMtok))
	s.ô("ghi cache", giáSổ(cũ.CacheWritePerMtok), giáSổ(mới.CacheWritePerMtok))
	s.ô("mỗi lượt", giáSổ(cũ.PerCallCredit), giáSổ(mới.PerCallCredit))
	hold := func(p priceRow) string {
		if p.HoldMultiplier == nil {
			return ""
		}
		return sốSổ(*p.HoldMultiplier)
	}
	s.ô("hệ số hold", hold(cũ), hold(mới))
}

// giáSuyLuận rỗng khi giá suy luận đi theo giá ra, tức cách mọi giá lưu từ màn hình.
func giáSuyLuận(p priceRow) string {
	if giáSổ(p.ReasoningPerMtok) == giáSổ(p.OutputPerMtok) {
		return ""
	}
	return giáSổ(p.ReasoningPerMtok)
}

// gói so mọi trường người vận hành đặt được của gói. Dòng hạn mức và credential nằm ở bảng
// khác, xem dòngSổ và credentialSổ.
func (s *sổĐổi) gói(cũ, mới plans.Package) {
	s.ô("tên", cũ.Name, mới.Name)
	s.ô("mô tả", cũ.Description, mới.Description)
	s.ô("giá", tiềnSổ(float64(cũ.PriceCredit)), tiềnSổ(float64(mới.PriceCredit)))
	ngày := func(p plans.Package) string {
		if p.DurationDays <= 0 {
			return "không hạn"
		}
		return sốSổ(float64(p.DurationDays)) + " ngày"
	}
	s.ô("thời hạn", ngày(cũ), ngày(mới))
	s.ô("rate limit", rpmSổ(cũ.RPM), rpmSổ(mới.RPM))
	s.ô("hiện trên trang user", cóKhông(cũ.Visible), cóKhông(mới.Visible))
	s.ô("số lượt mua mỗi user", trầnSổ(cũ.MaxPerUser), trầnSổ(mới.MaxPerUser))
	s.ô("số suất bán", trầnSổ(cũ.StockTotal), trầnSổ(mới.StockTotal))
	s.ô("bán tới", hạnSổ(cũ.SellUntil), hạnSổ(mới.SellUntil))
	s.danhSách("model cho phép", "mọi model", cũ.AllowedModels, mới.AllowedModels)
	// Nguồn được lưu sau khi bỏ mục trống, nên so đúng dạng được lưu.
	s.danhSách("nguồn được dùng", "mọi nguồn", plans.NormalizeScopeModels(cũ.AllowedRefs), plans.NormalizeScopeModels(mới.AllowedRefs))
	s.danhSách("IP cho phép", "mọi IP", cũ.IPAllowlist, mới.IPAllowlist)
	đặtSẵn := func(từ string) string { return chữSổ(cmp.Or(từ, "mặc định của hệ")) }
	s.ô("chế độ log", đặtSẵn(cũ.LogMode), đặtSẵn(mới.LogMode))
	s.ô("cách gán credential", đặtSẵn(cũ.BindingMode), đặtSẵn(mới.BindingMode))
	s.ô("chiến lược chọn", đặtSẵn(cũ.BindingStrategy), đặtSẵn(mới.BindingStrategy))
	s.ô("hết gói thì trừ ví", cóKhông(cũ.OverflowToWallet), cóKhông(mới.OverflowToWallet))
}

func (s *sổĐổi) key(cũ, mới keys.Key) {
	s.ô("tên", cũ.Name, mới.Name)
	s.ô("chủ", cũ.UserID, mới.UserID)
	s.ô("hạn key", hạnSổ(cũ.ExpiresAt), hạnSổ(mới.ExpiresAt))
	s.ô("hết gói thì trừ ví", cóKhông(cũ.OverflowToWallet), cóKhông(mới.OverflowToWallet))
	s.danhSách("model cho phép", "mọi model", cũ.AllowedModels, mới.AllowedModels)
	s.danhSách("nhà cung cấp cho phép", "mọi nhà cung cấp", cũ.AllowedProviders, mới.AllowedProviders)
	s.danhSách("IP cho phép", "mọi IP", cũ.IPAllowlist, mới.IPAllowlist)
	s.ô("rate limit", rpmSổ(cũ.RPM), rpmSổ(mới.RPM))
	s.ô("chế độ log", logSổ(cũ.LogMode), logSổ(mới.LogMode))
	s.ô("cách chọn credential", cũ.BindingMode+" "+cũ.BindingStrategy, mới.BindingMode+" "+mới.BindingStrategy)
}

// sốSổ viết số như màn hình: chấm ngăn hàng nghìn, phẩy ngăn phần lẻ.
func sốSổ(v float64) string {
	nguyên, lẻ, cóLẻ := strings.Cut(strconv.FormatFloat(math.Abs(v), 'f', -1, 64), ".")
	for i := len(nguyên) - 3; i > 0; i -= 3 {
		nguyên = nguyên[:i] + "." + nguyên[i:]
	}
	if cóLẻ {
		nguyên += "," + lẻ
	}
	if v < 0 {
		return "-" + nguyên
	}
	return nguyên
}

// tiềnSổ viết một số micro-credit thành đô.
func tiềnSổ(micro float64) string {
	if micro < 0 {
		return "-" + tiềnSổ(-micro)
	}
	return "$" + sốSổ(micro/1e6)
}

// giáSổ giữ ô chưa đặt là rỗng: chưa đặt là theo nguồn, còn $0 là cố ý miễn phí.
func giáSổ(v *float64) string {
	if v == nil {
		return ""
	}
	return tiềnSổ(*v)
}

// lượngSổ viết một lượng hạn mức theo đơn vị của nó.
func lượngSổ(n int64, dimension string) string {
	if dimension == plans.DimensionCredit {
		return tiềnSổ(float64(n))
	}
	return sốSổ(float64(n)) + " " + dimension
}

// dòngSổ viết các dòng hạn mức của gói, mỗi dòng một mục.
func dòngSổ(windows []plans.Window) []string {
	out := make([]string, 0, len(windows))
	for _, w := range windows {
		dòng := "không giới hạn " + w.Dimension
		if w.TotalAmount != nil {
			dòng = lượngSổ(*w.TotalAmount, w.Dimension)
		}
		if w.WindowHours > 0 {
			dòng += " mỗi " + sốSổ(float64(w.WindowHours)) + " giờ"
		}
		var phạmVi []string
		if models := plans.NormalizeScopeModels(w.ScopeModels); len(models) > 0 {
			phạmVi = append(phạmVi, "chỉ "+strings.Join(models, ", "))
		}
		if refs := plans.NormalizeScopeModels(w.ScopeRefs); len(refs) > 0 {
			phạmVi = append(phạmVi, "nguồn "+strings.Join(refs, ", "))
		}
		if len(phạmVi) > 0 {
			dòng += " (" + strings.Join(phạmVi, " · ") + ")"
		}
		out = append(out, dòng)
	}
	return out
}

// credentialSổ viết tập credential của gói, mỗi credential kèm trần một mục.
func credentialSổ(creds []plans.Credential) []string {
	out := make([]string, 0, len(creds))
	for _, c := range creds {
		chuKỳ, đếm := "trọn đời", "riêng từng người mua"
		if c.CapWindowHours > 0 {
			chuKỳ = "mỗi " + sốSổ(float64(c.CapWindowHours)) + " giờ"
		}
		if plans.NormalizeScope(c.CapScope) == plans.ScopeShared {
			đếm = "chung cả đợt bán"
		}
		out = append(out, fmt.Sprintf("%s (trần %s %s, %s)", strings.TrimSpace(c.AccountRef),
			lượngSổ(c.CapAmount, c.CapDimension), chuKỳ, đếm))
	}
	return out
}

// nạpSổ gọi tên một lần dịch ví hay hạn mức theo dấu của nó.
func nạpSổ(n int64, dimension string) string {
	if n < 0 {
		return "trừ " + lượngSổ(-n, dimension)
	}
	return "nạp " + lượngSổ(n, dimension)
}

func trầnSổ(v *int64) string {
	if v == nil {
		return "không giới hạn"
	}
	return sốSổ(float64(*v))
}

func rpmSổ(rpm int) string {
	if rpm <= 0 {
		return "không giới hạn"
	}
	return sốSổ(float64(rpm))
}

// hạnSổ viết một mốc thời gian kèm múi giờ: sổ là chữ cố định, không đổi theo người xem.
func hạnSổ(ms int64) string {
	if ms <= 0 {
		return "không hạn"
	}
	return time.UnixMilli(ms).Format("02/01/2006 15:04 MST")
}

func cóKhông(v bool) string {
	if v {
		return "có"
	}
	return "không"
}

func logSổ(mode string) string {
	if mode == "" {
		return "theo toàn cục"
	}
	return chữSổ(mode)
}

func tênGói(p plans.Package) string { return auditText(p.Name) + " (" + p.ID + ")" }

// góiGắn gọi tên thứ được gắn vào key: gói trong danh mục, hay hạn mức gõ tay.
func góiGắn(packageID string) string {
	if packageID == "" {
		return "hạn mức tự đặt"
	}
	return "gói " + packageID
}

// trạngTháiKey gọi trạng thái của key bằng đúng nhãn trang Key hiện, xem plans.KeyState.
func trạngTháiKey(status string) string {
	switch status {
	case keys.StatusActive:
		status = plans.StateActive
	case keys.StatusDisabled:
		status = plans.StateSuspended
	case keys.StatusBanned:
		status = plans.StateRevoked
	case keys.StatusExpired:
		status = plans.StateExpired
	}
	return strings.ToLower(status)
}

// trạngTháiUser gọi trạng thái của người dùng bằng đúng nhãn trang User hiện. Bảng riêng
// với key: cùng "disabled" mà key là tạm ngưng, còn người dùng là đã lưu trữ.
func trạngTháiUser(status string) string {
	switch status {
	case account.StatusActive:
		return "hoạt động"
	case account.StatusPending:
		return "chờ duyệt"
	case account.StatusBanned:
		return "bị chặn"
	case account.StatusDisabled:
		return "đã lưu trữ"
	}
	return status
}

// chữSổ đổi một từ máy sang chữ màn hình dùng. Từ chưa có ở đây hiện nguyên văn.
func chữSổ(từ string) string {
	switch từ {
	case logModeNormal:
		return "bình thường"
	case logModeFull:
		return "đầy đủ"
	case logModeErrorOnly:
		return "chỉ khi lỗi"
	case "auto":
		return "tự động"
	case "manual":
		return "đặt tay"
	case "cpa":
		return "để CPA chọn"
	case "plugin":
		return "plugin chọn"
	case "priority":
		return "theo ưu tiên"
	case "round-robin":
		return "chia lượt"
	case "percent":
		return "% theo tầng"
	case "fixed":
		return "cố định mỗi lượt mời"
	case "off":
		return "cổng nội bộ"
	case "quick":
		return "Cloudflare Quick Tunnel"
	case "named":
		return "tên miền tuỳ chỉnh"
	case "prepaid":
		return "trả trước"
	case "postpaid":
		return "trả sau"
	case "user":
		return "người dùng"
	case "admin":
		return "quản trị"
	case "provider":
		return "nhà cung cấp"
	case "upstream":
		return "credential"
	}
	return từ
}

// hàngĐọc là phần đọc chung của kho dữ liệu và của một giao dịch.
type hàngĐọc interface {
	QueryRow(query string, args ...any) *sql.Row
}

// đọcCũ đọc các ô sắp bị ghi đè. Chưa có hàng nào thì các ô giữ giá trị rỗng.
func đọcCũ(db hàngĐọc, truyVấn string, args []any, vào ...any) error {
	if err := db.QueryRow(truyVấn, args...).Scan(vào...); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("đọc giá trị cũ: %w", err)
	}
	return nil
}
