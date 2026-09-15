package core

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// ------------------------------------------------- lọc danh sách model

// visibilityRequest là thân hook model.visible.
//
// Tên trường phải khớp từng chữ với pluginapi.ModelVisibilityRequest bên máy
// chủ, vì bên đó không gắn thẻ json nào: tên Go chính là tên trên dây.
type visibilityRequest struct {
	Principal string            `json:"Principal"`
	Provider  string            `json:"Provider"`
	Metadata  map[string]string `json:"Metadata"`
	Handler   string            `json:"Handler"`
	Models    []string          `json:"Models"`
}

type visibilityResponse struct {
	// Handled false nghĩa là plugin không có ý kiến, máy chủ giữ nguyên danh
	// sách. Đây là câu trả lời cho MỌI đường lỗi, vì một cổng liệt kê model
	// không được rỗng đi chỉ vì plugin đọc cơ sở dữ liệu hỏng.
	Handled bool     `json:"Handled"`
	Models  []string `json:"Models"`
}

// VisibleModels lọc danh sách model máy chủ sắp trả về theo danh sách cho phép
// của key đang gọi.
//
// VÌ SAO CẦN. Cổng chặn ở request.Admit đã canh đúng danh sách cho phép, nhưng
// nó chỉ canh lúc GỌI. Cổng liệt kê model của máy chủ tra danh mục theo kiểu
// handler chứ không theo người gọi, nên một key chỉ được 5 model vẫn liệt kê ra
// toàn bộ danh mục: trình khách chọn model từ danh sách đó rồi hỏng ở phần lớn
// lựa chọn, và bản thân danh sách là một lần rò rỉ. Hook model.visible của máy
// chủ là đường duy nhất sửa được chuyện này, và đây là phía plugin của nó.
func (a *App) VisibleModels(payload []byte) (visibilityResponse, error) {
	if a.DB == nil {
		return visibilityResponse{}, nil
	}
	var req visibilityRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return visibilityResponse{}, nil
	}
	if req.Principal == "" || len(req.Models) == 0 {
		return visibilityResponse{}, nil
	}
	// Principal là mã key, do chính Authenticate đặt. Một nhà cung cấp danh
	// tính khác đặt chuỗi khác thì tra không ra và plugin im lặng nhường.
	key, err := keys.ByID(a.DB, req.Principal)
	if err != nil {
		if !isNotFound(err) {
			log.Printf("[mkp] lọc danh sách model: %v", err)
		}
		return visibilityResponse{}, nil
	}
	if len(key.AllowedModels) == 0 {
		// Danh sách rỗng là cho tất cả, đúng ngữ nghĩa của cổng chặn. Trả
		// không có ý kiến thay vì trả lại nguyên danh sách: cùng kết quả, mà
		// máy chủ khỏi phải đi lại toàn bộ danh mục.
		return visibilityResponse{}, nil
	}

	pk := policy.Key{ID: key.ID, AllowedModels: key.AllowedModels}
	out := make([]string, 0, len(req.Models))
	for _, name := range req.Models {
		if len(policy.AllowedModels(pk, []string{matchName(name)})) == 1 {
			// Trả lại TÊN GỐC chứ không phải tên đã chuẩn hoá: máy chủ đối
			// chiếu danh sách trả về với chính các mã nó vừa gửi đi.
			out = append(out, name)
		}
	}
	return visibilityResponse{Handled: true, Models: out}, nil
}

// matchName đưa một mã model của máy chủ về đúng dạng danh sách cho phép được
// viết ra.
//
// Hai phép chuẩn hoá, cả hai đều bắt buộc:
//
// Giải nguỵ trang, vì cùng lý do đã ghi ở request.Uncloak: danh sách cho phép
// khớp wildcard hậu tố trên tên thô, nên một key khai ["claude-*"] sẽ thấy MỌI
// model qua tên nguỵ trang của chúng.
//
// Bỏ tiền tố "models/", vì cổng Gemini đặt mã dưới dạng "models/gemini-2.5-pro"
// trong khi người vận hành gõ "gemini-*". Thiếu phép này thì mọi key có danh
// sách cho phép nhìn thấy danh mục Gemini rỗng.
func matchName(model string) string {
	plain, _ := request.Uncloak(strings.TrimPrefix(model, "models/"))
	return plain
}
