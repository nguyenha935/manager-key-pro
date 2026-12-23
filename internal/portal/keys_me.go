package portal

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// keyRow là một key trên màn hình người dùng.
//
// Chuỗi key KHÔNG bao giờ có mặt ở đây, kể cả dạng mã hoá: chỉ tuyến lộ lại
// key trả nguyên văn, và nó trả đúng một chuỗi cho đúng một lần hỏi.
type keyRow struct {
	keys.Key
	Masked string `json:"masked"`
	// AllowedProviders CHE trường cùng tên của keys.Key: trường nông hơn thắng,
	// và để rỗng thì omitempty bỏ hẳn nó khỏi thân trả lời. Danh sách thô chứa
	// mã credential (tên tệp OAuth, có email bên thứ ba); màn hình đọc bản đã
	// tóm trong thẻ thông tin.
	AllowedProviders []string `json:"allowed_providers,omitempty"`
}

func (s *Server) meKeys(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	// PHÂN TRANG THEO CON TRỎ, kể cả ở nhánh của một người.
	//
	// Trước bản này tuyến này đọc MỌI key của người dùng trong một câu, không
	// trần: một người giữ nhiều key thì trang chủ tải hết rồi dựng hết. Con trỏ
	// đi theo giá trị nên một key mới sinh ra giữa hai lần bấm không làm bỏ hàng.
	list, tiếp, errList := keys.Page(s.db, keys.PageOpt{
		UserID: who.User.ID,
		Limit:  limitOf(r, 50, 200),
		Cursor: keys.Cursor{
			CreatedAt: mốcOf(r, "cursor_at"),
			ID:        strings.TrimSpace(r.URL.Query().Get("cursor_id")),
		},
	})
	if errList != nil {
		fail(w, errList)
		return
	}
	now := store.Now()
	type item struct {
		keyRow
		State     string `json:"state"`
		StateTone string `json:"state_tone"`
		PlanCount int    `json:"plan_count"`
		// Thẻ key ở trang chủ hiện gói đang phục vụ và hạn mức còn lại, nên
		// danh sách mang luôn các gói đã tính sẵn ở ReadViews.
		ServingPlan string           `json:"serving_plan,omitempty"`
		Plans       []plans.PlanView `json:"plans"`
		Info        thôngTinKey      `json:"info"`
	}
	// Đường CHỈ ĐỌC cho cả danh sách. Vòng BuildView cũ mở hai giao dịch ghi
	// mỗi key, trên một trang mà người dùng chỉ xem; lý do đầy đủ ở
	// plans.ReadViews.
	facts := make([]plans.KeyFacts, 0, len(list))
	for _, k := range list {
		facts = append(facts, plans.KeyFacts{
			ID: k.ID, Status: k.Status, ExpiresAt: k.ExpiresAt,
		})
	}
	views, errViews := plans.ReadViews(s.db, facts, now)
	if errViews != nil {
		fail(w, errViews)
		return
	}
	ids := make([]string, 0, len(list))
	for _, k := range list {
		ids = append(ids, k.ID)
	}
	gắn, errGắn := soCredentialGắn(s.db, ids)
	if errGắn != nil {
		fail(w, errGắn)
		return
	}
	out := make([]item, 0, len(list))
	for _, k := range list {
		view := views[k.ID]
		gói := cheNguồn(view.Plans)
		if gói == nil {
			gói = []plans.PlanView{}
		}
		out = append(out, item{
			keyRow:      keyRow{Key: k, Masked: k.Masked()},
			State:       view.State,
			StateTone:   view.StateTone,
			PlanCount:   len(view.Plans),
			ServingPlan: view.ServingPlan,
			Plans:       gói,
			Info:        dựngThôngTinKey(k, gắn[k.ID], true),
		})
	}
	kq := map[string]any{"keys": out}
	if !tiếp.Empty() {
		kq["next_cursor"] = tiếp
	}
	writeJSON(w, http.StatusOK, kq)
}

func (s *Server) meKeyDetail(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	key, errKey := s.ownedKey(who.User.ID, r.URL.Query().Get("id"))
	if errKey != nil {
		fail(w, errKey)
		return
	}
	view, errView := plans.BuildView(s.db, plans.KeyFacts{
		ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt,
	}, store.Now())
	if errView != nil {
		fail(w, errView)
		return
	}
	gắn, errGắn := soCredentialGắn(s.db, []string{key.ID})
	if errGắn != nil {
		fail(w, errGắn)
		return
	}
	cheNguồn(view.Plans)
	writeJSON(w, http.StatusOK, map[string]any{
		"key":  keyRow{Key: key, Masked: key.Masked()},
		"view": view,
		"info": dựngThôngTinKey(key, gắn[key.ID], true),
		// Rỗng là mua thêm gói vào key này được. Trang đọc nó để không mời bấm
		// một nút chắc chắn bị từ chối, như block_reason của quầy.
		"buy_block": lýDoKhôngMuaThêm(key, store.Now()),
	})
}

// meKeyUpdate sửa những gì CHỦ key được sửa.
//
// Danh sách cố ý ngắn. Hạn dùng, trần số lượt mỗi phút, danh sách model và nhà
// cung cấp là điều khoản người vận hành bán ra; để chủ key tự ghi chúng là để
// khách tự nâng hợp đồng của mình. Ba trường ở đây không đụng tới điều đó: tên
// gọi là nhãn, danh sách IP là tự siết chặt, và tràn sang ví là tiêu tiền của
// chính mình.
func (s *Server) meKeyUpdate(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		ID               string   `json:"id"`
		Name             string   `json:"name"`
		IPAllowlist      []string `json:"ip_allowlist"`
		OverflowToWallet bool     `json:"overflow_to_wallet"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	key, errKey := s.ownedKey(who.User.ID, in.ID)
	if errKey != nil {
		fail(w, errKey)
		return
	}
	// Mọi trường khác chép NGUYÊN từ hàng đang có: keys.Update ghi đè cả hàng,
	// nên bỏ trống một trường ở đây là xoá nó khỏi key.
	if errUpdate := keys.Update(s.db, key.ID, keys.CreateInput{
		ID:               key.ID,
		UserID:           key.UserID,
		Name:             strings.TrimSpace(in.Name),
		ExpiresAt:        key.ExpiresAt,
		OverflowToWallet: in.OverflowToWallet,
		AllowedModels:    key.AllowedModels,
		AllowedProviders: key.AllowedProviders,
		IPAllowlist:      in.IPAllowlist,
		RPM:              key.RPM,
		LogMode:          key.LogMode,
		// HAI TRƯỜNG NÀY TỪNG BỊ BỎ TRỐNG, và normalizeBinding biến chuỗi rỗng
		// thành cpa/priority - nên người dùng đổi tên key là cách chọn
		// credential của key ấy đổi theo, luồng đổ vào credential đầu danh sách
		// thay vì xoay vòng. Comment ở đầu khối nói "chép NGUYÊN" nên lỗi vô
		// hình với người đọc mã.
		BindingMode:     key.BindingMode,
		BindingStrategy: key.BindingStrategy,
	}); errUpdate != nil {
		fail(w, errUpdate)
		return
	}
	updated, errRead := keys.ByID(s.db, key.ID)
	if errRead != nil {
		fail(w, errRead)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key": keyRow{Key: updated, Masked: updated.Masked()},
	})
}

// meKeyReveal trả lại chuỗi key nguyên văn cho CHỦ của nó.
//
// Đây là tuyến DUY NHẤT trả chuỗi nguyên văn, và nó chỉ trả sau khi đã tra chủ
// sở hữu. Mỗi lần lộ đều để lại một dòng kiểm toán, vì "ai đã đọc lại key này"
// là câu hỏi luôn được hỏi sau một vụ rò rỉ.
func (s *Server) meKeyReveal(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if len(s.secret) == 0 {
		writeErr(w, http.StatusServiceUnavailable,
			"cổng người dùng chưa có khoá giải mã nên không lộ lại key được")
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	key, errKey := s.ownedKey(who.User.ID, in.ID)
	if errKey != nil {
		fail(w, errKey)
		return
	}
	plaintext, errReveal := keys.Reveal(s.db, s.secret, key.ID)
	if errReveal != nil {
		fail(w, errReveal)
		return
	}
	s.audit(who.User.ID, key.ID, "portal.key.reveal", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"id": key.ID, "plaintext": plaintext})
}

// meKeyRegenerate đổi chuỗi key của CHÍNH chủ nó.
//
// Chủ key phải làm được việc này mà không chờ người vận hành: chuỗi lộ thì mỗi
// phút chờ là một phút người khác gọi được bằng key của họ. Chuỗi cũ mất hiệu
// lực ngay khi câu UPDATE xong.
//
// Không đổi trạng thái key, không đụng gói hạn mức, không đụng lịch sử - chỉ
// đổi chuỗi. Ghi sổ thao tác kèm địa chỉ, cùng lý do như đường lộ lại key.
func (s *Server) meKeyRegenerate(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	if len(s.secret) == 0 {
		writeErr(w, http.StatusServiceUnavailable,
			"cổng người dùng chưa có khoá mã hoá nên không tạo chuỗi mới được")
		return
	}
	var in struct {
		ID string `json:"id"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	key, errKey := s.ownedKey(who.User.ID, in.ID)
	if errKey != nil {
		fail(w, errKey)
		return
	}
	sau, plaintext, errRegen := keys.Regenerate(s.db, s.secret, key.ID)
	if errRegen != nil {
		fail(w, errRegen)
		return
	}
	s.audit(who.User.ID, key.ID, "portal.key.regenerate", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"id": sau.ID, "plaintext": plaintext, "masked": sau.Masked()})
}

// ------------------------------------------------------------ gói của key

func (s *Server) mePackagePriority(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		KeyID    string `json:"key_id"`
		GroupID  string `json:"group_id"`
		Priority int    `json:"priority"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	if _, errKey := s.ownedKey(who.User.ID, in.KeyID); errKey != nil {
		fail(w, errKey)
		return
	}
	if errSet := plans.SetGroupPriority(s.db, in.KeyID, in.GroupID, in.Priority); errSet != nil {
		fail(w, errSet)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"key_id": in.KeyID, "group_id": in.GroupID})
}

func (s *Server) mePackageRemove(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		KeyID   string `json:"key_id"`
		GroupID string `json:"group_id"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	if _, errKey := s.ownedKey(who.User.ID, in.KeyID); errKey != nil {
		fail(w, errKey)
		return
	}
	if errRemove := plans.Remove(s.db, in.KeyID, in.GroupID); errRemove != nil {
		fail(w, errRemove)
		return
	}
	s.audit(who.User.ID, in.KeyID, "portal.key.package.remove", s.clientIP(r))
	writeJSON(w, http.StatusOK, map[string]any{"removed": true})
}

// --------------------------------------------------------------- quầy bán

func (s *Server) mePackages(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	// Chỉ gói đang bày: gói đã ẩn là gói người vận hành gỡ khỏi quầy, và người
	// đã mua nó vẫn dùng tiếp được.
	list, errList := plans.ListPackages(s.db, true)
	if errList != nil {
		fail(w, errList)
		return
	}
	out := make([]packageView, 0, len(list))
	for _, p := range list {
		windows, errWindows := plans.ListWindows(s.db, p.ID)
		if errWindows != nil {
			fail(w, errWindows)
			return
		}
		creds, errCreds := plans.ListCredentials(s.db, p.ID)
		if errCreds != nil {
			fail(w, errCreds)
			return
		}
		view := packageViewOf(p, windows, creds)
		if errSell := plans.CanSell(s.db, p, who.User.ID, store.Now()); errSell == nil {
			view.CanBuy = true
		} else if errors.Is(errSell, plans.ErrNotForSale) {
			view.BlockReason = errSell.Error()
		} else {
			fail(w, errSell)
			return
		}
		out = append(out, view)
	}
	writeJSON(w, http.StatusOK, map[string]any{"packages": out})
}

// packageView là một gói trên quầy, dưới đúng tên trường mà trang đọc.
//
// Kiểu riêng chứ không nhúng thẳng plans.Package: gói đó không khai thẻ JSON
// nào, nên nhúng thẳng sẽ cho ra tên trường viết hoa kiểu Go và trang lặng lẽ
// hiện ô trống ở mọi chỗ.
type packageView struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	PriceCredit  int64        `json:"price_credit"`
	DurationDays int64        `json:"duration_days"`
	RPM          int          `json:"rpm"`
	Windows      []windowView `json:"windows"`
	Credentials  []credView   `json:"credentials"`
	// CanBuy và BlockReason để quầy không mời bấm một nút chắc chắn bị từ
	// chối. Tính cho ĐÚNG người đang xem, vì "hết lượt" là chuyện của từng
	// người chứ không của gói.
	CanBuy      bool   `json:"can_buy"`
	BlockReason string `json:"block_reason,omitempty"`
}

// credView là lời khai cho NGƯỜI MUA về phần credential của một gói, gom theo
// nhà cung cấp, và nó cố ý KHÔNG mang mã credential.
//
// Vì sao phải cắt, chứ không chỉ là gọn hơn: mã của credential dạng OAuth là
// tên tệp đăng nhập, và tên tệp đó chứa địa chỉ email của tài khoản
// ("codex-…-a@gmail.com-free.json"). Quầy bán là trang của người mua, nên trả
// mã sang là trả email của tài khoản bên thứ ba cho người ngoài. Người mua cần
// biết gói mở tới nhà cung cấp nào và trần bao nhiêu; họ không cần biết là tài
// khoản nào, và không được biết.
type credView struct {
	Provider string        `json:"provider"`
	Whole    bool          `json:"whole_provider"`
	Count    int           `json:"count"`
	Caps     []credCapView `json:"caps"`
}

// credCapView là một trần của gói trên credential, dưới tên trường mà trang
// đọc. Gửi số thô kèm nhãn, đúng khuôn windowView, để trang định dạng bằng
// cùng bộ hàm chứ không có phép định dạng thứ hai.
type credCapView struct {
	Dimension   string `json:"dimension"`
	UnitLabel   string `json:"unit_label"`
	CapAmount   int64  `json:"cap_amount"`
	WindowHours int64  `json:"window_hours"`
	PeriodLabel string `json:"period_label"`
	// Shared nói trần này đếm CHUNG với mọi người mua khác của cùng gói.
	//
	// Phải nói ra: một trần 100 triệu token của riêng mình và một trần 100
	// triệu chia với người khác là hai món hàng khác nhau, và con số trên màn
	// hình giống nhau tới từng chữ số.
	Shared bool `json:"shared"`
}

// windowView là một dòng hạn mức của gói đang bày bán.
type windowView struct {
	Dimension   string `json:"dimension"`
	UnitLabel   string `json:"unit_label"`
	TotalAmount *int64 `json:"total_amount"`
	WindowHours int64  `json:"window_hours"`
	PeriodLabel string `json:"period_label"`
	// ScopeModels: dòng chỉ tính cho các model này. Rỗng là mọi model.
	ScopeModels []string `json:"scope_models"`
	// ScopeRefs: dòng chỉ tính khi lượt chạy trên các nguồn này, ĐÃ CẮT MÃ
	// credential (xem nguồnChoNgườiMua).
	ScopeRefs []string `json:"scope_refs"`
}

// nguồnChoNgườiMua đổi danh sách mục nguồn thành nhãn cho NGƯỜI MUA: chỉ tên
// nhà cung cấp, kèm "một tài khoản" khi mục là một credential cụ thể.
//
// KHÔNG BAO GIỜ trả mã credential ra quầy: mã của credential OAuth là tên tệp
// đăng nhập và chứa email của tài khoản bên thứ ba.
func nguồnChoNgườiMua(refs []string) []string {
	out := make([]string, 0, len(refs))
	for _, ref := range refs {
		nhàCC, mã := plans.SplitRef(ref)
		if nhàCC == "" {
			continue
		}
		if mã != "" {
			nhàCC += " (một tài khoản)"
		}
		out = append(out, nhàCC)
	}
	return out
}

// cheNguồn thay phạm vi nguồn của mọi dòng gói bằng nhãn cho người dùng, xem
// nguồnChoNgườiMua. Mọi tuyến trả PlanView ra trang người dùng phải đi qua đây.
func cheNguồn(gói []plans.PlanView) []plans.PlanView {
	for i := range gói {
		for j := range gói[i].Lines {
			gói[i].Lines[j].ScopeRefs = nguồnChoNgườiMua(gói[i].Lines[j].ScopeRefs)
		}
	}
	return gói
}

// credViewsOf gom tập credential của gói theo nhà cung cấp.
//
// Trần trùng nhau bị gộp: một gói ghim năm credential cùng một trần thì người
// mua đọc "5 credential" và MỘT dòng trần, chứ không phải năm dòng giống nhau.
// Trần khác nhau thì hiện đủ, vì lúc đó chúng là những lời hứa khác nhau.
func credViewsOf(creds []plans.Credential) []credView {
	theo := map[string]*credView{}
	đãCó := map[string]bool{}
	thứTự := make([]string, 0, len(creds))
	for _, c := range creds {
		nhàCC, mã := plans.SplitRef(c.AccountRef)
		v, có := theo[nhàCC]
		if !có {
			v = &credView{Provider: nhàCC}
			theo[nhàCC] = v
			thứTự = append(thứTự, nhàCC)
		}
		if mã == "" {
			v.Whole = true
		} else {
			v.Count++
		}
		// PHẠM VI NẰM TRONG KHOÁ GỘP. Thiếu nó thì một dòng trần riêng và một
		// dòng trần chung có cùng đại lượng, cùng con số, cùng cửa sổ sẽ gộp
		// thành MỘT dòng, và người mua đọc lời hứa của dòng bị bỏ.
		khoá := fmt.Sprintf("%s|%s|%d|%d|%s", nhàCC, c.CapDimension, c.CapAmount,
			c.CapWindowHours, plans.NormalizeScope(c.CapScope))
		if đãCó[khoá] {
			continue
		}
		đãCó[khoá] = true
		v.Caps = append(v.Caps, credCapView{
			Dimension:   c.CapDimension,
			UnitLabel:   plans.UnitLabel(c.CapDimension),
			CapAmount:   c.CapAmount,
			WindowHours: c.CapWindowHours,
			PeriodLabel: plans.PeriodLabel(c.CapWindowHours),
			Shared:      plans.NormalizeScope(c.CapScope) == plans.ScopeShared,
		})
	}
	sort.Strings(thứTự)
	out := make([]credView, 0, len(thứTự))
	for _, nhàCC := range thứTự {
		out = append(out, *theo[nhàCC])
	}
	return out
}

func packageViewOf(p plans.Package, windows []plans.Window, creds []plans.Credential) packageView {
	lines := make([]windowView, 0, len(windows))
	for _, window := range windows {
		lines = append(lines, windowView{
			Dimension:   window.Dimension,
			UnitLabel:   plans.UnitLabel(window.Dimension),
			TotalAmount: window.TotalAmount,
			WindowHours: window.WindowHours,
			PeriodLabel: plans.PeriodLabel(window.WindowHours),
			ScopeModels: window.ScopeModels,
			ScopeRefs:   nguồnChoNgườiMua(window.ScopeRefs),
		})
	}
	return packageView{
		ID: p.ID, Name: p.Name, Description: p.Description,
		PriceCredit: p.PriceCredit, DurationDays: p.DurationDays, RPM: p.RPM,
		Credentials: credViewsOf(creds),
		Windows:     lines,
	}
}

func (s *Server) meOrders(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	rows, errQuery := s.db.SQL().Query(`
		SELECT o.id, o.package_id,
		       CASE WHEN o.package_name <> '' THEN o.package_name ELSE COALESCE(p.name, '') END,
		       COALESCE(o.key_id, ''),
		       o.kind, o.price_credit, o.status, o.created_at
		  FROM orders o
		  LEFT JOIN packages p ON p.id = o.package_id
		 WHERE o.user_id = ?
		 ORDER BY o.created_at DESC
		 LIMIT ?`, who.User.ID, limitOf(r, 100, 500))
	if errQuery != nil {
		fail(w, fmt.Errorf("đọc đơn hàng: %w", errQuery))
		return
	}
	defer func() { _ = rows.Close() }()

	// PackageID là con trỏ: gói bị xoá thì đơn vẫn còn, chỉ mất liên kết (ON
	// DELETE SET NULL). PackageName là tên chụp lúc mua, nên nó còn đó cả khi
	// gói đã đổi tên hay đã bị xoá.
	type row struct {
		ID          string  `json:"id"`
		PackageID   *string `json:"package_id"`
		PackageName string  `json:"package_name"`
		KeyID       string  `json:"key_id"`
		Kind        string  `json:"kind"`
		PriceCredit int64   `json:"price_credit"`
		Status      string  `json:"status"`
		CreatedAt   int64   `json:"created_at"`
	}
	out := make([]row, 0, 32)
	for rows.Next() {
		var item row
		if errScan := rows.Scan(&item.ID, &item.PackageID, &item.PackageName, &item.KeyID,
			&item.Kind, &item.PriceCredit, &item.Status, &item.CreatedAt); errScan != nil {
			fail(w, fmt.Errorf("đọc hàng đơn hàng: %w", errScan))
			return
		}
		out = append(out, item)
	}
	if errRows := rows.Err(); errRows != nil {
		fail(w, fmt.Errorf("duyệt đơn hàng: %w", errRows))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"orders": out})
}

// Hai kiểu đơn hàng. Chúng khác nhau ở đúng một chỗ: đơn mới sinh thêm một
// key, đơn thêm gói gắn vào key đã có.
const (
	orderNewKey = "new_key"
	orderTopup  = "topup"
)

// lýDoKhôngMuaThêm nói vì sao mua thêm gói vào một key là vô ích, rỗng khi mua
// được.
//
// Hỏi đúng phép canh mà đường xác thực dùng: gói không mở lại được một key đã
// hết hạn hay bị khoá, nên bán vào đó là thu tiền cho một key vẫn bị từ chối.
func lýDoKhôngMuaThêm(k keys.Key, now int64) string {
	v := policy.CheckKeyStatus(policy.Key{ID: k.ID, Status: k.Status, ExpiresAt: k.ExpiresAt}, now)
	switch {
	case v.Allowed:
		return ""
	case v.Code == outcome.CodeKeyExpired:
		return "Key này đã hết hạn, nên mua thêm gói vào cũng không gọi được. Nhờ người vận hành gia hạn key trước rồi mua."
	default:
		return "Key này đang bị khoá, nên mua thêm gói vào cũng không gọi được. Nhờ người vận hành mở lại key trước rồi mua."
	}
}

// meBuy mua một gói bằng tiền trong ví.
//
// Hàm này chỉ KIỂM, và kiểm xong hết trước khi có đồng nào đi: mọi phép ghi nằm
// trong một giao dịch duy nhất, xem ghiLượtMua.
func (s *Server) meBuy(w http.ResponseWriter, r *http.Request) {
	who, ok := s.requireUser(w, r)
	if !ok {
		return
	}
	var in struct {
		PackageID string `json:"package_id"`
		Kind      string `json:"kind"`
		KeyID     string `json:"key_id"`
		Name      string `json:"name"`
	}
	if errRead := readJSON(r, &in); errRead != nil {
		writeErr(w, http.StatusBadRequest, "thân yêu cầu không đọc được")
		return
	}
	if in.Kind == "" {
		in.Kind = orderNewKey
	}
	if in.Kind != orderNewKey && in.Kind != orderTopup {
		writeErr(w, http.StatusBadRequest, "kiểu đơn hàng không hợp lệ")
		return
	}

	pkg, errPkg := plans.GetPackage(s.db, strings.TrimSpace(in.PackageID))
	if errPkg != nil {
		fail(w, errPkg)
		return
	}
	// ĐIỀU KIỆN BÁN, hỏi cho ĐÚNG người này: rời quầy, hết giờ bán, hết suất,
	// hết lượt của chính họ. Một câu từ chối nói rõ lý do, vì "gói không còn
	// bán" cho cả bốn ca là buộc người mua đi hỏi người vận hành.
	if errSell := plans.CanSell(s.db, pkg, who.User.ID, store.Now()); errSell != nil {
		fail(w, errSell)
		return
	}
	windows, errWindows := plans.ListWindows(s.db, pkg.ID)
	if errWindows != nil {
		fail(w, errWindows)
		return
	}
	if len(windows) == 0 {
		writeErr(w, http.StatusConflict, "gói chưa khai dòng hạn mức nào")
		return
	}

	mua := lượtMua{userID: who.User.ID, orderID: newID("ord"), kiểu: in.Kind,
		pkg: pkg, windows: windows, tênKey: keyNameOf(in.Name, pkg.Name)}
	if in.Kind == orderNewKey && len(s.secret) == 0 {
		writeErr(w, http.StatusServiceUnavailable,
			"cổng người dùng chưa có khoá mã hoá nên chưa sinh key mới được")
		return
	}
	if in.Kind == orderTopup {
		found, errKey := s.ownedKey(who.User.ID, in.KeyID)
		if errKey != nil {
			fail(w, errKey)
			return
		}
		if lýDo := lýDoKhôngMuaThêm(found, store.Now()); lýDo != "" {
			writeErr(w, http.StatusConflict, lýDo)
			return
		}
		mua.key = found
	}
	key, plaintext, errMua := s.ghiLượtMua(mua)
	if errMua != nil {
		fail(w, errMua)
		return
	}
	// HẾT ĐIỀU KIỆN BÁN THÌ GÓI TỰ RỜI QUẦY. Lỗi ở đây không được làm hỏng
	// lượt mua đã xong: người mua đã trả tiền và đã có gói.
	if nghỉ, errRetire := plans.RetireIfSoldOut(s.db, pkg.ID, store.Now()); errRetire != nil {
		log.Printf("[mkp] không kiểm được điều kiện bán của gói %s sau lượt mua: %v",
			pkg.ID, errRetire)
	} else if nghỉ {
		log.Printf("[mkp] gói %s đã hết điều kiện bán, tự rời quầy", pkg.ID)
	}
	s.audit(who.User.ID, key.ID, "portal.order.paid", s.clientIP(r))

	// KHÔNG trả nhóm hạn mức vừa gắn: phạm vi nguồn trong đó là mã credential,
	// xem nguồnChoNgườiMua.
	body := map[string]any{
		"order_id": mua.orderID,
		"key":      keyRow{Key: key, Masked: key.Masked()},
	}
	if plaintext != "" {
		// Chuỗi nguyên văn đi ra ĐÚNG MỘT LẦN, ngay tại đây.
		body["plaintext"] = plaintext
	}
	writeJSON(w, http.StatusOK, body)
}

// lượtMua là một lượt mua đã qua mọi phép kiểm, chỉ còn chờ ghi.
type lượtMua struct {
	userID, orderID, kiểu string
	pkg                   plans.Package
	windows               []plans.Window
	// key là key nhận gói. Rỗng khi mua key mới, và khi đó key sinh ra mang tênKey.
	key    keys.Key
	tênKey string
}

// ghiLượtMua trừ ví, sinh key (khi mua key mới), ghi đơn và gắn gói trong MỘT
// giao dịch: hoặc khách mất tiền và có gói, hoặc không gì đổi cả.
//
// Bản trước trừ ví ở một giao dịch, giao hàng ở giao dịch khác rồi hoàn tiền khi
// giao hỏng. Một lần kẹt cơ sở dữ liệu làm hỏng cả bước giao lẫn bước hoàn, hay
// một lần dừng ở giữa, là khách mất tiền mà chỉ còn một dòng log để biết.
//
// Trả key đã nhận gói, và chuỗi nguyên văn khi key ấy vừa sinh.
func (s *Server) ghiLượtMua(m lượtMua) (keys.Key, string, error) {
	key, plaintext := m.key, ""
	if m.kiểu == orderNewKey {
		key.ID = newKeyID()
	}
	errTx := s.db.Tx(func(tx *sql.Tx) error {
		if errSell := plans.CheckSaleLimitsTx(tx, m.pkg, m.userID); errSell != nil {
			return errSell
		}
		// Gói giá 0 không sinh dòng sổ cái nào: một dòng delta 0 chỉ làm sổ dài
		// ra mà không nói gì, còn đơn hàng thì vẫn được ghi.
		if m.pkg.PriceCredit > 0 {
			if _, errAdjust := account.AdjustBalance(tx, m.userID, -m.pkg.PriceCredit,
				account.ReasonPurchase, m.orderID, "portal", key.ID); errAdjust != nil {
				return errAdjust
			}
		}
		if m.kiểu == orderNewKey {
			// GÓI GIEO TRỌN BỘ PRESET VÀO KEY MỚI, không chỉ model và rpm.
			//
			// Mục tiêu người vận hành chốt: user không tạo được key, nên gói là nơi đặt sẵn
			// mọi quyền hạn mà admin vốn cài tay cho từng key. Bản trước chỉ chép
			// hai trường, nên một gói khai chế độ log hay cách gán credential thì
			// key sinh ra vẫn mang mặc định của hệ.
			created, secret, errCreate := keys.CreateTx(tx, s.secret, keys.CreateInput{
				ID:               key.ID,
				UserID:           m.userID,
				Name:             m.tênKey,
				ExpiresAt:        keys.NeverExpires,
				AllowedModels:    m.pkg.AllowedModels,
				RPM:              m.pkg.RPM,
				LogMode:          m.pkg.LogMode,
				BindingMode:      m.pkg.BindingMode,
				BindingStrategy:  m.pkg.BindingStrategy,
				OverflowToWallet: m.pkg.OverflowToWallet,
				IPAllowlist:      m.pkg.IPAllowlist,
			})
			if errCreate != nil {
				return fmt.Errorf("sinh key cho đơn hàng: %w", errCreate)
			}
			key, plaintext = created, secret
		}
		// Tên gói chụp NGAY lúc mua: gói có thể đổi tên hay bị xoá về sau, và
		// đơn phải còn nói được khách đã mua gói nào.
		if _, errExec := tx.Exec(`
			INSERT INTO orders (id, user_id, package_id, package_name, key_id, kind, price_credit, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'paid', ?)`,
			m.orderID, m.userID, m.pkg.ID, m.pkg.Name, key.ID, m.kiểu, m.pkg.PriceCredit, store.Now()); errExec != nil {
			return fmt.Errorf("ghi đơn hàng: %w", errExec)
		}
		if _, errAttach := plans.AttachTx(tx, plans.FromPackage(m.pkg, m.windows, key.ID, m.userID,
			"portal", plans.DefaultPriority, store.Now())); errAttach != nil {
			return fmt.Errorf("gắn gói vào key: %w", errAttach)
		}
		return nil
	})
	if errTx != nil {
		return keys.Key{}, "", errTx
	}
	return key, plaintext, nil
}

// keyNameOf đặt tên cho key mới: tên người dùng gõ, hoặc tên gói.
func keyNameOf(given, packageName string) string {
	if name := strings.TrimSpace(given); name != "" {
		return name
	}
	return packageName
}

// newKeyID sinh mã key. Cùng hình dạng với mã gói api sinh, vì hai đường cùng
// ghi vào một bảng và hai hình dạng mã cho cùng một bảng chỉ lộ ra khi đã có
// dữ liệu thật.
func newKeyID() string {
	return "k_" + randomHex(10)
}

func newID(prefix string) string {
	return prefix + "_" + randomHex(8)
}

// randomHex trả n byte ngẫu nhiên dạng hệ mười sáu.
//
// crypto/rand không hỏng trên một hệ đang chạy được; nếu nó hỏng thì tiếp tục
// với một mã đoán được là tệ hơn dừng hẳn.
func randomHex(n int) string {
	raw := make([]byte, n)
	if _, errRand := rand.Read(raw); errRand != nil {
		panic(fmt.Sprintf("sinh mã ngẫu nhiên: %v", errRand))
	}
	return hex.EncodeToString(raw)
}
