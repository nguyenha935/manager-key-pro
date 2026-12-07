package catalog

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Máy chủ giữ credential dạng OAuth thành các tệp JSON trong thư mục xác thực,
// không nằm trong config.yaml: antigravity, claude oauth, codex, gemini-cli và
// những cái khác. Bản trước chỉ đọc config.yaml, nên người vận hành thêm bốn
// tài khoản antigravity thấy danh sách nhà cung cấp trống và bộ chọn model
// không có gì ngoài hai khối api-key của claude — tài khoản có thật, máy chủ
// đang phục vụ chúng, và plugin không biết chúng tồn tại.
//
// ĐỊNH DANH phải đúng cái máy chủ dùng, nếu không ràng buộc không khớp gì cả:
// máy chủ lấy ĐƯỜNG DẪN TƯƠNG ĐỐI so với thư mục xác thực làm định danh, ví dụ
// "antigravity-someone@example.com.json". Không phải băm — băm chỉ dành cho
// credential dạng api-key, thứ buộc phải suy định danh từ chính bí mật của nó.
//
// Không đọc gì bí mật ra khỏi các tệp này. access_token và refresh_token nằm
// trong đó và cố ý không bao giờ được chạm tới: chỉ dùng type, email, disabled
// và tên tệp.

// authFileMeta là phần của một tệp xác thực mà phép nhập này nhìn tới. Các
// trường chứa token cố ý VẮNG MẶT: một cấu trúc không giữ nổi bí mật thì không
// làm rò được bí mật.
type authFileMeta struct {
	Type     string `json:"type"`
	Email    string `json:"email"`
	Disabled bool   `json:"disabled"`
	// Expired là chuỗi thời gian trong tệp thật ("2026-08-22T20:56:08+07:00")
	// và là giá trị luận lý trong vài tệp cũ. Khai nó bằng một kiểu cụ thể làm
	// CẢ đối tượng phân tích hỏng, và điều đó từng lặng lẽ làm rơi mọi
	// credential.
	Expired json.RawMessage `json:"expired"`
}

// expiredFlag đọc hai hình dạng của trường expired: một giá trị luận lý, hoặc
// một mốc thời gian. Mốc thời gian KHÔNG có nghĩa "đã hết hạn ngay bây giờ" —
// máy chủ tự làm mới chúng — nên chỉ giá trị true tường minh mới được tính.
func (m authFileMeta) expiredFlag() bool {
	if len(m.Expired) == 0 {
		return false
	}
	var asBool bool
	if json.Unmarshal(m.Expired, &asBool) == nil {
		return asBool
	}
	return false
}

// DefaultAuthDirs liệt kê chỗ máy chủ có thể giữ credential dạng tệp.
//
// Máy chủ để trạng thái cạnh config.yaml trong bố cục thường gặp; thư mục
// .cli-proxy-api bên cạnh là bố cục của bản cài tách hai chỗ. Phải quét CẢ HAI
// trong cùng một lần: phép dọn kết luận theo "không thư mục nào còn chứa", nên
// quét thiếu một thư mục là đánh dấu chết oan hàng của thư mục đó.
func DefaultAuthDirs(hostConfigPath string) []string {
	base := filepath.Dir(hostConfigPath)
	return []string{
		base,
		filepath.Clean(filepath.Join(base, "..", ".cli-proxy-api")),
	}
}

// importFromAuthDir đọc một thư mục và trả về các credential tìm được.
//
// Thư mục KHÔNG TỒN TẠI không phải lỗi: bản cài chỉ dùng api-key không có thư
// mục xác thực nào. Mọi lỗi đọc khác ĐƯỢC trả ra, kể cả lỗi của từng tệp: bản
// trước chỉ ghi một dòng nhật ký rồi đi tiếp, nên một tệp mất quyền đọc trông
// y hệt một tệp không phải credential, và phép dọn sau đó đánh dấu chết một
// tài khoản vẫn đang phục vụ.
func importFromAuthDir(dir string) ([]account, error) {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return nil, nil
	}
	entries, errRead := os.ReadDir(dir)
	if errRead != nil {
		if os.IsNotExist(errRead) {
			return nil, nil
		}
		return nil, fmt.Errorf("đọc thư mục: %w", errRead)
	}

	out := make([]account, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		raw, errFile := os.ReadFile(filepath.Join(dir, entry.Name()))
		if errFile != nil {
			return nil, fmt.Errorf("đọc %s: %w", entry.Name(), errFile)
		}
		var meta authFileMeta
		if errParse := json.Unmarshal(raw, &meta); errParse != nil {
			// Không phải mọi tệp .json trong đó đều là tệp xác thực; bộ nhớ
			// đệm trạng thái cũng nằm cùng chỗ. Tệp không phân tích được đơn
			// giản là không phải credential.
			continue
		}
		provider := strings.ToLower(strings.TrimSpace(meta.Type))
		if provider == "" || provider == "unknown" {
			continue
		}
		// Máy chủ đổi tên kiểu "gemini" trần thành gemini-cli khi tổng hợp, nên
		// danh mục phải nói cùng một tên hoặc bộ lọc nhà cung cấp không bao giờ
		// khớp.
		if provider == "gemini" {
			provider = "gemini-cli"
		}
		status := "active"
		switch {
		case meta.Disabled:
			status = "disabled"
		case meta.expiredFlag():
			status = "expired"
		}
		out = append(out, account{
			ID:       entry.Name(),
			Provider: provider,
			Kind:     "oauth",
			Label:    strings.TrimSpace(meta.Email),
			Status:   status,
			Disabled: meta.Disabled,
			Source:   SourceAuthDir,
		})
	}
	return out, nil
}
