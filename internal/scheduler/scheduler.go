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
	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Candidate là một credential máy chủ đưa ra để chọn.
type Candidate struct {
	ID       string `json:"ID"`
	Provider string `json:"Provider"`
	Priority int    `json:"Priority"`
	Status   string `json:"Status"`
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
	if len(key.AllowedProviders) > 0 {
		var errNarrow *Refusal
		candidates, narrowed, errNarrow = narrowByProviders(key, req)
		if errNarrow != nil {
			return PickResponse{}, errNarrow, nil
		}
	}

	bindings, errList := ListBindings(db, key.ID)
	if errList != nil {
		// Đọc ràng buộc lỗi mà danh sách nhà cung cấp ĐÃ cắt bớt ứng viên thì
		// KHÔNG được trả lại cho máy chủ: máy chủ không biết danh sách ấy và sẽ
		// chọn lại trong cả tập gốc, tức đi qua đúng thứ vừa bị cấm. Chọn trong
		// phần đã lọc là lối an toàn duy nhất còn lại.
		if narrowed {
			return pickAmong(key.ID, equalShares(candidates)), nil, nil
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
		return pickBound(key, eligible), nil, nil
	}
	if narrowed {
		// Không ràng buộc nào, nhưng danh sách nhà cung cấp đã cắt bớt: phải tự
		// chọn, vì trả lại cho máy chủ là trả lại cả tập gốc.
		return pickAmong(key.ID, equalShares(candidates)), nil, nil
	}
	// Key không khai gì để phải chen vào.
	return notHandled()
}

// narrowByProviders cắt danh sách ứng viên xuống phần key được phép.
//
// Trả về (ứng viên còn lại, đã cắt bớt hay chưa, từ chối nếu không còn gì).
func narrowByProviders(key keyRow, req PickRequest) ([]Candidate, bool, *Refusal) {
	candidates := req.Candidates
	provider := strings.TrimSpace(req.Provider)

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
		return nil, false, refuse(outcome.CodeProviderNotAllowed, 403,
			"không credential nào được phép dùng cho key này")
	}
	return allowed, len(allowed) != len(candidates), nil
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
// priority CHỈ để sắp thứ tự đọc, không tham gia phép chia lượt: hai ràng buộc
// cùng share_percent thì nhận số lượt bằng nhau bất kể priority. Trộn hai vai
// vào một cột là cách chắc chắn để không ai giải thích nổi tỉ lệ thật.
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

// weighted là một ứng viên kèm trọng số chia lượt và ràng buộc đã khớp nó.
type weighted struct {
	candidate Candidate
	share     int64
	binding   Binding
}

// pickBound chọn trong các credential đã gán theo chế độ của key.
//
//   - cpa      : lấy ứng viên đầu tiên theo ĐÚNG thứ tự máy chủ đưa ra, tức lựa
//     chọn mặc định của CPA thu hẹp trong tập đã gán. Hook không có
//     cách nào trả "tập đã cắt" cho máy chủ tự chọn, nên đây là cách
//     duy nhất giữ được thứ tự của máy chủ.
//   - plugin   : round-robin quay vòng đều giữa các ứng viên; priority lấy ứng
//     viên có ràng buộc ưu tiên nhỏ nhất (thứ tự trong bảng), hết
//     phần được cấp hay cooldown thì dropExhausted và máy chủ đã loại
//     nó khỏi danh sách nên tự rơi sang dòng kế.
func pickBound(key keyRow, eligible []weighted) PickResponse {
	if len(eligible) == 0 {
		return PickResponse{}
	}
	switch key.BindingMode {
	case "plugin":
		if key.BindingStrategy == "round-robin" {
			return pickAmong(key.ID, equalShares(candidatesOf(eligible)))
		}
		best := eligible[0]
		for _, e := range eligible[1:] {
			if e.binding.Priority < best.binding.Priority ||
				(e.binding.Priority == best.binding.Priority && e.binding.ID < best.binding.ID) {
				best = e
			}
		}
		return PickResponse{AuthID: best.candidate.ID, Handled: true}
	default:
		return PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}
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

// quotaPercentCònChỗ nói ứng viên còn được dùng theo trần phần trăm hạn mức mà
// NHÀ CUNG CẤP công bố.
//
// Khác hẳn trần thủ công ở trên. Trần thủ công đếm phần CHÍNH key này đã tiêu
// qua CHÍNH credential này; ở đây con số là của nhà cung cấp, nên nó gồm cả
// phần tiêu qua đường khác: credential dùng chung với máy khác, hay một lượt
// gọi tay, đều nằm trong đó.
//
// BỐN CỬA CHO QUA, và cả bốn đều nghiêng về phía cho qua. Lý do: chặn oan làm
// mất lưu lượng ngay và không ai thấy vì sao, còn cho qua oan chỉ tiêu thêm
// một phần của hạn mức mà nhà cung cấp tự chặn ở đầu kia.
//
//  1. Lỗi đọc thì cho qua và để lại dấu, y như nhánh thủ công đã học.
//  2. Chưa có bể nào thì cho qua. Bản chụp chỉ có sau lần dò đầu, và vòng làm
//     mới chạy sau khi ràng buộc được đặt, nên phút đầu tiên luôn trống.
//  3. Bể mà nhà cung cấp KHÔNG khai con số thì bỏ qua bể đó. Đây là cửa quan
//     trọng nhất: một API im lặng mà bị đọc thành 0 phần trăm còn lại sẽ chặn
//     sạch mọi credential của nhà cung cấp ấy.
//  4. Bể đã qua mốc làm mới thì bỏ qua. Hạn mức đã về đầy, nên một con số 100
//     phần trăm của kỳ trước mà vẫn chặn là chặn oan trọn một kỳ mới.
//
// CHẶN khi BẤT KỲ bể còn hạn nào đã tới trần. Một credential có cửa sổ 5 giờ
// cạn thì không phục vụ được ngay bây giờ, dù cửa sổ tuần còn dư, và ngược lại
// cũng vậy.
//
// KHÔNG có cầu dao đếm 429 ở đây, khác 9router. Họ cần nó vì API hạn mức của
// Google báo còn quota trong khi endpoint sinh nội dung vẫn trả 429, và họ
// không có ai khác lo việc ấy. Ở đây máy chủ đã hạ cooldown cho credential trả
// 429 và gửi trạng thái ấy sang qua unavailable cùng retry_after, và catalog.
// Ready đã tôn trọng nó. Thêm một cầu dao thứ hai là để hai cơ chế cùng chặn
// một thứ, và khi chúng lệch nhau thì không ai gỡ được.
func quotaPercentCònChỗ(db *store.DB, b Binding) bool {
	if b.CapAmount <= 0 {
		// Trần không có con số là trần chưa đặt xong.
		return true
	}
	rows, errLoad := quota.Load(db, b.AccountRef)
	if errLoad != nil {
		log.Printf("[mkp] không đọc được hạn mức của %s, bỏ qua trần: %v",
			b.AccountRef, errLoad)
		return true
	}
	now := store.Now()
	for _, r := range rows {
		pct, có := r.PercentUsed()
		if !có {
			continue
		}
		if r.Observation.Stale(now) {
			continue
		}
		if pct >= float64(b.CapAmount) {
			return false
		}
	}
	return true
}

// BindingUsage đếm phần key đã dùng qua một credential trong cửa sổ của ràng
// buộc, theo đại lượng của ràng buộc: token, request hay credit (micro).
func BindingUsage(db *store.DB, keyID string, b Binding) (int64, error) {
	column := "COALESCE(SUM(total_tokens), 0)"
	switch b.CapDimension {
	case "request":
		column = "COUNT(*)"
	case "credit":
		column = "COALESCE(SUM(cost_micro), 0)"
	}
	since := int64(0)
	if b.CapWindowHours > 0 {
		since = store.Now() - b.CapWindowHours*3600*1000
	}
	var used int64
	errRow := db.SQL().QueryRow(`SELECT `+column+` FROM settlements
		 WHERE key_id = ? AND settled_at >= ? AND kind IN ('served', 'interrupted')
		   AND (auth_id = ? OR auth_id LIKE ? OR ? LIKE '%:' || auth_id)`,
		keyID, since, b.AccountRef, "%:"+b.AccountRef, b.AccountRef).Scan(&used)
	if errRow != nil {
		return 0, fmt.Errorf("đọc phần đã dùng của ràng buộc %s: %w", b.AccountRef, errRow)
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

func equalShares(candidates []Candidate) []weighted {
	out := make([]weighted, 0, len(candidates))
	for _, cand := range candidates {
		out = append(out, weighted{candidate: cand, share: 1})
	}
	return out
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
			share := b.SharePercent
			if share <= 0 {
				// share_percent = 0 vẫn là một ràng buộc đang bật. Cho trọng số
				// 1 thay vì 0 để nó không biến mất khỏi phép chia: người vận
				// hành bật một ràng buộc rồi quên đặt tỉ lệ là chuyện thường, và
				// một ràng buộc bật mà không bao giờ được chọn là thứ không giải
				// thích được trên giao diện.
				share = 1
			}
			out = append(out, weighted{candidate: cand, share: share, binding: b})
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

// pickAmong chia lượt theo trọng số bằng một con trỏ quay theo key.
//
// Phép chia là vòng tròn có trọng số, không phải bốc ngẫu nhiên: với 100 lượt
// và tỉ lệ 70/30 thì kết quả đúng 70 và 30, không phải "khoảng chừng". Người
// vận hành đặt tỉ lệ để canh hạn mức của nhà cung cấp, nên sai số ngẫu nhiên ở
// đây là sai số thật trên hoá đơn.
//
// TÍNH CHẤT PHẢI BIẾT: phép chia này chia THÀNH KHỐI, không đan xen. Tỉ lệ
// 70/30 cho 70 lượt liên tiếp vào credential đầu rồi 30 lượt vào credential
// sau, chứ không rải đều. Tổng đúng, nhưng tải tức thời dồn vào một credential
// trong suốt một khối. Với lưu lượng đủ lớn thì các khối trộn nhau và chuyện
// này vô hại; nếu một ngày nào đó tải dồn khối trở thành vấn đề thì chỗ phải
// sửa là đúng hàm này, và cách sửa là chuyển sang vòng tròn có trọng số kiểu
// đan xen chứ không phải bốc ngẫu nhiên.
func pickAmong(keyID string, eligible []weighted) PickResponse {
	if len(eligible) == 0 {
		return PickResponse{}
	}
	if len(eligible) == 1 {
		return PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}
	}

	var total int64
	for _, e := range eligible {
		total += e.share
	}
	if total <= 0 {
		return PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}
	}

	cursorMu.Lock()
	cursor := cursors[keyID]
	cursors[keyID] = cursor + 1
	cursorMu.Unlock()

	slot := cursor % total
	var acc int64
	for _, e := range eligible {
		acc += e.share
		if slot < acc {
			return PickResponse{AuthID: e.candidate.ID, Handled: true}
		}
	}
	return PickResponse{AuthID: eligible[0].candidate.ID, Handled: true}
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
//   - định danh đầy đủ máy chủ dùng, "claude:apikey:fd74e9378020" — dạng của
//     credential suy ra từ tệp cấu hình;
//   - phần đuôi trần, là tên tệp xác thực của credential dạng OAuth.
//
// Khớp hai chiều: ràng buộc lưu dạng đầy đủ mà ứng viên trần, hoặc ngược lại.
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
	return false
}

// DANH SÁCH NHÀ CUNG CẤP NHẬN HAI HÌNH DẠNG:
//
//	"codex"                 cả nhà cung cấp, mọi credential của nó
//	"codex:<credential-id>" ĐÚNG một credential
//
// Tên nhà cung cấp thuần phải tiếp tục hoạt động: mọi key đang chạy đều khai
// theo dạng đó, và đổi ý nghĩa của dữ liệu cũ là chặn oan lưu lượng thật.
const providerCredSep = ":"

// splitProviderEntry tách một mục thành (nhà cung cấp, credential-id).
// credential-id rỗng nghĩa là mục đó nói về CẢ nhà cung cấp.
//
// Tách bằng dấu hai chấm ĐẦU TIÊN: id credential của máy chủ có dạng
// "claude:apikey:8da3a8c3" — chính nó chứa nhiều dấu hai chấm, nên tách từ
// phải sang là cắt sai.
func splitProviderEntry(entry string) (string, string) {
	entry = strings.TrimSpace(entry)
	if idx := strings.Index(entry, providerCredSep); idx > 0 {
		return strings.TrimSpace(entry[:idx]), strings.TrimSpace(entry[idx+1:])
	}
	return entry, ""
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
	provider := strings.TrimSpace(cand.Provider)
	if provider == "" {
		return false
	}
	id := strings.TrimSpace(cand.ID)
	for _, allowed := range key.AllowedProviders {
		prov, credID := splitProviderEntry(allowed)
		if !strings.EqualFold(prov, provider) {
			continue
		}
		if credID == "" {
			return true // cả nhà cung cấp
		}
		if id != "" && strings.EqualFold(credID, id) {
			return true // đúng credential này
		}
	}
	return false
}
