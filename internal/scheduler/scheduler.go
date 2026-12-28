// Package scheduler chọn credential cho một request đã mang key của plugin.
//
// Máy chủ gọi hook chọn credential với danh sách ứng viên của nó; gói này cắt
// danh sách đó xuống phần key được phép dùng, rồi chia lượt giữa những ứng
// viên còn lại. Request KHÔNG mang key của plugin không bao giờ bị đụng tới:
// hook trả Handled=false và máy chủ tự chọn như khi không có plugin.
//
// BA LỐI RA, KHÔNG PHẢI HAI. Đây là điểm quan trọng nhất của gói:
//
//	PickResponse{Handled: false}   máy chủ tự chọn
//	PickResponse{AuthID, Handled}  gói này chọn
//	*Refusal                       gói này TỪ CHỐI, request phải dừng
//
// Lối thứ ba BẮT BUỘC là một lỗi có mã trạng thái HTTP, không được là một
// PickResponse rỗng. Máy chủ chuẩn hoá câu trả lời của hook: Handled=true mà
// không có AuthID bị coi là "thiếu credential" rồi ĐỔI THÀNH chưa xử lý, nên
// máy chủ chạy bộ chọn của chính nó và request vẫn đi qua đúng cái nhà cung
// cấp vừa bị chặn. Cổng chặn im lặng thành vô hiệu. Trả lỗi thì máy chủ dừng
// request và trả mã cho client.
package scheduler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Candidate là một credential máy chủ đưa ra để chọn.
//
// Attributes là các trường định tuyến máy chủ gửi kèm, đã bỏ trường nhạy cảm.
// Bộ chọn đọc "weight" trong đó, xem trọngSốCủa.
type Candidate struct {
	ID         string            `json:"ID"`
	Provider   string            `json:"Provider"`
	Priority   int               `json:"Priority"`
	Status     string            `json:"Status"`
	Attributes map[string]string `json:"Attributes,omitempty"`
}

// PickRequest là lượt chọn máy chủ gửi sang.
//
// Provider RỖNG là chế độ trộn: máy chủ gộp nhiều nhà cung cấp vào một lượt và
// nhà cung cấp thật nằm ở TỪNG ứng viên. Hai đường đi khác nhau trong
// HandlePick là vì thế.
type PickRequest struct {
	Provider   string      `json:"Provider"`
	Providers  []string    `json:"Providers"`
	Model      string      `json:"Model"`
	Stream     bool        `json:"Stream"`
	Candidates []Candidate `json:"Candidates"`

	// PackageScope là phạm vi credential của gói đang trả tiền cho lượt này,
	// lấy từ vé phạm vi ĐÃ XÁC MINH mà cổng nhận ký. Rỗng nghĩa không cắt gì.
	//
	// THẺ `json:"-"` LÀ MỘT PHÉP CHẶN, KHÔNG PHẢI MỘT LỰA CHỌN TRÌNH BÀY. Thân
	// hook này do máy chủ dựng từ dữ liệu có thể chứa thứ client gửi lên; một
	// trường giải mã được từ JSON là một trường client ghi được. Đóng cửa ở
	// đây thì đường DUY NHẤT vào được phạm vi gói là qua chữ ký HMAC của vé,
	// và điều đó đúng theo cấu trúc chứ không nhờ một phép kiểm.
	PackageScope []string `json:"-"`

	// MustPick là lượt combo do chính plugin chạy: phải tự chọn để biết credential nào phục
	// vụ, vì CPA không báo lại cho plugin ở lượt ấy. Cùng lý do với PackageScope, nó không đọc
	// được từ JSON.
	MustPick bool `json:"-"`
}

// PickResponse là câu trả lời gửi lại máy chủ.
type PickResponse struct {
	AuthID  string `json:"AuthID,omitempty"`
	Handled bool   `json:"Handled"`
}

// Refusal là một lần từ chối. Nó là error để đi nguyên vẹn lên đường trả lỗi
// của máy chủ; HTTPStatus là mã máy chủ gửi cho client.
type Refusal struct {
	Code       outcome.Code
	HTTPStatus int
	Message    string
}

func (r *Refusal) Error() string {
	return fmt.Sprintf("%s: %s", r.Code, r.Message)
}

func refuse(code outcome.Code, status int, message string) *Refusal {
	return &Refusal{Code: code, HTTPStatus: status, Message: message}
}

// notHandled là câu trả lời "máy chủ tự lo".
func notHandled() (PickResponse, *Refusal, error) { return PickResponse{}, nil, nil }

// Binding là một hàng key_account_bindings.
//
// Trần (Cap*) là PHẦN của credential mà key này được dùng. Ba kiểu:
//
//   - none: không trần.
//   - manual: một con số theo đại lượng trong cửa sổ giờ, MKP tự đếm phần key
//     này đã tiêu qua credential này.
//   - quota_percent: phần trăm hạn mức mà NHÀ CUNG CẤP công bố, đọc từ bảng
//     credential_quota. Nó gồm cả phần tiêu qua đường khác, và nó chỉ có với
//     nhà cung cấp có đường dò hoặc có tiêu đề hạn mức. Xem quotaPercentCònChỗ.
type Binding struct {
	ID             int64  `json:"id"`
	AccountRef     string `json:"account_ref"`
	SharePercent   int64  `json:"share_percent"`
	Priority       int64  `json:"priority"`
	Enabled        bool   `json:"enabled"`
	CapKind        string `json:"cap_kind"`
	CapDimension   string `json:"cap_dimension"`
	CapAmount      int64  `json:"cap_amount"`
	CapWindowHours int64  `json:"cap_window_hours"`
}

// keyRow là phần của hàng keys mà việc chọn credential cần.
type keyRow struct {
	ID               string
	AllowedProviders []string
	BindingMode      string
	BindingStrategy  string
}

// HandlePick giải key từ băm, áp danh sách nhà cung cấp cho phép rồi tới ràng
// buộc credential, và trả về một trong ba lối ra ở đầu tệp.
//
// THỨ TỰ CÓ CHỦ Ý: danh sách nhà cung cấp chạy TRƯỚC ràng buộc credential.
// Danh sách trả lời "key này được đi qua nhà cung cấp nào", ràng buộc trả lời
// "trong số được phép thì dùng credential nào". Lọc ngược lại thì một ràng
// buộc trỏ vào nhà cung cấp bị cấm vẫn chạy, vì phép lọc sau không còn ai hỏi
// nhà cung cấp nữa.
func HandlePick(db *store.DB, req PickRequest, keyHash string) (PickResponse, *Refusal, error) {
	if db == nil || strings.TrimSpace(keyHash) == "" {
		return notHandled()
	}
	key, found, errKey := loadKey(db, keyHash)
	if errKey != nil {
		return PickResponse{}, nil, errKey
	}
	if !found {
		// Không phải lưu lượng của plugin. Không đụng tới.
		return notHandled()
	}

	// Danh sách nhà cung cấp được thi hành Ở ĐÂY, không phải ở cổng nhận
	// request: lúc nhận request chưa có nhà cung cấp nào để xét, vì máy chủ
	// chọn credential sau đó. Đây là điểm đầu tiên nhà cung cấp thật sự đã
	// biết.
	candidates := req.Candidates
	narrowed := false

	// LỚP GÓI, CẮT TRƯỚC LỚP KEY. Thứ tự này là toàn bộ nghĩa của "gói là lớp
	// trên của key": tập ứng viên bị thu về phạm vi gói, rồi nguyên bộ máy của
	// tầng key chạy TRONG phần còn lại. Đảo lại thì gói nới được quyền mà key
	// đã chặn, và đó là điều không bao giờ được xảy ra.
	if len(req.PackageScope) > 0 {
		trongPhạmVi := cắtTheoPhạmVi(candidates, req.PackageScope)
		if len(trongPhạmVi) == 0 {
			// Cổng nhận đã chọn gói và đã giữ hạn mức, nhưng máy chủ không đưa
			// ra ứng viên nào của gói ấy. Hạn mức được hoàn qua đường
			// KindReleased đã có; mã riêng để chỗ hở này đếm được.
			return PickResponse{}, refuse(outcome.CodePackageScopeEmpty, 503,
				"gói đang trả tiền cho lượt này không còn credential nào máy chủ đưa ra"), nil
		}
		if len(trongPhạmVi) != len(candidates) {
			narrowed = true
		}
		candidates = trongPhạmVi
	}

	if len(key.AllowedProviders) > 0 {
		var errNarrow *Refusal
		var cắtThêm bool
		candidates, cắtThêm, errNarrow = narrowByProviders(db, key, req.Provider, candidates)
		if errNarrow != nil {
			return PickResponse{}, errNarrow, nil
		}
		narrowed = narrowed || cắtThêm
	}

	// TRẦN TRÊN NGUỒN: sức chứa của chính credential hoặc cả nhà cung cấp, tính
	// chung cho MỌI key. Áp cho mọi lượt, kể cả lượt trả bằng ví, nên nó nằm ở
	// đây chứ không ở cổng gói. Lỗi đọc thì không cắt: cắt sai là chặn một lượt
	// khách đã trả tiền, còn không cắt chỉ là chưa thi hành một trần.
	if chạm, errCap := plans.CappedSources(db, store.Now()); errCap != nil {
		log.Printf("[mkp] đọc trần trên nguồn: %v", errCap)
	} else if len(chạm) > 0 {
		còn := make([]Candidate, 0, len(candidates))
		for _, cand := range candidates {
			if !plans.RefMatches(chạm, cand.Provider, cand.ID) {
				còn = append(còn, cand)
			}
		}
		if len(còn) == 0 {
			return PickResponse{}, refuse(outcome.CodeSourceCapReached, 503,
				"mọi credential dùng được cho lượt này đều đã chạm trần trên nguồn"), nil
		}
		if len(còn) != len(candidates) {
			candidates, narrowed = còn, true
		}
	}

	bỏCạn := bỏQuaĐãCạnBật(db)

	bindings, errList := ListBindings(db, key.ID)
	if errList != nil {
		// Đọc ràng buộc lỗi mà danh sách nhà cung cấp ĐÃ cắt bớt ứng viên thì
		// KHÔNG được trả lại cho máy chủ: máy chủ không biết danh sách ấy và sẽ
		// chọn lại trong cả tập gốc, tức đi qua đúng thứ vừa bị cấm. Chọn trong
		// phần đã lọc là lối an toàn duy nhất còn lại.
		if narrowed {
			resp, từChối := chọnTrongTậpĐãCắt(key.ID, req.Model, candidates)
			return resp, từChối, nil
		}
		return PickResponse{}, nil, errList
	}

	eligible := matchBindings(candidates, bindings, req.Provider)
	if hasEnabled(bindings) {
		eligible = dropExhausted(db, key.ID, eligible)
		if len(eligible) == 0 {
			// Gán credential là một QUYẾT ĐỊNH, không phải gợi ý. Bản trước rơi
			// về chia lượt trên toàn bộ credential của máy chủ, trong khi trang
			// quản trị viết "gán rồi thì request của key chỉ đi qua các
			// credential ở đây". Không cái nào dùng được thì dừng, chứ không
			// lặng lẽ đi qua tài khoản khác.
			return PickResponse{}, refuse(outcome.CodeBindingUnavailable, 503,
				"không credential nào được gán cho key này đang dùng được"), nil
		}
		// Nút bỏ qua credential đã cạn áp SAU phép từ chối ở trên, không phải
		// trước: nó không bao giờ được là nguyên nhân của một lần 503. Cạn cả
		// thì bỏRàngBuộcĐãCạn giữ nguyên danh sách.
		if bỏCạn {
			eligible = bỏRàngBuộcĐãCạn(db, eligible)
		}
		resp, từChối := pickBound(key, req.Model, eligible)
		return resp, từChối, nil
	}

	// KHÔNG lọc credential đã cạn TRƯỚC matchBindings, dù đọc thì gọn hơn. Ví
	// dụ đủ để thấy vì sao: ba ứng viên A B C với A đã cạn, key gán ĐÚNG A. Cắt
	// A ở tầng ứng viên thì matchBindings không còn ai khớp, và một nút bật lên
	// để tiết kiệm lượt gọi biến thành một lần 503 cho cả key.
	if bỏCạn {
		if còn, đãBỏ := bỏỨngViênĐãCạn(db, candidates); đãBỏ {
			candidates, narrowed = còn, true
		}
	}
	if narrowed {
		// Không ràng buộc nào, nhưng tập ứng viên đã bị cắt bớt: phải tự chọn,
		// vì trả lại cho máy chủ là trả lại cả tập gốc. Chọn giống máy chủ,
		// xem nhucpa.go.
		resp, từChối := chọnTrongTậpĐãCắt(key.ID, req.Model, candidates)
		return resp, từChối, nil
	}
	if req.MustPick && !máyChủGhimPhiên() {
		if resp, từChối := chọnTrongTậpĐãCắt(key.ID, req.Model, candidates); từChối == nil {
			return resp, nil, nil
		}
	}
	// Key không khai gì để phải chen vào.
	return notHandled()
}

// chọnTrongTậpĐãCắt chọn cho key KHÔNG gán credential mà tập ứng viên đã bị cắt
// bởi danh sách cho phép, phạm vi gói hoặc nút bỏ qua credential đã cạn.
func chọnTrongTậpĐãCắt(keyID, model string, candidates []Candidate) (PickResponse, *Refusal) {
	return chọnNhưMáyChủ(keyID, model, candidates, outcome.CodeAllowedUnavailable,
		"không credential nào key này được phép dùng đang dùng được")
}

// narrowByProviders cắt danh sách ứng viên xuống phần key được phép.
//
// Trả về (ứng viên còn lại, đã cắt bớt hay chưa, từ chối nếu không còn gì).
// candidates truyền vào chứ KHÔNG đọc req.Candidates: lớp gói đã cắt trước, và
// đọc lại tập gốc ở đây là lặng lẽ mở lại đúng những ứng viên vừa bị gói loại.
func narrowByProviders(db *store.DB, key keyRow, reqProvider string, candidates []Candidate) ([]Candidate, bool, *Refusal) {
	provider := strings.TrimSpace(reqProvider)

	if provider != "" {
		if !providerListed(key, provider) {
			return nil, false, refuse(outcome.CodeProviderNotAllowed, 403,
				"key này không được phép dùng nhà cung cấp "+provider)
		}
		// NHÀ CUNG CẤP ĐƯỢC PHÉP RỒI VẪN PHẢI CẮT THEO CREDENTIAL.
		//
		// Bản trước dừng ở đây, nên một mục "codex:<id>" chỉ chặn được ở chế độ
		// trộn; đường một nhà cung cấp bỏ qua nó và cho cả 7 credential codex
		// đi qua. Cùng một danh sách mà hai đường thi hành khác nhau là lỗi khó
		// thấy nhất: nó chỉ sai ở đúng những request máy chủ gửi kèm Provider.
		//
		// Chỉ cắt khi key thật sự khai credential cho nhà cung cấp này; khai
		// tên nhà cung cấp thuần thì mọi ứng viên của nó đi qua nguyên vẹn, kể
		// cả ứng viên không khai Provider.
		if !keyPinsCredential(key, provider) {
			return candidates, false, nil
		}
	}

	// Tới đây hoặc là chế độ trộn (Provider rỗng, nhà cung cấp nằm ở từng ứng
	// viên), hoặc key đã ghim credential cụ thể. Cả hai đều cần vế chặt: đọc cả
	// nhà cung cấp lẫn id của từng ứng viên.
	allowed := make([]Candidate, 0, len(candidates))
	for _, cand := range candidates {
		if candidateListed(key, cand) {
			allowed = append(allowed, cand)
		}
	}
	if len(allowed) == 0 {
		// Danh sách trỏ tới credential CÓ THẬT mà máy chủ không đưa ra cái nào:
		// chúng đang nghỉ, hết hạn mức hoặc bị tắt. Đó không phải "không được
		// phép". Đo ngày 2026-10-13: hai lần 403 của một key thu hẹp về kiro
		// rơi đúng lúc các tài khoản kiro hết hạn mức tháng.
		if cóCredentialĐượcPhép(db, key) {
			return nil, false, refuse(outcome.CodeAllowedUnavailable, 503,
				"các credential key này được phép dùng đều đang không dùng được, thử lại sau")
		}
		return nil, false, refuse(outcome.CodeProviderNotAllowed, 403,
			"không credential nào được phép dùng cho key này")
	}
	return allowed, len(allowed) != len(candidates), nil
}

// cóCredentialĐượcPhép nói danh sách cho phép của key có trỏ tới credential nào
// còn trong danh mục (chưa gỡ khỏi máy chủ) hay không. Dùng CÙNG phép khớp với
// vòng lọc ứng viên. Lỗi đọc thì trả false, tức giữ mã cũ.
func cóCredentialĐượcPhép(db *store.DB, key keyRow) bool {
	rows, err := db.SQL().Query(`SELECT id, provider FROM upstream_accounts WHERE status <> 'gone'`)
	if err != nil {
		return false
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var c Candidate
		if rows.Scan(&c.ID, &c.Provider) == nil && candidateListed(key, c) {
			return true
		}
	}
	return false
}

// loadKey đọc hàng keys theo băm. found=false nghĩa là request không mang key
// của plugin, đó là chuyện thường và không phải lỗi.
func loadKey(db *store.DB, keyHash string) (keyRow, bool, error) {
	var (
		row     keyRow
		rawList string
	)
	errRow := db.SQL().QueryRow(
		`SELECT id, allowed_providers, binding_mode, binding_strategy FROM keys WHERE key_hash = ?`, keyHash,
	).Scan(&row.ID, &rawList, &row.BindingMode, &row.BindingStrategy)
	if errors.Is(errRow, sql.ErrNoRows) {
		return keyRow{}, false, nil
	}
	if errRow != nil {
		return keyRow{}, false, fmt.Errorf("đọc key theo băm: %w", errRow)
	}
	// Cột lưu JSON. Một giá trị hỏng KHÔNG được coi là danh sách rỗng: rỗng
	// nghĩa là "cho tất cả", nên đọc hỏng thành cho tất cả là mở toang đúng cái
	// cổng này sinh ra để đóng.
	if strings.TrimSpace(rawList) != "" {
		if errParse := json.Unmarshal([]byte(rawList), &row.AllowedProviders); errParse != nil {
			return keyRow{}, false, fmt.Errorf("giải allowed_providers của key %s: %w", row.ID, errParse)
		}
	}
	return row, true, nil
}

// ListBindings đọc mọi ràng buộc của một key.
//
// priority CHỈ để sắp thứ tự đọc và để chiến lược priority chọn, nó không
// tham gia phép chia lượt của round-robin: round-robin chia đều bất kể
// priority. Trộn hai vai vào một cột là cách chắc chắn để không ai giải thích
// nổi tỉ lệ thật.
//
// share_percent đọc lên để trả ra API và giữ nguyên dữ liệu, nhưng BỘ CHỌN
// KHÔNG ĐỌC NÓ: giao diện không có ô nhập tỉ lệ và luôn gửi 100.
func ListBindings(db *store.DB, keyID string) ([]Binding, error) {
	rows, errQuery := db.SQL().Query(`
		SELECT id, account_ref, share_percent, priority, enabled,
		       cap_kind, cap_dimension, cap_amount, cap_window_hours
		  FROM key_account_bindings
		 WHERE key_id = ?
		 ORDER BY enabled DESC, priority ASC, id ASC`, keyID)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc ràng buộc credential của key %s: %w", keyID, errQuery)
	}
	defer func() { _ = rows.Close() }()

	out := make([]Binding, 0, 4)
	for rows.Next() {
		var (
			b       Binding
			enabled int
		)
		if errScan := rows.Scan(&b.ID, &b.AccountRef, &b.SharePercent, &b.Priority, &enabled,
			&b.CapKind, &b.CapDimension, &b.CapAmount, &b.CapWindowHours); errScan != nil {
			return nil, fmt.Errorf("đọc hàng ràng buộc: %w", errScan)
		}
		b.Enabled = enabled != 0
		out = append(out, b)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt ràng buộc: %w", errRows)
	}
	return out, nil
}

// ---------------------------------------------------------- chia lượt

// weighted là một ứng viên kèm ràng buộc đã khớp nó.
type weighted struct {
	candidate Candidate
	binding   Binding
}

// pickBound chọn trong các credential đã gán theo chế độ của key.
//
//   - cpa      : chọn giống máy chủ trong tập đã gán: bậc ưu tiên cao nhất của
//     máy chủ, xoay theo routing.strategy của nó (xem nhucpa.go).
//   - plugin   : round-robin quay vòng đều giữa các ứng viên; priority lấy ứng
//     viên có ràng buộc ưu tiên nhỏ nhất (thứ tự trong bảng), hết
//     phần được cấp hay cooldown thì dropExhausted và máy chủ đã loại
//     nó khỏi danh sách nên tự rơi sang dòng kế.
func pickBound(key keyRow, model string, eligible []weighted) (PickResponse, *Refusal) {
	if len(eligible) == 0 {
		return PickResponse{}, nil
	}
	switch key.BindingMode {
	case "plugin":
		if key.BindingStrategy == "round-robin" {
			return pickAmong(key.ID, candidatesOf(eligible)), nil
		}
		best := eligible[0]
		for _, e := range eligible[1:] {
			if e.binding.Priority < best.binding.Priority ||
				(e.binding.Priority == best.binding.Priority && e.binding.ID < best.binding.ID) {
				best = e
			}
		}
		return PickResponse{AuthID: best.candidate.ID, Handled: true}, nil
	default:
		return chọnNhưMáyChủ(key.ID, model, candidatesOf(eligible), outcome.CodeBindingUnavailable,
			"không credential nào được gán cho key này đang dùng được")
	}
}

func candidatesOf(list []weighted) []Candidate {
	out := make([]Candidate, 0, len(list))
	for _, e := range list {
		out = append(out, e.candidate)
	}
	return out
}

// dropExhausted bỏ những ứng viên mà ràng buộc đã hết phần được cấp.
//
// Phần đã dùng đọc từ settlements: dòng chốt của CHÍNH key này đi qua CHÍNH
// credential này trong cửa sổ giờ. Đó là bảng tiền, không phải bảng đếm riêng,
// nên không có cách nào hai con số lệch nhau. Lỗi đọc thì coi như còn chỗ: một
// lỗi tạm thời không được biến thành từ chối cả key.
func dropExhausted(db *store.DB, keyID string, list []weighted) []weighted {
	out := make([]weighted, 0, len(list))
	for _, e := range list {
		if e.binding.CapKind == "quota_percent" {
			if quotaPercentCònChỗ(db, e.binding) {
				out = append(out, e)
			}
			continue
		}
		if e.binding.CapKind != "manual" || e.binding.CapAmount <= 0 {
			out = append(out, e)
			continue
		}
		used, errUsed := BindingUsage(db, keyID, e.binding)
		if errUsed != nil {
			// LỖI ĐỌC KHÔNG ĐƯỢC NUỐT MẤT MỘT CÁI TRẦN.
			//
			// Bản trước gộp lỗi đọc vào cùng nhánh với "chưa cạn", không một
			// dòng chú thích, nên một lần hỏng khi đọc bảng chốt tiền làm MỌI
			// trần theo credential biến mất lặng lẽ. Vẫn cho ứng viên đi tiếp
			// vì chặn hết là mất toàn bộ lưu lượng, nhưng nay nó để lại dấu.
			log.Printf("[mkp] không đọc được mức dùng của ràng buộc %s/%s, bỏ qua trần: %v",
				keyID, e.binding.AccountRef, errUsed)
			out = append(out, e)
			continue
		}
		if used < e.binding.CapAmount {
			out = append(out, e)
		}
	}
	return out
}

// BindingUsage đếm phần key đã dùng qua một credential trong cửa sổ của ràng
// buộc, theo đại lượng của ràng buộc: token, request hay credit (micro). Nó đọc
// đúng phần gói đã trừ ở lần tính (plans.BilledColumn), cùng một luật với trần
// credential của gói.
func BindingUsage(db *store.DB, keyID string, b Binding) (int64, error) {
	where, args := plans.SettledByAccount(b.AccountRef)
	used, err := plans.BilledUsed(db, b.CapDimension, b.CapWindowHours, `key_id = ? AND `+where, append([]any{keyID}, args...))
	if err != nil {
		return 0, fmt.Errorf("đọc phần đã dùng của ràng buộc %s: %w", b.AccountRef, err)
	}
	return used, nil
}

// cursors giữ con trỏ quay theo TỪNG KEY, trong bộ nhớ tiến trình. Mất khi
// khởi động lại, và khi đó phép chia bắt đầu lại từ ứng viên đầu; tỉ lệ dài
// hạn không đổi, chỉ vài lượt đầu lệch.
var (
	cursorMu sync.Mutex
	cursors  = map[string]int64{}
)

// UsableByKey trả lời câu hỏi tầng key của HandlePick cho MỘT credential, theo
// CẤU TRÚC: key có được đi qua credential này không (danh sách nhà cung cấp cho
// phép, credential đã gán). Nó bỏ mọi thứ tạm thời mà HandlePick xét (trần trên
// nguồn, credential đã cạn): danh sách model hỏi "chạy được không", và một
// credential tạm hết chỗ thì gọi lại sau vẫn chạy.
func UsableByKey(allowedProviders []string, bindings []Binding, cand Candidate) bool {
	if len(allowedProviders) > 0 && !refListed(allowedProviders, cand) {
		return false
	}
	if !hasEnabled(bindings) {
		return true
	}
	for _, b := range bindings {
		if b.Enabled && candidateMatches(cand.ID, b.AccountRef, cand.Provider) {
			return true
		}
	}
	return false
}

func hasEnabled(bindings []Binding) bool {
	for _, b := range bindings {
		if b.Enabled {
			return true
		}
	}
	return false
}

// matchBindings giữ lại các ứng viên được một ràng buộc ĐANG BẬT trỏ tới, kèm
// trọng số của ràng buộc đó.
func matchBindings(candidates []Candidate, bindings []Binding, provider string) []weighted {
	out := make([]weighted, 0, len(candidates))
	for _, cand := range candidates {
		for _, b := range bindings {
			if !b.Enabled {
				continue
			}
			if !candidateMatches(cand.ID, b.AccountRef, providerOf(cand, provider)) {
				continue
			}
			out = append(out, weighted{candidate: cand, binding: b})
			break
		}
	}
	return out
}

// providerOf trả nhà cung cấp của một ứng viên, lùi về nhà cung cấp của cả
// lượt khi ứng viên không khai. Cần cho chế độ trộn, nơi req.Provider rỗng
// nhưng account_ref lại lưu dạng "provider:kind:id".
func providerOf(cand Candidate, fallback string) string {
	if strings.TrimSpace(cand.Provider) != "" {
		return cand.Provider
	}
	return fallback
}

// pickAmong quay vòng ĐỀU giữa các ứng viên bằng một con trỏ theo key.
//
// CHỈ dùng cho chiến lược round-robin của chế độ "plugin tự chọn". Tập đã cắt
// mà không theo chế độ đó thì chọn giống máy chủ, xem nhucpa.go.
//
// KHÔNG CÓ TRỌNG SỐ, và đó là bỏ dead code chứ không phải bỏ tính năng. Bản
// trước nhận []weighted rồi chia theo trường share, kèm một đoạn chú thích dài
// về tỉ lệ 70/30. Phép chia ấy chưa từng chạy: chỗ gọi duy nhất dựng lại toàn
// bộ danh sách với share = 1, và giao diện luôn gửi share_percent = 100 vì nó
// không có ô nhập tỉ lệ. Cột share_percent vẫn được ghi, đọc và trả ra API,
// nhưng BỘ CHỌN KHÔNG ĐỌC NÓ.
//
// Chia đều là chia luân phiên từng lượt, không chia thành khối: hai credential
// thì lượt chẵn vào cái đầu, lượt lẻ vào cái sau.
func pickAmong(keyID string, candidates []Candidate) PickResponse {
	if len(candidates) == 0 {
		return PickResponse{}
	}
	if len(candidates) == 1 {
		return PickResponse{AuthID: candidates[0].ID, Handled: true}
	}
	cursorMu.Lock()
	cursor := cursors[keyID]
	cursors[keyID] = cursor + 1
	cursorMu.Unlock()
	return PickResponse{AuthID: candidates[cursor%int64(len(candidates))].ID, Handled: true}
}

// ForgetCursor xoá con trỏ quay của một key. Gọi khi xoá key, để bản đồ không
// lớn dần theo tổng số key đã từng tồn tại.
func ForgetCursor(keyID string) {
	cursorMu.Lock()
	delete(cursors, keyID)
	cursorMu.Unlock()
}

// ------------------------------------------------ khớp tên và định danh

// candidateMatches cho biết một ứng viên của máy chủ có khớp account_ref đã
// lưu hay không.
//
// Hai dạng đang cùng lưu thành thật, và CẢ HAI phải khớp:
//   - định danh đầy đủ máy chủ dùng, "claude:apikey:a1a1a1a1a1a1" — dạng của
//     credential suy ra từ tệp cấu hình;
//   - phần đuôi trần, là tên tệp xác thực của credential dạng OAuth.
//
// Khớp hai chiều: ràng buộc lưu dạng đầy đủ mà ứng viên trần, hoặc ngược lại.
//
// Trần của ràng buộc đếm bằng plans.SettledByAccount, và hai bên phải khớp cùng một tập
// khoá: khoá được chạy mà không được đếm là trần không bao giờ chạm.
func candidateMatches(candidateID, accountRef, provider string) bool {
	candidateID = strings.TrimSpace(candidateID)
	accountRef = strings.TrimSpace(accountRef)
	if candidateID == "" || accountRef == "" {
		return false
	}
	if candidateID == accountRef {
		return true
	}
	// accountRef dạng "provider:kind:id": phần đuôi phải bằng id của ứng viên,
	// và phần đầu phải đúng nhà cung cấp — nếu không thì hai nhà cung cấp có
	// credential trùng đuôi sẽ khớp lẫn nhau.
	if parts := strings.Split(accountRef, ":"); len(parts) == 3 {
		if parts[2] == candidateID && strings.EqualFold(parts[0], provider) {
			return true
		}
	}
	// Chiều ngược: ứng viên ở dạng đầy đủ, ràng buộc lưu phần đuôi.
	if parts := strings.Split(candidateID, ":"); len(parts) == 3 {
		if parts[2] == accountRef {
			return true
		}
	}
	// Khoá mượn ảo ":bm-" của nguồn riêng MKP thuộc về credential gốc <sourceID>
	// (hàng duy nhất của nguồn mượn trong upstream_accounts); tuyệt đối không ăn
	// lan sang khoá riêng phụ ":<6hex>" cùng nguồn.
	srcOfCand, isBM := plans.VirtualBorrowSourceID(candidateID)
	if isBM && strings.EqualFold(srcOfCand, accountRef) {
		return true
	}
	// Khớp định dạng "<provider>:<credential-id>" thống nhất với plans.SplitRef
	// (hỗ trợ cả khoá riêng phụ lẫn khoá mượn ảo ":bm-" và họ cũ mkp-<kind>).
	refProv, refCred := plans.SplitRef(accountRef)
	if refCred != "" && provider != "" {
		if strings.EqualFold(refProv, provider) {
			if strings.EqualFold(refCred, candidateID) {
				return true
			}
			if isBM && strings.EqualFold(refCred, srcOfCand) {
				return true
			}
		}
		if plans.IsLegacyOwnFamily(refProv) &&
			strings.HasPrefix(strings.ToLower(provider), strings.ToLower(refProv)+"-") {
			lowerCred := strings.ToLower(refCred)
			lowerCand := strings.ToLower(candidateID)
			if lowerCand == lowerCred || strings.HasPrefix(lowerCand, lowerCred+":") {
				return true
			}
		}
	}
	return false
}

// DANH SÁCH NHÀ CUNG CẤP NHẬN HAI HÌNH DẠNG:
//
//	"codex"                 cả nhà cung cấp, mọi credential của nó
//	"codex:<credential-id>" ĐÚNG một credential
//
// Tên nhà cung cấp thuần phải tiếp tục hoạt động: mọi key đang chạy đều khai
// theo dạng đó, và đổi ý nghĩa của dữ liệu cũ là chặn oan lưu lượng thật.

// splitProviderEntry tách một mục thành (nhà cung cấp, credential-id).
// credential-id rỗng nghĩa là mục đó nói về CẢ nhà cung cấp.
//
// Tách bằng dấu hai chấm ĐẦU TIÊN: id credential của máy chủ có dạng
// "claude:apikey:0a1b2c3d" — chính nó chứa nhiều dấu hai chấm, nên tách từ
// phải sang là cắt sai.
// splitProviderEntry uỷ quyền cho plans.SplitRef, nơi giữ định nghĩa duy nhất
// của hình dạng mục danh sách cho phép. Giữ lại cái tên cũ ở đây vì nó là từ
// vựng của gói này và bốn chỗ trong tệp đang gọi nó.
func splitProviderEntry(entry string) (string, string) {
	return plans.SplitRef(entry)
}

// providerListed cho biết nhà cung cấp có được nêu trong danh sách của key hay
// không.
//
// Dùng cho chỗ CHỈ biết tên nhà cung cấp. Một mục dạng "codex:<id>" vẫn khớp ở
// đây: nhà cung cấp đúng là nhà cung cấp đó, còn việc cắt xuống credential nào
// diễn ra ở vòng lọc ứng viên. Từ chối cả lượt ở đây là chặn oan một request
// mà key vẫn có credential dùng được.
//
// Nhà cung cấp RỖNG trả false. Coi rỗng là "cho qua" thì ở chế độ trộn một ứng
// viên không khai nhà cung cấp sẽ lọt qua mà không ai chứng minh được nó thuộc
// về đâu.
func providerListed(key keyRow, provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return false
	}
	for _, allowed := range key.AllowedProviders {
		prov, _ := splitProviderEntry(allowed)
		if strings.EqualFold(prov, provider) {
			return true
		}
	}
	return false
}

// keyPinsCredential nói key có khai credential CỤ THỂ cho nhà cung cấp này hay
// không.
//
// Cần để phân biệt hai ý định khác nhau trên cùng một ô: "cho cả nhà cung cấp"
// và "chỉ credential này". Không có nó thì đường một nhà cung cấp phải cắt ứng
// viên cho MỌI key có danh sách, kể cả key chỉ khai tên nhà cung cấp thuần, và
// một ứng viên không khai Provider sẽ bị cắt oan.
func keyPinsCredential(key keyRow, provider string) bool {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return false
	}
	for _, allowed := range key.AllowedProviders {
		prov, credID := splitProviderEntry(allowed)
		if credID != "" && strings.EqualFold(prov, provider) {
			return true
		}
	}
	return false
}

// candidateListed là vế CHẶT: nó biết cả nhà cung cấp lẫn id của credential,
// nên nó thi hành được mục "chỉ credential này".
//
// Luật, đọc theo đúng thứ tự:
//
//  1. mục dạng "<provider>" cho phép MỌI credential của nhà cung cấp đó;
//  2. mục dạng "<provider>:<id>" chỉ cho phép credential có đúng id đó;
//  3. không mục nào khớp thì cắt ứng viên này ra.
//
// Hai dạng SỐNG CHUNG được: khai "codex" thì cả 7 credential đi qua, khai
// "codex:abc" thì chỉ một cái, và một key khai cả hai cho hai nhà cung cấp
// khác nhau vẫn đúng.
//
// Ứng viên không khai nhà cung cấp bị cắt, cùng lý do như providerListed.
func candidateListed(key keyRow, cand Candidate) bool {
	return refListed(key.AllowedProviders, cand)
}

// refListed là phép khớp MỘT ứng viên với MỘT danh sách mục.
//
// Một định nghĩa, hai người gọi: danh sách cho phép của key, và phạm vi
// credential của gói. Hai tầng phải hiểu một mục theo đúng một kiểu, nếu không
// gói sẽ cho qua thứ key chặn hoặc ngược lại, và cái sai là cái không ai chạy
// trên đường thật.
func refListed(refs []string, cand Candidate) bool {
	return plans.RefMatches(refs, cand.Provider, cand.ID)
}

// cắtTheoPhạmVi giữ đúng những ứng viên thuộc phạm vi credential của gói, theo
// thứ tự máy chủ đã đưa.
func cắtTheoPhạmVi(candidates []Candidate, refs []string) []Candidate {
	out := make([]Candidate, 0, len(candidates))
	for _, cand := range candidates {
		if refListed(refs, cand) {
			out = append(out, cand)
		}
	}
	return out
}
