package core

import (
	"encoding/json"
	"log"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/request"
)

// Lọc danh sách model BẰNG HOOK SẴN CÓ CỦA MÁY CHỦ, không cần bản vá nào.
//
// VÌ SAO BẢN NÀY THAY CHO HOOK model.visible. Bản trước vá thẳng vào mã nguồn
// máy chủ để thêm hook `model.visible`. Bản vá ấy đúng về kỹ thuật nhưng sai về
// lựa chọn: yêu cầu là hạn chế tối đa động chạm vào mã nguồn CPA, và
// `response.intercept_after` mà máy chủ ĐÃ CÓ làm được đúng việc này.
//
// Lý lẽ duy nhất từng dùng để biện hộ cho bản vá là cổng gemini nhận khoá ở
// dạng `?key=` trong chuỗi truy vấn, chỗ không có header nào để đọc. Số đo
// trên một tháng nhật ký thật: dạng ấy xuất hiện ĐÚNG 0 LẦN, trong khi
// `/v1/models` có 6.942 lần và `/v1beta/models` có 10 lần, tất cả bằng header.
// Bỏ một bản vá phải rebase sau mỗi bản mới của upstream, để đổi lấy việc
// không lọc một lối chưa ai đi, là đổi đúng chiều.
//
// Cổng chặn lúc GỌI không hề mất: `request.Admit` vẫn canh danh sách cho phép,
// nên một key gọi model ngoài danh sách vẫn bị chặn. Phần này chỉ lo việc key
// đó KHÔNG NHÌN THẤY model nó không được gọi.
//
// BỐN ĐIỀU ĐÃ ĐO TRÊN BẢN CHẠY THẬT ngày 2026-09-18, vì cả bốn đều là giả định
// nếu không đo:
//
//  1. Hook nhận đủ thân danh sách model ở cả ba định dạng: `openai`, `claude`
//     và `gemini`, cộng thân riêng của trình khách Codex (1,96 MB).
//  2. Máy chủ đặt hai TÊN KHÁC NHAU cho cùng một thứ: hook request dùng
//     `Headers`, hook response dùng `RequestHeaders`. Bản đầu đọc trượt nên
//     bản đồ tiêu đề luôn rỗng.
//  3. `RequestHeaders` là header GỐC của client, không phải header đã viết lại
//     để gửi lên nhà cung cấp, nên chuỗi key của người gọi còn nguyên trong đó.
//     Ba dạng thấy được: `Authorization`, `X-Api-Key`, `X-Goog-Api-Key`, đúng
//     ba dạng `extractKey` đã xử lý.
//  4. Hook này KHÔNG chạy `request.intercept_before`, và `Engine.Body` trả
//     `noChange` khi mã request không có trong bộ nhớ, nên một lượt liệt kê
//     model không sinh ra hàng request rỗng nào trong sổ.

// danhSáchModelOut là câu trả lời của hook, khớp pluginapi.ResponseInterceptResponse.
//
// Trường Body là []byte nên json gói nó thành base64, đúng thứ bên kia mong
// đợi. Đừng tự dựng chuỗi JSON cho nó.
type danhSáchModelOut struct {
	Body []byte `json:"Body"`
}

// lọcDanhSáchModel trả về (thân trả lời, đã xử lý).
//
// đã xử lý = false ở MỌI đường không chắc chắn, và nơi gọi khi đó đi tiếp
// đường cũ. Danh sách đầy đủ những đường nhường:
//
//   - Không phải lượt liệt kê model.
//   - Không đọc được chuỗi key của người gọi từ header.
//   - Không tra ra key, hoặc lỗi đọc cơ sở dữ liệu.
//   - Key không khai danh sách model, tức được dùng tất cả.
//   - Thân không phải hình dạng danh sách model nào đã biết.
//   - Lọc xong không bỏ được model nào.
//
// Cửa quan trọng nhất là cửa thứ hai: KHÔNG NHẬN RA NGƯỜI GỌI THÌ KHÔNG LỌC.
// Lọc sạch khi không biết người gọi là chặn oan mọi trình khách, còn nhường là
// trả về đúng cái máy chủ vẫn trả về từ trước tới giờ.
func (a *App) lọcDanhSáchModel(payload []byte) ([]byte, bool) {
	if a.DB == nil {
		return nil, false
	}
	var in request.InterceptPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, false
	}
	// Một lượt thực thi thật LUÔN có model. Cửa này là thứ giữ cho phần dưới
	// không bao giờ đụng vào thân phản hồi của một request thường.
	if in.Model != "" || in.RequestedModel != "" {
		return nil, false
	}
	plaintext := extractKey(in.RequestHeaders, nil)
	if plaintext == "" {
		return nil, false
	}
	key, errKey := keys.ByHash(a.DB, crypto.HashKey(plaintext))
	if errKey != nil {
		if !isNotFound(errKey) {
			log.Printf("[mkp] lọc danh sách model: %v", errKey)
		}
		return nil, false
	}
	if len(key.AllowedModels) == 0 {
		return nil, false
	}

	thân, đổi := lọcThânDanhSách(in.Body, key)
	if !đổi {
		return nil, false
	}
	ra, errMarshal := json.Marshal(danhSáchModelOut{Body: thân})
	if errMarshal != nil {
		log.Printf("[mkp] lọc danh sách model, gói lại thân: %v", errMarshal)
		return nil, false
	}
	return ra, true
}

// khoáMảngModel là những khoá cấp cao mà máy chủ đặt mảng model vào.
//
// Đo trên bản chạy thật: cổng openai và cổng anthropic dùng "data"; cổng gemini
// và thân riêng của trình khách Codex dùng "models". Không có dạng thứ ba.
var khoáMảngModel = []string{"data", "models"}

// lọcThânDanhSách giữ lại những phần tử mà key được phép thấy.
//
// Giải và gói lại theo json.RawMessage chứ không theo một khuôn cứng: thân của
// máy chủ mang rất nhiều trường riêng của từng cổng, và một khuôn cứng sẽ đánh
// rơi hết những trường nó không khai. Phần tử nào KHÔNG đọc ra được tên thì
// GIỮ LẠI, vì không đọc ra tên là chuyện của hình dạng thân, không phải bằng
// chứng rằng key không được thấy nó.
func lọcThânDanhSách(thân []byte, key keys.Key) ([]byte, bool) {
	var gốc map[string]json.RawMessage
	if err := json.Unmarshal(thân, &gốc); err != nil {
		return nil, false
	}
	for _, khoá := range khoáMảngModel {
		thô, có := gốc[khoá]
		if !có {
			continue
		}
		var mục []json.RawMessage
		if err := json.Unmarshal(thô, &mục); err != nil || len(mục) == 0 {
			continue
		}
		pk := policy.Key{ID: key.ID, AllowedModels: key.AllowedModels}
		giữ := make([]json.RawMessage, 0, len(mục))
		for _, m := range mục {
			tên := tênModel(m)
			if tên == "" || len(policy.AllowedModels(pk, []string{matchName(tên)})) == 1 {
				giữ = append(giữ, m)
			}
		}
		if len(giữ) == len(mục) {
			return nil, false
		}
		mớiThô, errMảng := json.Marshal(giữ)
		if errMảng != nil {
			return nil, false
		}
		gốc[khoá] = mớiThô
		ra, errRa := json.Marshal(gốc)
		if errRa != nil {
			return nil, false
		}
		return ra, true
	}
	return nil, false
}

// tênModel đọc tên của một phần tử, thử "id", rồi "name", rồi "slug".
//
// Ba trường vì ba hình dạng đã ĐO trên bản chạy thật:
//
//   - "id": cổng openai và cổng anthropic.
//   - "name": cổng gemini, dạng "models/<tên>", và matchName cắt tiền tố ấy.
//   - "slug": thân riêng của trình khách Codex, tức đường
//     /v1/models?client_version=. Phần tử của nó KHÔNG có "id" cũng không có
//     "name"; nó có "slug" ("gpt-6-astra") kèm "display_name" ("GPT 6.0
//     Astra"). Thiếu trường này thì riêng trình khách Codex thấy đủ 42 model,
//     và đó là 276 lượt trong một tháng nhật ký, không phải một lối vắng.
func tênModel(mục json.RawMessage) string {
	var m struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Slug string `json:"slug"`
	}
	if err := json.Unmarshal(mục, &m); err != nil {
		return ""
	}
	for _, v := range []string{m.ID, m.Name, m.Slug} {
		if tên := strings.TrimSpace(v); tên != "" {
			return tên
		}
	}
	return ""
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
