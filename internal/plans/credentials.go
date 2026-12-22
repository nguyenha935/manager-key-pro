package plans

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// MaxCredentials là trần số credential một gói khai được.
//
// Một gói ghim cả một nhà cung cấp chỉ cần MỘT dòng, nên con số này chỉ là
// chặn chạy loạn: nó giữ cho khối chọn trên màn hình và phép cắt ở cổng chọn
// credential có kích cỡ đoán được.
const MaxCredentials = 64

// Credential là MỘT credential mà gói cho phép, kèm trần tay của gói trên nó.
//
// AccountRef dùng đúng hai hình dạng mà cột danh sách nhà cung cấp của key
// đang dùng: tên nhà cung cấp trần là cả nhà cung cấp, còn "<nhà cung
// cấp>:<mã>" là đúng một credential. Giữ cùng hình dạng để hai lớp không phải
// dịch qua lại, và để cây chọn trên màn hình dùng lại được y nguyên.
//
// TRẦN LÀ BẮT BUỘC, và đó là điểm khác biệt so với trần ở tầng key. Hạn mức
// thật còn lại của một credential là số DÒ ĐƯỢC: nó có thể NULL, và NULL khác
// 0. Bán quyền dùng một credential mà không có trần của chính mình là bán thứ
// không đếm được. Credential dò được quota thì vẫn phải đặt tay, và số dò được
// chỉ hiện ra cho biết.
type Credential struct {
	PackageID      string `json:"package_id"`
	AccountRef     string `json:"account_ref"`
	CapDimension   string `json:"cap_dimension"`
	CapAmount      int64  `json:"cap_amount"`
	CapWindowHours int64  `json:"cap_window_hours"`
	CapScope       string `json:"cap_scope"`
	CreatedAt      int64  `json:"created_at"`
}

// Phạm vi đếm của một trần.
//
// ĐÂY LÀ CHỖ DIỄN ĐẠT MỤC ĐÍCH GỐC của tính năng: một tài khoản bên thứ ba mua
// dùng không hết, đem bán cho nhiều người. Thứ phải dùng chung là quota của
// CÁI TÀI KHOẢN ấy, nên trần chung gom phần đã rút của mọi người mua gói này
// lại rồi so với một con số.
const (
	// ScopePerBuyer đếm riêng từng người mua. Đây là mặc định, và là nghĩa của
	// một trần không khai gì.
	ScopePerBuyer = "per_buyer"
	// ScopeShared đếm chung cho cả đợt bán: mọi nhóm gói của cùng một gói cộng
	// vào một con số.
	ScopeShared = "shared"
)

// ValidScope nói một phạm vi đếm có nằm trong danh sách đóng không.
func ValidScope(scope string) bool {
	return scope == ScopePerBuyer || scope == ScopeShared
}

// NormalizeScope đưa một phạm vi rỗng về mặc định.
//
// Rỗng là thứ mọi hàng của bậc 13 mang, và mọi thân yêu cầu cũ không khai. Nó
// phải có nghĩa là per_buyer ở ĐÚNG MỘT chỗ, nếu không mỗi đường gọi sẽ tự
// đoán một kiểu.
func NormalizeScope(scope string) string {
	if strings.TrimSpace(scope) == "" {
		return ScopePerBuyer
	}
	return strings.TrimSpace(scope)
}

// SplitRef tách một mục danh sách cho phép thành nhà cung cấp và mã
// credential. Mã rỗng nghĩa là CẢ nhà cung cấp.
//
// ĐÂY LÀ ĐỊNH NGHĨA DUY NHẤT của hình dạng ấy. Trước bản này nó nằm trong
// scheduler dưới tên splitProviderEntry và không ai ngoài scheduler đọc được,
// nên tầng gói đã dùng một phép tra KHÁC (catalog.RefKnown) và phép tra đó trả
// "không tồn tại" cho đúng những mã mà màn hình sinh ra. Hai phép hiểu một
// chuỗi là hai nguồn sự thật, và cái sai là cái không ai gọi trên đường thật.
//
// Tách ở dấu hai chấm ĐẦU TIÊN, và đó là điều bắt buộc, không phải lựa chọn:
// mã credential của máy này CÓ chứa dấu hai chấm ("claude:apikey:a1a1a1a1a1a1"
// là MỘT mã), nên mục đầy đủ là "claude:claude:apikey:a1a1a1a1a1a1" với bốn
// đoạn. Tách ở dấu cuối, hay tách rồi đếm số đoạn, đều cho ra mã sai.
func SplitRef(ref string) (string, string) {
	ref = strings.TrimSpace(ref)
	if i := strings.Index(ref, ":"); i > 0 {
		return strings.TrimSpace(ref[:i]), strings.TrimSpace(ref[i+1:])
	}
	return ref, ""
}

// ValidateCredentials canh HÌNH DẠNG của tập credential một gói khai.
//
// Nó KHÔNG hỏi credential có thật trên máy chủ hay không. Phép hỏi ấy cần danh
// mục credential, mà danh mục nằm ở bậc cao hơn gói này, nên nó thuộc về tuyến
// quản trị — nơi nhập được cả hai. Chia như vậy để phép canh hình dạng chạy
// được ở mọi chỗ, kể cả trong một giao dịch không có mạng.
func ValidateCredentials(creds []Credential) error {
	if len(creds) > MaxCredentials {
		return fmt.Errorf("một gói khai tối đa %d credential, đang có %d",
			MaxCredentials, len(creds))
	}
	thấy := make(map[string]bool, len(creds))
	for _, c := range creds {
		ref := strings.TrimSpace(c.AccountRef)
		if ref == "" {
			return fmt.Errorf("có dòng credential không khai mã")
		}
		// Ký tự điều khiển bị chặn ở đây, không phải ở chỗ dùng. Vé phạm vi gửi
		// tập này sang cổng chọn credential bằng một chuỗi có hai dấu tách là
		// ký tự điều khiển; một mã mang dấu tách sẽ làm cổng nhận bỏ vé, tức
		// lặng lẽ mất phép cắt. Chặn lúc khai thì ca đó không tồn tại.
		if strings.ContainsFunc(ref, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			return fmt.Errorf("mã credential %q chứa ký tự điều khiển", ref)
		}
		if thấy[ref] {
			return fmt.Errorf("trùng credential: %q khai hai lần", ref)
		}
		thấy[ref] = true

		// Hình dạng phải khớp phép tách của cổng cưỡng chế. Mục bắt đầu bằng
		// dấu hai chấm là ca duy nhất trượt qua: SplitRef đòi dấu ở vị trí lớn
		// hơn 0, nên ":abc" trở thành một nhà cung cấp tên ":abc" và ghim vào
		// hư không mà không một lời báo nào.
		if nhàCC, _ := SplitRef(ref); nhàCC == "" || strings.HasPrefix(ref, ":") {
			return fmt.Errorf("mã credential %q thiếu tên nhà cung cấp", ref)
		}

		if !ValidDimension(c.CapDimension) {
			return fmt.Errorf("credential %q có đơn vị trần lạ %q", ref, c.CapDimension)
		}
		if c.CapAmount <= 0 {
			return fmt.Errorf("credential %q phải có trần lớn hơn 0, đang là %d", ref, c.CapAmount)
		}
		if c.CapWindowHours < 0 || c.CapWindowHours > MaxWindowHours {
			return fmt.Errorf("credential %q có cửa sổ trần %d giờ nằm ngoài khoảng cho phép (0 là trọn đời gói, tối đa %d giờ)",
				ref, c.CapWindowHours, MaxWindowHours)
		}
		if !ValidScope(NormalizeScope(c.CapScope)) {
			return fmt.Errorf("credential %q có phạm vi trần lạ %q", ref, c.CapScope)
		}
	}
	return nil
}

const credentialColumns = `package_id, account_ref, cap_dimension, cap_amount,
	cap_window_hours, cap_scope, created_at`

func scanCredential(row interface{ Scan(...any) error }) (Credential, error) {
	var c Credential
	if errScan := row.Scan(&c.PackageID, &c.AccountRef, &c.CapDimension,
		&c.CapAmount, &c.CapWindowHours, &c.CapScope, &c.CreatedAt); errScan != nil {
		return Credential{}, errScan
	}
	return c, nil
}

// ListCredentials đọc tập credential của một gói.
func ListCredentials(db *store.DB, packageID string) ([]Credential, error) {
	return listCredentialsOn(db.SQL(), packageID)
}

// ListCredentialsTx là ListCredentials cho người gọi ĐANG ở trong một giao
// dịch. Hai vỏ mỏng trên một thân, đúng quy ước đã ghi ở queryer: một hàm nhận
// *store.DB sẽ lấy kết nối khác từ hồ và dưới WAL nó thấy ảnh chụp trước giao
// dịch.
func ListCredentialsTx(tx *sql.Tx, packageID string) ([]Credential, error) {
	return listCredentialsOn(tx, packageID)
}

func listCredentialsOn(q queryer, packageID string) ([]Credential, error) {
	rows, errQuery := q.Query(`SELECT `+credentialColumns+`
		FROM package_credentials WHERE package_id = ?
		ORDER BY account_ref`, packageID)
	if errQuery != nil {
		return nil, fmt.Errorf("đọc tập credential của gói: %w", errQuery)
	}
	defer func() { _ = rows.Close() }()
	out := make([]Credential, 0, 4)
	for rows.Next() {
		c, errScan := scanCredential(rows)
		if errScan != nil {
			return nil, fmt.Errorf("đọc dòng credential của gói: %w", errScan)
		}
		out = append(out, c)
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt tập credential của gói: %w", errRows)
	}
	return out, nil
}

// ReplaceCredentials thay trọn bộ tập credential của một gói trong một giao
// dịch.
//
// Thay cả bộ chứ không sửa từng dòng, cùng lý do như dòng hạn mức: tập này là
// một lời chào hàng duy nhất, và một lần sửa nửa vời sẽ để lại một gói đang
// hứa một credential mà không ai khai trần cho nó.
func ReplaceCredentials(db *store.DB, packageID string, creds []Credential) error {
	return db.Tx(func(tx *sql.Tx) error {
		return ReplaceCredentialsTx(tx, packageID, creds)
	})
}

// ReplaceCredentialsTx là ReplaceCredentials chạy trong giao dịch của người gọi.
func ReplaceCredentialsTx(tx *sql.Tx, packageID string, creds []Credential) error {
	if packageID == "" {
		return fmt.Errorf("thay tập credential: thiếu mã gói")
	}
	if errValid := ValidateCredentials(creds); errValid != nil {
		return errValid
	}
	now := store.Now()
	if _, errExec := tx.Exec(
		`DELETE FROM package_credentials WHERE package_id = ?`, packageID); errExec != nil {
		return fmt.Errorf("dọn tập credential cũ: %w", errExec)
	}
	for _, c := range creds {
		if _, errExec := tx.Exec(`INSERT INTO package_credentials
			(package_id, account_ref, cap_dimension, cap_amount, cap_window_hours,
			 cap_scope, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			packageID, strings.TrimSpace(c.AccountRef), c.CapDimension,
			c.CapAmount, c.CapWindowHours, NormalizeScope(c.CapScope), now); errExec != nil {
			return fmt.Errorf("thêm credential vào gói: %w", errExec)
		}
	}
	return nil
}

// CredentialUsage đo phần đã rút từ một credential, theo đúng đại lượng, cửa
// sổ và PHẠM VI của trần mà gói đặt trên credential đó.
//
// HAI TRỤC, do cap_scope chọn, và đó là toàn bộ điểm của hàm này:
//
//   - per_buyer đo theo group_id. Một key giữ nhiều gói; nếu đo theo key thì
//     hai gói ghim chung một credential sẽ cộng phần của nhau, và gói nào bị
//     tính trước sẽ chạm trần vì lượt gọi của gói kia. Trần của gói là lời hứa
//     của RIÊNG gói ấy với RIÊNG người mua ấy.
//
//   - shared đo theo package_id, gom MỌI nhóm gói của cùng một gói. Đây là
//     lời hứa của gói với chính cái tài khoản bên thứ ba: tổng mức dùng của
//     mọi người mua không vượt quota thật của tài khoản đó.
//
// Hình dạng khớp đo được trên dữ liệu đang chạy: settlements.provider giữ TÊN
// nhà cung cấp ("claude", "antigravity"), còn settlements.auth_id giữ MÃ ĐẦY
// ĐỦ ("claude:apikey:a1a1a1a1a1a1", "antigravity-….json"). Nên mục ghim cả
// nhà cung cấp so bằng provider, còn mục ghim một credential so bằng CẢ HAI:
// một mã không bao giờ thuộc hai nhà cung cấp, nhưng đòi cả hai thì phép đo
// không phụ thuộc vào điều đó.
//
// Phần đã rút là phần gói ĐÃ TRỪ, đọc bằng BilledColumn: đúng kết quả của lần
// tính, không tự cộng lại token thô.
func CredentialUsage(db *store.DB, groupID string, c Credential) (int64, error) {
	if db == nil {
		return 0, nil
	}
	phạmVi := NormalizeScope(c.CapScope)

	// Trục đo và tham số của nó. Trần chung THIẾU mã gói là lỗi, không phải
	// một ca rơi về đếm riêng: rơi về đếm riêng khiến mỗi người mua được cả
	// trần của đợt bán, tức bán quá đúng bằng số người mua, và không một dòng
	// log nào nói ra. Thà từ chối lượt gọi.
	var trục string
	var tham []any
	switch phạmVi {
	case ScopeShared:
		if strings.TrimSpace(c.PackageID) == "" {
			return 0, fmt.Errorf("trần chung cho cả đợt bán của credential %s thiếu mã gói",
				c.AccountRef)
		}
		trục = `group_id IN (SELECT group_id FROM key_packages WHERE package_id = ?)`
		tham = []any{c.PackageID}
	default:
		if strings.TrimSpace(groupID) == "" {
			return 0, nil
		}
		trục = `group_id = ?`
		tham = []any{groupID}
	}

	cột := BilledColumn(c.CapDimension)
	từ := int64(0)
	if c.CapWindowHours > 0 {
		từ = store.Now() - c.CapWindowHours*3600*1000
	}
	nhàCC, mã := SplitRef(c.AccountRef)
	câu := `SELECT ` + cột + ` FROM settlements WHERE ` + trục + ` AND settled_at >= ?`
	tham = append(tham, từ)
	if kind, srcID, ok := OwnProviderSourceID(nhàCC); ok {
		legacyFam := "mkp-" + kind
		if mã == "" {
			câu += ` AND (provider = ? OR (provider = ? AND (auth_id = ? OR auth_id LIKE ?)))`
			tham = append(tham, nhàCC, legacyFam, srcID, srcID+":%")
		} else if strings.EqualFold(mã, srcID) {
			câu += ` AND (auth_id = ? OR auth_id LIKE ?) AND (provider = ? OR provider = ?)`
			tham = append(tham, mã, srcID+":bm-%", nhàCC, legacyFam)
		} else {
			câu += ` AND auth_id = ? AND (provider = ? OR provider = ?)`
			tham = append(tham, mã, nhàCC, legacyFam)
		}
	} else if IsLegacyOwnFamily(nhàCC) {
		if mã == "" {
			câu += ` AND (provider = ? OR provider LIKE ?)`
			tham = append(tham, nhàCC, nhàCC+"-%")
		} else {
			câu += ` AND (provider = ? OR provider LIKE ?) AND (auth_id = ? OR auth_id LIKE ?)`
			tham = append(tham, nhàCC, nhàCC+"-%", mã, mã+":%")
		}
	} else {
		câu += ` AND provider = ?`
		tham = append(tham, nhàCC)
		if mã != "" {
			câu += ` AND auth_id = ?`
			tham = append(tham, mã)
		}
	}
	var dùng int64
	if err := db.SQL().QueryRow(câu, tham...).Scan(&dùng); err != nil {
		return 0, fmt.Errorf("đọc phần đã rút từ credential %s (phạm vi %s): %w",
			c.AccountRef, phạmVi, err)
	}
	return dùng, nil
}

// BilledColumn là biểu thức cộng phần ĐÃ TRỪ của một đại lượng trên bảng chốt
// tiền, đọc đúng kết quả lần tính mà gói đã trừ: token đã nhân hệ số, lượt tính
// một lần cho mỗi request, credit là số tiền.
//
// Không lọc loại dòng: dòng hoàn nguyên mang 0 cả ba, còn dòng chiều vào đã xử
// lý thì gói có trừ thật. Bản trước tự cộng total_tokens và COUNT(*) trên dòng
// phục vụ và dòng bị ngắt, nên trần không nhìn thấy hệ số, đếm một request có
// dòng bị ngắt thành hai lượt, và bỏ sót phần chiều vào gói đã trừ.
func BilledColumn(dimension string) string {
	switch dimension {
	case DimensionRequest:
		return "COALESCE(SUM(billed_requests), 0)"
	case DimensionCredit:
		return "COALESCE(SUM(cost_micro), 0)"
	default:
		return "COALESCE(SUM(billed_tokens), 0)"
	}
}

// CredentialHasRoom nói credential còn chỗ dưới trần của gói không.
//
// TRẦN NÀY XẤP XỈ, và nói ra ở đây chứ không để người đọc tự phát hiện: phần
// đã dùng đo từ sổ chốt, mà sổ chốt chỉ ghi SAU khi đã phục vụ. Một loạt
// request đồng thời đều đi qua cổng trước khi lượt đầu tiên chốt, nên gói có
// thể vượt trần của chính nó đúng bằng số lượt đang bay.
//
// Đây KHÔNG phải một chỗ hở mới: trần ở tầng key (BindingUsage) đo theo đúng
// cách ấy và đã chạy như thế từ đầu. Muốn chặt hơn thì phải đếm ở phần giữ
// chỗ, tức đổi trục của bảng holds, và việc đó chưa có số đo nào đòi.
//
// Với trần CHUNG cho cả đợt bán, độ xấp xỉ ấy lớn hơn đúng bằng số người mua
// đang gọi cùng lúc, vì mỗi người là một lượt đang bay. Nói ra để người vận
// hành đặt trần chung thấp hơn quota thật của tài khoản một quãng, thay vì đặt
// sát rồi tưởng hệ sẽ chặn đúng ở con số ấy.
func CredentialHasRoom(db *store.DB, groupID string, c Credential) (bool, error) {
	dùng, err := CredentialUsage(db, groupID, c)
	if err != nil {
		return false, err
	}
	return dùng < c.CapAmount, nil
}
