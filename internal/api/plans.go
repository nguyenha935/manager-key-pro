package api

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// lineInput là một dòng hạn mức gửi lên. TotalAmount là con trỏ vì "không giới
// hạn" và "chặn hẳn" là hai chuyện khác nhau, và cả hai phải đi qua được JSON
// mà không lẫn: null là không giới hạn, 0 là chặn hẳn.
type lineInput struct {
	Dimension   string `json:"dimension"`
	TotalAmount *int64 `json:"total_amount"`
	WindowHours int64  `json:"window_hours"`
	// ScopeModels: dòng chỉ tính cho các model này. Rỗng là mọi model.
	ScopeModels []string `json:"scope_models"`
	// ScopeRefs: dòng chỉ tính khi lượt chạy trên các nguồn này ("<ncc>" hoặc
	// "<ncc>:<mã>"). Rỗng là mọi nguồn.
	ScopeRefs []string `json:"scope_refs"`
}

func keyPlansList(a *App, c *Ctx) (any, error) {
	keyID, errKey := c.Require("key_id")
	if errKey != nil {
		return nil, errKey
	}
	key, errRead := keys.ByID(a.DB, keyID)
	if errRead != nil {
		return nil, errRead
	}
	view, errView := plans.BuildView(a.DB, plans.KeyFacts{
		ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt,
	}, store.Now())
	if errView != nil {
		return nil, errView
	}
	return view, nil
}

func keyPlansAttach(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID string `json:"key_id"`
		attachInput
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id", errBadRequest)
	}
	key, errKey := keys.ByID(a.DB, in.KeyID)
	if errKey != nil {
		return nil, errKey
	}
	// Chủ gói lấy từ CHÍNH key chứ không nhận từ thân yêu cầu: gắn hạn mức của
	// người này lên key của người kia là một lỗi không ai đọc ra được về sau.
	attach, errBuild := a.lờiGắn(in.attachInput, key.ID, key.UserID)
	if errBuild != nil {
		return nil, errBuild
	}
	group, errAttach := plans.Attach(a.DB, attach)
	if errAttach != nil {
		return nil, errAttach
	}
	c.auditDetail = góiGắn(attach.PackageID)
	return map[string]any{"group": group}, nil
}

// lờiGắn dựng lời gắn từ thân yêu cầu của hai đường quản trị: gắn thêm vào key
// có sẵn, và gắn ngay lúc tạo key.
//
// CÓ package_id THÌ GÓI TRONG DANH MỤC LÀ NGUỒN DUY NHẤT. Các dòng, kiểu tổng
// và hạn dùng client gửi kèm bị bỏ qua, và lời gắn dựng bằng plans.FromPackage,
// đúng hàm đường mua của user dùng. Bản trước nhận các dòng trang quản trị tự
// chép trong trình duyệt, và API không có chỗ cho model hay rpm, nên gói admin
// gắn vào mất cả hai. Chỉ thứ tự ưu tiên là admin chọn được.
//
// Không có package_id thì là hạn mức admin tự đặt, và phải có ít nhất một dòng.
func (a *App) lờiGắn(in attachInput, keyID, userID string) (plans.AttachInput, error) {
	if in.PackageID == "" {
		if len(in.ExtraLines) > 0 {
			return plans.AttachInput{}, fmt.Errorf("%w: giới hạn riêng chỉ đi kèm gói có sẵn; gói tự đặt thì khai thẳng vào các dòng", errBadRequest)
		}
		if len(in.Lines) == 0 {
			return plans.AttachInput{}, fmt.Errorf("%w: thiếu gói hoặc dòng hạn mức", errBadRequest)
		}
		if errSrc := a.canhNguồnCònSống(nguồnCủa(in.PkgRefs, in.Lines)); errSrc != nil {
			return plans.AttachInput{}, errSrc
		}
		return canhLờiGắn(in.toAttach(keyID, userID, "management"))
	}
	pkg, errPkg := a.canhGóiGắnĐược(in.PackageID)
	if errPkg != nil {
		return plans.AttachInput{}, errPkg
	}
	windows, errWindows := plans.ListWindows(a.DB, pkg.ID)
	if errWindows != nil {
		return plans.AttachInput{}, errWindows
	}
	if len(windows) == 0 {
		return plans.AttachInput{}, fmt.Errorf("%w: gói %q chưa khai dòng hạn mức nào",
			errBadRequest, pkg.ID)
	}
	out := plans.FromPackage(pkg, windows, keyID, userID, "management",
		in.GroupPriority, store.Now())
	if len(in.ExtraLines) > 0 {
		if errSrc := a.canhNguồnCònSống(nguồnCủa(nil, in.ExtraLines)); errSrc != nil {
			return plans.AttachInput{}, errSrc
		}
		for _, l := range dòngTừ(in.ExtraLines) {
			// Gói hạn mức một lần không có chu kỳ, nên dòng riêng cũng không.
			if out.QuotaMode != plans.ModeRolling && l.WindowHours != 0 {
				return plans.AttachInput{}, fmt.Errorf("%w: gói %q là hạn mức một lần nên giới hạn riêng không có chu kỳ",
					errBadRequest, pkg.ID)
			}
			out.Lines = append(out.Lines, l)
		}
	}
	return canhLờiGắn(out)
}

// canhLờiGắn kiểm lời gắn TRƯỚC khi ghi, để thông số sai ra 400 kèm lý do chứ
// không rơi xuống thành lỗi nội bộ.
func canhLờiGắn(in plans.AttachInput) (plans.AttachInput, error) {
	if errValid := plans.ValidateAttach(in); errValid != nil {
		return plans.AttachInput{}, fmt.Errorf("%w: %v", errBadRequest, errValid)
	}
	return in, nil
}

// dòngTừ đổi các dòng của thân yêu cầu thành dòng hạn mức.
func dòngTừ(in []lineInput) []plans.Line {
	lines := make([]plans.Line, 0, len(in))
	for _, l := range in {
		lines = append(lines, plans.Line{
			Dimension: l.Dimension, TotalAmount: l.TotalAmount, WindowHours: l.WindowHours,
			ScopeModels: l.ScopeModels, ScopeRefs: l.ScopeRefs,
		})
	}
	return lines
}

// keyPlansAddLines thêm giới hạn riêng vào một gói ĐÃ gắn trên key. Xem
// plans.AddLines.
func keyPlansAddLines(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID   string      `json:"key_id"`
		GroupID string      `json:"group_id"`
		Lines   []lineInput `json:"lines"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" || in.GroupID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id hoặc group_id", errBadRequest)
	}
	if len(in.Lines) == 0 {
		return nil, fmt.Errorf("%w: thiếu dòng hạn mức", errBadRequest)
	}
	if errSrc := a.canhNguồnCònSống(nguồnCủa(nil, in.Lines)); errSrc != nil {
		return nil, errSrc
	}
	group, err := plans.AddLines(a.DB, in.KeyID, in.GroupID, dòngTừ(in.Lines), "management")
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", errBadRequest, err)
	}
	c.auditDetail = fmt.Sprintf("thêm %d giới hạn vào gói %s", len(in.Lines), in.GroupID)
	return map[string]any{"group": group}, nil
}

// canhGóiGắnĐược tra mã gói trước khi ghi một dòng hạn mức trỏ vào nó.
//
// Hai người gọi: gắn thêm vào key có sẵn, và gắn ngay lúc tạo key. Một hàm
// chứ không hai bản chép, vì đây là cùng một câu hỏi.
//
// PHẠM VI, nói rõ vì đã đo: mã BỊA bị khoá ngoại của key_packages chặn sẵn từ
// trước, nên phép này là ổ khoá THỨ HAI cho ca ấy và giá trị của nó là một câu
// 400 đọc được thay vì một lỗi khoá ngoại 500. Thứ chỉ nó làm được là ca gói
// CÓ THẬT đang chờ xoá — gắn thêm vào đó là dựng lại đúng thứ vừa được lệnh
// dọn đi, và không khoá ngoại nào biết điều đó.
func (a *App) canhGóiGắnĐược(packageID string) (plans.Package, error) {
	pkg, errPkg := plans.GetPackage(a.DB, packageID)
	if errPkg != nil {
		return plans.Package{}, fmt.Errorf("%w: không tra được gói %q", errBadRequest, packageID)
	}
	if pkg.PurgeAt > 0 {
		return plans.Package{}, fmt.Errorf("%w: gói %q đang chờ xoá nên không gắn thêm được",
			errBadRequest, packageID)
	}
	return pkg, nil
}

// toAttach đổi thân yêu cầu của hạn mức admin TỰ ĐẶT thành đầu vào của
// plans.Attach. Gói trong danh mục không đi qua đây, xem lờiGắn.
func (in attachInput) toAttach(keyID, userID, by string) plans.AttachInput {
	lines := dòngTừ(in.Lines)
	mode := in.QuotaMode
	if mode == "" {
		mode = plans.ModeLifetime
	}
	priority := in.GroupPriority
	if priority == 0 {
		priority = plans.DefaultPriority
	}
	return plans.AttachInput{
		KeyID: keyID, UserID: userID, PkgRefs: in.PkgRefs,
		QuotaMode: mode, GroupPriority: priority, ValidUntil: in.ValidUntil,
		Lines: lines, CreatedBy: by,
	}
}

func keyPlansRemove(a *App, c *Ctx) (any, error) {
	keyID, errKey := c.Require("key_id")
	if errKey != nil {
		return nil, errKey
	}
	groupID, errGroup := c.Require("group_id")
	if errGroup != nil {
		return nil, errGroup
	}
	if errRemove := plans.Remove(a.DB, keyID, groupID); errRemove != nil {
		return nil, errRemove
	}
	c.auditDetail = "bỏ gói " + groupID
	return map[string]any{"key_id": keyID, "group_id": groupID, "removed": true}, nil
}

// keyPlansUpdate gom ba việc admin làm với một dòng hạn mức. Chúng đi chung
// một tuyến vì chúng cùng sửa một dòng, và tách ba tuyến sẽ là ba chỗ phải
// giữ đồng bộ với nhau.
//
// Dời hạn KHÔNG còn ở đây: hạn dùng là của cả gói, xem keyPlansDeadline.
func keyPlansUpdate(a *App, c *Ctx) (any, error) {
	var in struct {
		ID     string `json:"id"`
		Action string `json:"action"`
		Amount int64  `json:"amount"`
		Status string `json:"status"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id dòng hạn mức", errBadRequest)
	}
	var errAction error
	switch in.Action {
	case "replenish":
		errAction = plans.Replenish(a.DB, in.ID, in.Amount, "management")
	case "reset":
		errAction = plans.Reset(a.DB, in.ID, "management")
	case "status":
		if !plans.ValidStatus(in.Status) {
			return nil, fmt.Errorf("%w: trạng thái lạ %q", errBadRequest, in.Status)
		}
		errAction = plans.SetStatus(a.DB, in.ID, in.Status)
	default:
		return nil, fmt.Errorf("%w: action %q không có", errBadRequest, in.Action)
	}
	if errAction != nil {
		return nil, errAction
	}
	line, errRead := plans.ByID(a.DB, in.ID)
	if errRead != nil {
		return nil, errRead
	}
	việc := "đặt phần đã dùng về 0"
	switch in.Action {
	case "replenish":
		việc = nạpSổ(in.Amount, line.Dimension)
	case "status":
		việc = "chuyển sang " + strings.ToLower(plans.LineStatusLabel(line))
	}
	// Mã trong yêu cầu là mã DÒNG, nên sổ phải được chỉ tới key của nó. Mã dòng vẫn nằm
	// trong chi tiết: scripts/verify-prod tìm lần sửa tay gần nhất của từng dòng theo đó.
	c.auditKeyID, c.auditDetail = line.KeyID, việc+" (dòng "+line.ID+")"
	return map[string]any{"line": line}, nil
}

// keyPlansDeadline đặt hạn dùng cho TRỌN một gói trên key, cả gói trọn đời lẫn
// gói đặt lại theo chu kỳ. valid_until <= 0 là bỏ hạn.
func keyPlansDeadline(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID      string `json:"key_id"`
		GroupID    string `json:"group_id"`
		ValidUntil int64  `json:"valid_until"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" || in.GroupID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id hoặc group_id", errBadRequest)
	}
	if errSet := plans.SetPlanDeadline(a.DB, in.KeyID, in.GroupID, in.ValidUntil, "management"); errSet != nil {
		return nil, errSet
	}
	deadline := in.ValidUntil
	if deadline <= 0 {
		deadline = plans.NoDeadline
	}
	c.auditDetail = "đặt hạn gói " + in.GroupID + ": " + hạnSổ(deadline)
	return map[string]any{"key_id": in.KeyID, "group_id": in.GroupID, "valid_until": deadline}, nil
}

func keyPlansPriority(a *App, c *Ctx) (any, error) {
	var in struct {
		KeyID    string `json:"key_id"`
		GroupID  string `json:"group_id"`
		Priority int    `json:"priority"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.KeyID == "" || in.GroupID == "" {
		return nil, fmt.Errorf("%w: thiếu key_id hoặc group_id", errBadRequest)
	}
	if errSet := plans.SetGroupPriority(a.DB, in.KeyID, in.GroupID, in.Priority); errSet != nil {
		return nil, errSet
	}
	c.auditDetail = fmt.Sprintf("gói %s xếp thứ tự %d", in.GroupID, in.Priority)
	return map[string]any{"key_id": in.KeyID, "group_id": in.GroupID, "priority": in.Priority}, nil
}

// ------------------------------------------------------------- danh mục gói

// packageRow là một gói rao bán kèm trọn các dòng hạn mức của nó. Hai thứ luôn
// hiện cùng nhau, và tách chúng thành hai lời gọi là mời chúng lệch nhau.
type packageRow struct {
	plans.Package
	Windows     []plans.Window     `json:"windows"`
	Credentials []plans.Credential `json:"credentials"`
	// GrantsLive và GrantsGrey là thứ màn hình cần để nói ĐÚNG hậu quả của nút
	// xoá: bao nhiêu grant mất ngay, bao nhiêu còn chạy tới khi cạn.
	GrantsLive int `json:"grants_live"`
	GrantsGrey int `json:"grants_grey"`
	// CredUsed là phần đã rút của trần CHUNG cho cả đợt bán, theo từng mã
	// credential. Chỉ có mặt cho dòng phạm vi chung: trần riêng từng người mua
	// không có một con số chung nào để bày, và bày tổng của mọi người mua cạnh
	// một trần riêng là mời đọc sai.
	CredUsed map[string]int64 `json:"cred_used,omitempty"`
	// CredDead là những mã credential gói còn ghim mà danh mục máy chủ không
	// còn thấy.
	//
	// KHÔNG tự hoàn tiền theo con số này, và đó là một quyết định có lý do:
	// "credential biến mất" là một phép đo của MỘT thời điểm, mà danh mục có
	// thể trống tạm khi máy chủ nạp lại cấu hình. Hoàn tiền dựa trên một phép
	// đo có thể sai là mất tiền theo cả hai chiều. Con số này để người vận hành
	// THẤY và tự quyết, và trường hợp xấu nhất vẫn là một dòng hoàn tiền đọc
	// được, do người bấm.
	CredDead []string `json:"cred_dead,omitempty"`
}

// đọcGóiKèmDòng gom ba thứ luôn hiện cùng nhau: thân gói, dòng hạn mức, và tập
// credential. Một hàm cho mọi đường đọc, để danh sách và chi tiết không trả hai
// hình dạng khác nhau.
func đọcGóiKèmDòng(a *App, p plans.Package) (packageRow, error) {
	windows, errWindows := plans.ListWindows(a.DB, p.ID)
	if errWindows != nil {
		return packageRow{}, errWindows
	}
	creds, errCreds := plans.ListCredentials(a.DB, p.ID)
	if errCreds != nil {
		return packageRow{}, errCreds
	}
	sống, xám, errCounts := plans.GrantCounts(a.DB, p.ID)
	if errCounts != nil {
		return packageRow{}, errCounts
	}
	// Phần đã rút của trần chung. Đo từng dòng vì mỗi dòng có đại lượng và cửa
	// sổ riêng, nên không có một câu gộp nào trả đúng cả bộ.
	var đãDùng map[string]int64
	for _, c := range creds {
		if plans.NormalizeScope(c.CapScope) != plans.ScopeShared {
			continue
		}
		dùng, errUsage := plans.CredentialUsage(a.DB, "", c)
		if errUsage != nil {
			return packageRow{}, errUsage
		}
		if đãDùng == nil {
			đãDùng = make(map[string]int64, len(creds))
		}
		đãDùng[c.AccountRef] = dùng
	}
	// Credential gói ghim mà danh mục không còn thấy. Phép canh lúc ghi chỉ
	// chặn gói MỚI; một credential bị gỡ khỏi máy chủ sau khi gói đã bán thì
	// không đường nào nói ra, và mọi lượt gọi của key đã mua sẽ bị lớp gói từ
	// chối mà chỗ bán vẫn mời mua.
	var chết []string
	for _, c := range creds {
		còn, errLive := catalog.ProviderRefLive(a.DB, c.AccountRef)
		if errLive != nil {
			return packageRow{}, fmt.Errorf("tra credential %q trong danh mục: %w",
				c.AccountRef, errLive)
		}
		if !còn {
			chết = append(chết, c.AccountRef)
		}
	}
	return packageRow{Package: p, Windows: windows, Credentials: creds,
		GrantsLive: sống, GrantsGrey: xám, CredUsed: đãDùng, CredDead: chết}, nil
}

func packagesList(a *App, c *Ctx) (any, error) {
	list, errList := plans.ListPackages(a.DB, c.Bool("visible_only"))
	if errList != nil {
		return nil, errList
	}
	rows := make([]packageRow, 0, len(list))
	for _, p := range list {
		row, errRow := đọcGóiKèmDòng(a, p)
		if errRow != nil {
			return nil, errRow
		}
		rows = append(rows, row)
	}
	return map[string]any{"packages": rows}, nil
}

// packageInput là thân của tạo và sửa gói.
type packageInput struct {
	ID            string      `json:"id"`
	Name          string      `json:"name"`
	Description   string      `json:"description"`
	PriceCredit   int64       `json:"price_credit"`
	DurationDays  int64       `json:"duration_days"`
	AllowedModels []string    `json:"allowed_models"`
	RPM           int         `json:"rpm"`
	Visible       bool        `json:"visible"`
	Windows       []lineInput `json:"windows"`
	// AllowedRefs là nguồn được dùng của gói. Rỗng là mọi nguồn.
	AllowedRefs []string `json:"allowed_refs"`

	// Preset của key mà gói mang sẵn.
	LogMode          string   `json:"log_mode"`
	BindingMode      string   `json:"binding_mode"`
	BindingStrategy  string   `json:"binding_strategy"`
	OverflowToWallet bool     `json:"overflow_to_wallet"`
	IPAllowlist      []string `json:"ip_allowlist"`

	// Điều kiện bán. Con trỏ vì null là vô hạn còn 0 là ngừng bán.
	MaxPerUser *int64 `json:"max_per_user"`
	StockTotal *int64 `json:"stock_total"`
	SellUntil  int64  `json:"sell_until"`

	// Tập credential gói cho phép. nil là KHÔNG khai, khác hẳn mảng rỗng là
	// khai không có credential nào — cùng quy ước với Windows ở trên.
	Credentials []credInput `json:"credentials"`
}

// credInput là một credential gói cho phép, kèm trần tay của gói trên nó.
type credInput struct {
	AccountRef     string `json:"account_ref"`
	CapDimension   string `json:"cap_dimension"`
	CapAmount      int64  `json:"cap_amount"`
	CapWindowHours int64  `json:"cap_window_hours"`
	CapScope       string `json:"cap_scope"`
}

func (in packageInput) toCredentials() []plans.Credential {
	out := make([]plans.Credential, 0, len(in.Credentials))
	for _, c := range in.Credentials {
		out = append(out, plans.Credential{
			AccountRef: c.AccountRef, CapDimension: c.CapDimension, CapAmount: c.CapAmount,
			CapWindowHours: c.CapWindowHours, CapScope: c.CapScope,
		})
	}
	return out
}

// canhCredentialCònSống hỏi danh mục credential xem mã gói khai có thật không.
//
// Phép hỏi này nằm ở đây chứ không ở gói plans, vì danh mục credential ở bậc
// cao hơn gói ấy. Và nó phải chạy TRƯỚC khi ghi: một gói ghim credential không
// tồn tại sẽ trả 403 cho mọi lượt gọi của mọi key đã mua, mà không có lỗi nào
// để đọc ở chỗ bán.
func (a *App) canhCredentialCònSống(creds []plans.Credential) error {
	for _, c := range creds {
		có, errKnown := catalog.ProviderRefLive(a.DB, c.AccountRef)
		if errKnown != nil {
			return fmt.Errorf("tra credential %q trong danh mục: %w", c.AccountRef, errKnown)
		}
		if !có {
			return fmt.Errorf("%w: credential %q không có trong danh mục của máy chủ",
				errBadRequest, c.AccountRef)
		}
	}
	return nil
}

func (in packageInput) toPackage() plans.Package {
	return plans.Package{
		ID: in.ID, Name: in.Name, Description: in.Description,
		PriceCredit: in.PriceCredit, DurationDays: in.DurationDays,
		AllowedModels: in.AllowedModels, RPM: in.RPM, Visible: in.Visible,
		LogMode: in.LogMode, BindingMode: in.BindingMode,
		BindingStrategy: in.BindingStrategy, OverflowToWallet: in.OverflowToWallet,
		IPAllowlist: in.IPAllowlist, MaxPerUser: in.MaxPerUser,
		StockTotal: in.StockTotal, SellUntil: in.SellUntil,
		AllowedRefs: in.AllowedRefs,
	}
}

// nguồnCủa gom mọi mục nguồn một thân yêu cầu khai: nguồn được dùng của gói và
// phạm vi nguồn của từng dòng.
func nguồnCủa(allowed []string, lines []lineInput) []string {
	out := append([]string{}, allowed...)
	for _, l := range lines {
		out = append(out, l.ScopeRefs...)
	}
	return out
}

// canhNguồnCònSống hỏi danh mục credential xem mọi mục nguồn có thật không,
// TRƯỚC khi ghi: một gói cấm hay đếm theo một nguồn không tồn tại là một gói
// không phục vụ được gì, mà không có lỗi nào để đọc ở chỗ bán.
func (a *App) canhNguồnCònSống(refs []string) error {
	for _, ref := range refs {
		có, err := catalog.ProviderRefLive(a.DB, ref)
		if err != nil {
			return fmt.Errorf("tra nguồn %q trong danh mục: %w", ref, err)
		}
		if !có {
			return fmt.Errorf("%w: nguồn %q không có trong danh mục credential", errBadRequest, ref)
		}
	}
	return nil
}

func (in packageInput) toWindows() []plans.Window {
	out := make([]plans.Window, 0, len(in.Windows))
	for _, w := range in.Windows {
		out = append(out, plans.Window{
			WindowHours: w.WindowHours, Dimension: w.Dimension, TotalAmount: w.TotalAmount,
			ScopeModels: w.ScopeModels, ScopeRefs: w.ScopeRefs,
		})
	}
	return out
}

func packagesCreate(a *App, c *Ctx) (any, error) {
	var in packageInput
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	windows, creds := in.toWindows(), in.toCredentials()
	if errShape := plans.ValidateOffer(in.toPackage(), windows, creds); errShape != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, errShape)
	}
	if errLive := a.canhCredentialCònSống(creds); errLive != nil {
		return nil, errLive
	}
	if errSrc := a.canhNguồnCònSống(nguồnCủa(in.AllowedRefs, in.Windows)); errSrc != nil {
		return nil, errSrc
	}
	created, errCreate := plans.CreateOffer(a.DB, in.toPackage(), windows, creds)
	if errCreate != nil {
		return nil, errCreate
	}
	c.auditDetail = tênGói(created) + ", giá " + tiềnSổ(float64(created.PriceCredit))
	return readPackage(a, created.ID)
}

func packagesUpdate(a *App, c *Ctx) (any, error) {
	var in packageInput
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id", errBadRequest)
	}
	creds := in.toCredentials()
	if errShape := plans.ValidatePackage(in.toPackage()); errShape != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, errShape)
	}
	if errShape := plans.ValidateCredentials(creds); errShape != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, errShape)
	}
	cũ, errOld := plans.GetPackage(a.DB, in.ID)
	if errOld != nil {
		return nil, errOld
	}
	dòngCũ, errWindows := plans.ListWindows(a.DB, in.ID)
	if errWindows != nil {
		return nil, errWindows
	}
	credCũ, errCreds := plans.ListCredentials(a.DB, in.ID)
	if errCreds != nil {
		return nil, errCreds
	}
	// CHỈ ĐỔI PHẦN TRƯNG BÀY thì sửa tại chỗ (người vận hành chốt 2026-10-05): bắt tạo
	// gói mới chỉ để bật tắt hiển thị là vô lý. Máy chủ tự so để quyết, nên
	// màn hình đoán sai cũng không sinh được gói thừa; câu trả lời nói rõ đã
	// làm cách nào.
	//
	// Đường này KHÔNG hỏi danh mục credential: nó không ghi credential nào, và
	// một credential đã rời máy chủ không được làm kẹt cả nút bật tắt hiển thị.
	windows := in.toWindows()
	if plans.SameOffer(cũ, dòngCũ, credCũ, in.toPackage(), windows, creds) {
		if cũ.RetiredAt > 0 || cũ.PurgeAt > 0 {
			return nil, fmt.Errorf("%w: gói %q đã ngừng bán nên không sửa được", errBadRequest, cũ.Name)
		}
		if errUpdate := plans.UpdateListing(a.DB, in.ID, in.toPackage()); errUpdate != nil {
			return nil, errUpdate
		}
		var đổi sổĐổi
		đổi.gói(cũ, in.toPackage())
		c.auditDetail = tênGói(cũ) + ": " + đổi.String()
		return góiĐãSửa(a, in.ID, false)
	}
	if errShape := plans.ValidateOffer(in.toPackage(), windows, creds); errShape != nil {
		return nil, fmt.Errorf("%w: %v", errBadRequest, errShape)
	}
	if errLive := a.canhCredentialCònSống(creds); errLive != nil {
		return nil, errLive
	}
	if errSrc := a.canhNguồnCònSống(nguồnCủa(in.AllowedRefs, in.Windows)); errSrc != nil {
		return nil, errSrc
	}
	// ĐỔI NỘI DUNG LÀ TẠO GÓI MỚI, và đó là cơ chế người vận hành chốt, không phải một
	// cách cài đặt.
	//
	// Lý do nó đơn giản hoá cả thiết kế: nội dung gói trở thành BẤT BIẾN, nên
	// grant chỉ cần trỏ package_id rồi đọc thẳng nội dung gói, không cần bảng
	// ảnh chụp, và ca "gói đổi sau khi đã bán" không còn tồn tại. Đây chỉ là
	// đường tắt của "xoá gói cũ, tạo gói mới" — cùng một cơ chế thì tránh
	// được bug ngầm.
	//
	// Dòng hạn mức và tập credential KHÔNG còn quy ước "chỉ thay khi có khai":
	// gói mới phải mang trọn nội dung, còn thiếu thì nó là một gói khác thật
	// chứ không phải gói cũ giữ lại phần không nhắc tới.
	mới, errReplace := plans.ReplacePackage(a.DB, in.ID, in.toPackage(), windows, creds)
	if errReplace != nil {
		return nil, errReplace
	}
	đổi := sổĐổi{"thay bằng " + mới.ID}
	đổi.gói(cũ, mới)
	đổi.danhSách("hạn mức", auditText(""), dòngSổ(dòngCũ), dòngSổ(windows))
	đổi.danhSách("credential", "mọi credential của key", credentialSổ(credCũ), credentialSổ(creds))
	c.auditDetail = tênGói(cũ) + ": " + đổi.String()
	return góiĐãSửa(a, mới.ID, true)
}

// góiĐãSửa trả gói sau lần sửa kèm cờ replaced: màn hình báo đúng điều đã
// xảy ra (lưu tại chỗ hay sinh gói mới) thay vì đoán lại.
func góiĐãSửa(a *App, id string, replaced bool) (any, error) {
	out, errRead := readPackage(a, id)
	if errRead != nil {
		return nil, errRead
	}
	out["replaced"] = replaced
	return out, nil
}

// packagesRetire cho một gói NGHỈ BÁN: rời quầy, và xám trên key đang giữ nó.
//
// Tuyến riêng chứ không phải công tắc hiển thị trong form sửa: tắt hiển thị
// chỉ cất gói khỏi trang user và bật lại được, còn nghỉ bán là một chiều và
// làm xám gói trên mọi key đang giữ nó.
func packagesRetire(a *App, c *Ctx) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if errBind := c.Bind(&in); errBind != nil {
		return nil, errBind
	}
	if in.ID == "" {
		return nil, fmt.Errorf("%w: thiếu id", errBadRequest)
	}
	c.auditDetail = góiĐangCó(a, in.ID)
	if errRetire := plans.RetirePackage(a.DB, in.ID, 0); errRetire != nil {
		return nil, errRetire
	}
	return readPackage(a, in.ID)
}

func packagesDelete(a *App, c *Ctx) (any, error) {
	id, errID := c.Require("id")
	if errID != nil {
		return nil, errID
	}
	c.auditDetail = góiĐangCó(a, id)
	if errDelete := plans.MarkPurge(a.DB, id, 0); errDelete != nil {
		return nil, errDelete
	}
	return map[string]any{"deleted": id}, nil
}

// góiĐangCó gọi tên một gói cho sổ, đọc TRƯỚC khi gói biến mất. Không đọc được thì còn
// mã của nó.
func góiĐangCó(a *App, id string) string {
	p, err := plans.GetPackage(a.DB, id)
	if err != nil {
		return id
	}
	return tênGói(p) + ", giá " + tiềnSổ(float64(p.PriceCredit))
}

func readPackage(a *App, id string) (map[string]any, error) {
	p, errGet := plans.GetPackage(a.DB, id)
	if errGet != nil {
		return nil, errGet
	}
	row, errRow := đọcGóiKèmDòng(a, p)
	if errRow != nil {
		return nil, errRow
	}
	return map[string]any{"package": row}, nil
}
