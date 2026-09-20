package request

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
)

// ScopeHeader mang phạm vi gói của một request từ cổng nhận sang cổng chọn
// credential.
//
// VÌ SAO PHẢI ĐI BẰNG TIÊU ĐỀ. Hai quyết định của một request nằm ở hai hook
// không biết nhau. Cổng nhận (request.intercept_before) chọn gói nào trả tiền
// và giữ chỗ hạn mức; cổng chọn credential (scheduler.pick) chọn credential
// phục vụ. Thân hook pick KHÔNG mang mã request, và nó là hook duy nhất không
// được cấp mã gọi lại, nên không có đường nào tra ngược về hàng giữ chỗ.
//
// Nhưng câu trả lời của cổng nhận ĐƯỢC PHÉP thêm tiêu đề, và máy chủ đưa trọn
// bộ tiêu đề ấy sang cổng chọn credential. Đã đo trên mã máy chủ:
// applyRequestInterceptorsBeforeAuth là MỘT hàm dùng chung, gọi từ sáu chỗ phủ
// cả đường luồng lẫn đường không luồng, và nó kết bằng phép ghi tiêu đề đã
// trộn vào tuỳ chọn của request; khối tuỳ chọn ấy được sao NGUYÊN VẸN sang thân
// hook pick. Không phải sửa một dòng nào của máy chủ.
const ScopeHeader = "X-Mkp-Scope"

// scopeKey là khoá ký vé phạm vi, SINH MỚI MỖI LẦN TIẾN TRÌNH CHẠY.
//
// Vé không cần sống qua lần khởi động lại: nó chỉ có nghĩa trong đúng một
// request đang chạy, và request đang chạy chết theo tiến trình. Sinh tại đây
// vì thế tốt hơn dùng khoá mã hoá của plugin: không trộn hai mục đích vào một
// khoá, và không phụ thuộc việc người vận hành đã khai khoá hay chưa.
//
// Không đọc được nguồn ngẫu nhiên thì khoá là nil, BuildScope trả chuỗi rỗng,
// và cổng chọn credential lùi về hành vi cũ. Chiều an toàn: thà không có phạm
// vi còn hơn có một vé không ký được.
var scopeKey = sinhKhoáPhạmVi()

func sinhKhoáPhạmVi() []byte {
	k := make([]byte, 32)
	if _, err := rand.Read(k); err != nil {
		logf("không sinh được khoá ký phạm vi gói: %v", err)
		return nil
	}
	return k
}

// Scope là phạm vi gói của một request: gói nào trả tiền, và gói ấy cho phép
// những credential nào.
//
// Refs dùng đúng hai hình dạng mà cột danh sách nhà cung cấp của key đang
// dùng: tên nhà cung cấp trần là cả nhà cung cấp, còn "<nhà cung cấp>:<mã>" là
// đúng một credential. Giữ cùng hình dạng để hai lớp không phải dịch qua lại.
type Scope struct {
	RequestID string
	GroupID   string
	Refs      []string
}

// Hai dấu tách là ký tự điều khiển, không phải dấu câu: mã request, mã nhóm và
// mã credential đều do hệ sinh, nhưng dấu tách phải là thứ không bao giờ xuất
// hiện trong chúng, và kiểm điều đó rẻ hơn là thoát chuỗi.
const (
	scopeSep    = "\x1f"
	scopeRefSep = "\x1e"
)

// BuildScope dựng vé phạm vi đã ký. Chuỗi rỗng nghĩa là không ký được, và
// người gọi bỏ tiêu đề đi chứ không gửi vé trần.
func BuildScope(s Scope) string {
	if len(scopeKey) == 0 {
		return ""
	}
	if strings.Contains(s.RequestID, scopeSep) || strings.Contains(s.GroupID, scopeSep) {
		logf("mã request hoặc mã nhóm chứa dấu tách, bỏ vé phạm vi")
		return ""
	}
	for _, ref := range s.Refs {
		if strings.ContainsAny(ref, scopeSep+scopeRefSep) {
			logf("mã credential chứa dấu tách, bỏ vé phạm vi")
			return ""
		}
	}
	thân := s.RequestID + scopeSep + s.GroupID + scopeSep + strings.Join(s.Refs, scopeRefSep)
	mac := hmac.New(sha256.New, scopeKey)
	mac.Write([]byte(thân))
	enc := base64.RawURLEncoding
	return enc.EncodeToString([]byte(thân)) + "." + enc.EncodeToString(mac.Sum(nil))
}

// ParseScope đọc và XÁC MINH vé phạm vi trong tiêu đề.
//
// VÌ SAO PHẢI XÁC MINH. Client gửi được một tiêu đề cùng tên. Với request mang
// key của plugin thì cổng nhận luôn ghi đè giá trị ấy — máy chủ trộn tiêu đề
// bằng phép xoá-rồi-thêm theo từng khoá, nên giá trị của plugin thắng. Nhưng
// request KHÔNG mang key của plugin thì cổng nhận không đụng tới, và giá trị
// của client đi nguyên sang cổng chọn credential. Vé có chữ ký vì thế là thứ
// duy nhất phân biệt được "cổng nhận đã quyết" với "client tự khai".
func ParseScope(headers map[string][]string) (Scope, bool) {
	if len(scopeKey) == 0 {
		return Scope{}, false
	}
	raw := scopeHeaderValue(headers)
	if raw == "" {
		return Scope{}, false
	}
	dấu := strings.IndexByte(raw, '.')
	if dấu <= 0 || dấu == len(raw)-1 {
		return Scope{}, false
	}
	// Strict() CHỨ KHÔNG phải bộ giải mã mặc định, và đây là một phép chặn.
	//
	// Chữ ký HMAC-SHA256 dài 32 byte, tức 256 bit, mã hoá thành 43 ký tự
	// base64 không đệm là 258 bit. Hai bit cuối là BIT DƯ, và bộ giải mã mặc
	// định của Go lặng lẽ bỏ chúng. Đo được: một chữ ký có ký tự cuối 'A' đổi
	// thành 'B' giải mã ra ĐÚNG 32 byte cũ, nên vé sửa rồi vẫn qua hmac.Equal.
	//
	// Một vé có bit dư khác 0 không bao giờ do BuildScope sinh ra, nên nó là
	// một vé đã bị ai đó chạm vào. Strict() từ chối nó ngay ở bước giải mã.
	enc := base64.RawURLEncoding.Strict()
	thân, errThân := enc.DecodeString(raw[:dấu])
	if errThân != nil {
		return Scope{}, false
	}
	gửi, errMac := enc.DecodeString(raw[dấu+1:])
	if errMac != nil {
		return Scope{}, false
	}
	mac := hmac.New(sha256.New, scopeKey)
	mac.Write(thân)
	// hmac.Equal chứ không phải so bằng ==: so chuỗi thường thoát sớm ở byte
	// đầu khác nhau, và thời gian thoát là một kênh rò.
	if !hmac.Equal(gửi, mac.Sum(nil)) {
		return Scope{}, false
	}
	phần := strings.Split(string(thân), scopeSep)
	if len(phần) != 3 {
		return Scope{}, false
	}
	out := Scope{RequestID: phần[0], GroupID: phần[1]}
	if phần[2] != "" {
		out.Refs = strings.Split(phần[2], scopeRefSep)
	}
	return out, true
}

// scopeHeaderValue đọc tiêu đề không phân biệt chữ hoa, vì máy chủ chuẩn hoá
// tên tiêu đề theo khuôn của Go còn plugin nhận một map trần.
func scopeHeaderValue(headers map[string][]string) string {
	for k, v := range headers {
		if strings.EqualFold(k, ScopeHeader) && len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
	}
	return ""
}

// scopeResponse là câu trả lời của cổng nhận khi có phạm vi để gửi đi.
//
// Chỉ khai Headers với ĐÚNG một tiêu đề. Máy chủ khởi bộ tiêu đề từ trọn bộ
// tiêu đề đến rồi trộn khối này vào, nên một khoá ở đây KHÔNG xoá những khoá
// khác — đã đo trên mã máy chủ. Nhưng đừng đổi nó thành bộ tiêu đề đầy đủ:
// hàm chốt của máy chủ THAY TRỌN BỘ bằng thứ nó nhận được, và trả về một bộ
// thiếu là xoá cả tiêu đề xác thực của request.
func scopeResponse(s Scope) ([]byte, error) {
	vé := BuildScope(s)
	if vé == "" {
		return noChange, nil
	}
	return json.Marshal(map[string]any{
		"Headers": map[string][]string{ScopeHeader: {vé}},
	})
}
