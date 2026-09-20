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
	CreatedAt      int64  `json:"created_at"`
}

// ValidateCredentials canh HÌNH DẠNG của tập credential một gói khai.
//
// Nó KHÔNG hỏi credential có thật trên máy chủ hay không. Phép hỏi ấy cần danh
// mục credential, mà danh mục nằm ở bậc cao hơn gói này, nên nó thuộc về tuyến
// quản trị — nơi nhập được cả hai. Chia như vậy để phép canh hình dạng chạy
// được ở mọi chỗ, kể cả trong một giao dịch không có mạng.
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
// mã credential của máy này CÓ chứa dấu hai chấm ("claude:apikey:fd74e9378020"
// là MỘT mã), nên mục đầy đủ là "claude:claude:apikey:fd74e9378020" với bốn
// đoạn. Tách ở dấu cuối, hay tách rồi đếm số đoạn, đều cho ra mã sai.
func SplitRef(ref string) (string, string) {
	ref = strings.TrimSpace(ref)
	if i := strings.Index(ref, ":"); i > 0 {
		return strings.TrimSpace(ref[:i]), strings.TrimSpace(ref[i+1:])
	}
	return ref, ""
}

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
	}
	return nil
}

const credentialColumns = `package_id, account_ref, cap_dimension, cap_amount,
	cap_window_hours, created_at`

func scanCredential(row interface{ Scan(...any) error }) (Credential, error) {
	var c Credential
	if errScan := row.Scan(&c.PackageID, &c.AccountRef, &c.CapDimension,
		&c.CapAmount, &c.CapWindowHours, &c.CreatedAt); errScan != nil {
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
	if packageID == "" {
		return fmt.Errorf("thay tập credential: thiếu mã gói")
	}
	if errValid := ValidateCredentials(creds); errValid != nil {
		return errValid
	}
	now := store.Now()
	return db.Tx(func(tx *sql.Tx) error {
		if _, errExec := tx.Exec(
			`DELETE FROM package_credentials WHERE package_id = ?`, packageID); errExec != nil {
			return fmt.Errorf("dọn tập credential cũ: %w", errExec)
		}
		for _, c := range creds {
			if _, errExec := tx.Exec(`INSERT INTO package_credentials
				(package_id, account_ref, cap_dimension, cap_amount, cap_window_hours, created_at)
				VALUES (?, ?, ?, ?, ?, ?)`,
				packageID, strings.TrimSpace(c.AccountRef), c.CapDimension,
				c.CapAmount, c.CapWindowHours, now); errExec != nil {
				return fmt.Errorf("thêm credential vào gói: %w", errExec)
			}
		}
		return nil
	})
}
