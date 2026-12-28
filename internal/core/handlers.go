package core

import (
	"encoding/json"
	"fmt"
	"log"

	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/config"
)

// Handlers cài đặt mặt tiếp xúc mà cổng ABI gọi tới.
//
// Nó cố ý KHÔNG nhập gói cổng ABI: gói đó mang cgo, nên nhập nó sẽ kéo cgo vào
// mọi phép kiểm thử của phần lõi. Quan hệ đi một chiều, cổng ABI khai một giao
// diện và kiểu này thoả nó.
type Handlers struct {
	App *App
	// luồng sống theo bản plugin chứ không theo một lần Boot: nhường chỗ cho bản mới thì các
	// luồng combo đang chạy vẫn chạy nốt, chỉ tắt hẳn mới huỷ chúng.
	luồng combo.Streams
}

// New dựng bộ xử lý quanh một App chưa khởi động.
func New() *Handlers { return &Handlers{App: &App{}} }

// envelope là vỏ chung của mọi câu trả lời gửi về máy chủ.
type envelope struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *envelopeError  `json:"error,omitempty"`
}

type envelopeError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	// http_status là tên trường máy chủ đọc. Có nó thì lỗi của plugin tới trình
	// khách mang đúng mã trạng thái; thiếu nó máy chủ chỉ có một câu chữ và
	// mọi lần từ chối đều thành lỗi máy chủ.
	HTTPStatus int `json:"http_status,omitempty"`
}

func ok(result any) ([]byte, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, fmt.Errorf("mã hoá kết quả: %w", err)
	}
	return json.Marshal(envelope{OK: true, Result: raw})
}

func okRaw(result string) ([]byte, error) {
	return json.Marshal(envelope{OK: true, Result: json.RawMessage(result)})
}

func fail(code, message string, status int) []byte {
	raw, _ := json.Marshal(envelope{OK: false,
		Error: &envelopeError{Code: code, Message: message, HTTPStatus: status}})
	return raw
}

// notReady là câu trả lời khi máy chủ gọi trước lúc plugin khởi động xong.
// Nói thẳng ra thay vì trả ok rỗng: ok rỗng làm máy chủ tưởng plugin đã xử lý.
func (h *Handlers) notReady() ([]byte, error) {
	return fail("not_ready", "plugin chưa khởi động xong", 503), nil
}

func (h *Handlers) ready() bool { return h.App != nil && h.App.Ready() }

// Register khởi động plugin và trả bản đăng ký.
func (h *Handlers) Register(payload []byte) ([]byte, error) {
	var req struct {
		SchemaVersion int    `json:"schema_version"`
		ConfigYAML    string `json:"config_yaml"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, fmt.Errorf("đọc thân đăng ký: %w", err)
	}
	if !h.ready() {
		// KHÔNG in nội dung cấu hình: khối ấy mang khoá giải mã mọi key khách
		// hàng, và nhật ký đi thẳng vào journal của hệ.
		cfg, err := config.Parse(req.ConfigYAML)
		if err != nil {
			return nil, fmt.Errorf("đọc cấu hình: %w", err)
		}
		if err := h.App.Boot(cfg); err != nil {
			return nil, fmt.Errorf("khởi động: %w", err)
		}
		h.luồng.Open()
		log.Printf("[mkp] khởi động xong")
	}
	return pluginRegistration()
}

// Reconfigure phải trả lại TRỌN VẸN bản đăng ký.
//
// Đã chứng minh trên máy thật: trả kết quả rỗng làm máy chủ bỏ toàn bộ năng lực
// đã khai, và sau đó không hook nào được gọi nữa.
func (h *Handlers) Reconfigure(payload []byte) ([]byte, error) {
	if h.ready() {
		// Dùng đường CÓ CHỜ, không gọi thẳng phép làm tươi.
		//
		// Máy chủ gọi cấu hình lại ngay sau lần đăng ký đầu, tức vẫn trước khi
		// nó mở cổng nghe. Gọi thẳng ở đó thì lần làm tươi model chắc chắn bị
		// từ chối kết nối, và nhật ký của hai lần triển khai đầu có đúng những
		// dòng như vậy.
		h.App.làmTươi(h.App.đờiNay())
	}
	return h.Register(payload)
}

// Authenticate trả lời máy chủ chuỗi khách gửi có phải key của plugin không.
func (h *Handlers) Authenticate(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{"Authenticated":false}`)
	}
	resp, err := h.App.Authenticate(payload)
	if err != nil {
		log.Printf("[mkp] xác thực: %v", err)
		return okRaw(`{"Authenticated":false}`)
	}
	return ok(resp)
}

// InterceptBefore là cổng DUY NHẤT chặn được một request.
func (h *Handlers) InterceptBefore(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{}`)
	}
	raw, err := h.App.Engine.Admit(payload)
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// InterceptAfter nhớ credential máy chủ đã chọn.
func (h *Handlers) InterceptAfter(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{}`)
	}
	raw, err := h.App.Engine.Picked(payload)
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// StreamChunk nhận từng khung của luồng và chốt tại khung kết thúc.
func (h *Handlers) StreamChunk(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{}`)
	}
	raw, err := h.App.Engine.Chunk(payload)
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// ResponseAfter nhận thân phản hồi đầy đủ của đường không phải luồng.
//
// Hook này mang HAI việc khác nhau, và phần lọc danh sách model đứng trước vì
// nó nhận ra việc của mình bằng một cửa hẹp: một lượt thực thi thật luôn có
// model, còn lượt liệt kê model thì không. Nhường thì đi tiếp đường cũ.
func (h *Handlers) ResponseAfter(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{}`)
	}
	if thân, đãXử := h.App.lọcDanhSáchModel(payload); đãXử {
		return okRaw(string(thân))
	}
	raw, err := h.App.Engine.Body(payload)
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// Complete là lưới đỡ: nó chốt những request mà hai đường trên chưa chốt được.
func (h *Handlers) Complete(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{}`)
	}
	raw, err := h.App.Engine.Complete(payload)
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// Usage nhận bằng chứng từng lượt gọi nhà cung cấp.
func (h *Handlers) Usage(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{}`)
	}
	raw, err := h.App.Engine.Usage(payload)
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// SchedulerPick chọn credential, hoặc từ chối bằng envelope lỗi.
//
// Từ chối PHẢI đi bằng envelope lỗi kèm mã trạng thái. Một câu trả lời rỗng bị
// máy chủ đọc thành "plugin không xử lý", và nó tự chọn credential, tức cổng
// chặn thành vô hiệu.
func (h *Handlers) SchedulerPick(payload []byte) ([]byte, error) {
	if !h.ready() {
		return okRaw(`{"Handled":false}`)
	}
	resp, refusal, err := h.App.Pick(payload)
	if err != nil {
		log.Printf("[mkp] chọn credential: %v", err)
		return okRaw(`{"Handled":false}`)
	}
	if refusal != nil {
		log.Printf("[mkp] từ chối chọn credential: %s", refusal.Code)
		return fail(string(refusal.Code), refusal.Message, refusal.HTTPStatus), nil
	}
	return ok(resp)
}

// ManagementRegister khai các tuyến quản trị với máy chủ.
func (h *Handlers) ManagementRegister() ([]byte, error) {
	if h.App == nil || h.App.Mgmt == nil {
		return h.notReady()
	}
	raw, err := h.App.Mgmt.Registration()
	if err != nil {
		return nil, err
	}
	return okRaw(string(raw))
}

// ManagementHandle điều phối một lời gọi tới tuyến quản trị.
func (h *Handlers) ManagementHandle(payload []byte) ([]byte, error) {
	if h.App == nil || h.App.Mgmt == nil {
		return h.notReady()
	}
	return h.App.Mgmt.Handle(payload)
}

// Quiesce nhường chỗ cho một bản plugin khác sắp nạp vào cùng tiến trình.
//
// CPA cập nhật plugin ngay lúc đang chạy: gọi plugin.quiesce ở bản cũ, nạp bản
// mới, và chỉ tắt hẳn bản cũ khi chính CPA tắt. Không trả lời lời gọi này thì bản
// cũ giữ cổng người dùng, bot Telegram và tệp dữ liệu tới lúc ấy: khách vẫn dùng
// mã cũ, còn bản mới không mở được cổng.
//
// Nạp bản mới không xong thì CPA gọi plugin.reconfigure ở bản này, và Register
// khởi động lại nó từ đầu.
func (h *Handlers) Quiesce() ([]byte, error) {
	log.Printf("[mkp] nhường chỗ cho bản plugin khác")
	if err := h.Close(); err != nil {
		return nil, fmt.Errorf("nhường chỗ: %w", err)
	}
	return okRaw(`{}`)
}

// Shutdown tắt hẳn bản plugin này: huỷ các luồng combo đang chạy, rồi đóng.
func (h *Handlers) Shutdown() error {
	if !h.luồng.Shutdown(chờLuồngCombo) {
		log.Printf("[mkp] tắt plugin khi còn luồng combo chưa dừng sau %s", chờLuồngCombo)
	}
	return h.Close()
}

// Close đóng plugin.
func (h *Handlers) Close() error {
	if h.App == nil {
		return nil
	}
	return h.App.Close()
}
