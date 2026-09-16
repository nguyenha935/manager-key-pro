package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// claudeProbe hỏi hạn mức của một credential Claude OAuth.
//
// CHƯA KIỂM CHỨNG TRÊN CREDENTIAL THẬT. Máy này không có credential Claude
// OAuth nào: mười sáu hàng mang tên nhà cung cấp "claude" đều là api-key trỏ
// vào reseller, khai trong config.yaml, và máy chủ không liệt kê chúng nên
// không lấy được tệp xác thực. Đường gọi và tên trường dưới đây chép từ
// OmniRoute (open-sse/services/usage/claude.ts), nơi chúng đã đo trên
// credential thật của họ. PHẢI gọi thật một lần rồi mới tin, đúng cách ba probe
// kia đã làm: cả ba đều có chỗ khác với điều em đoán, và chỗ ấy chỉ lộ ra khi
// gọi thật.
//
// UTILIZATION LÀ PHẦN TRĂM ĐÃ DÙNG, không phải phần trăm còn lại, và đây là cái
// bẫy lớn nhất của probe này. Nó NGƯỢC với remainingFraction của antigravity.
// OmniRoute ghi rõ họ đã sửa vì một báo lỗi của người dùng: Claude.ai hiện 87
// phần trăm đã dùng, nên màn hình phải hiện 13 phần trăm còn lại. Đọc ngược là
// một credential vừa cạn trông như vừa mới tinh.
type claudeProbe struct{}

func init() { Register("claude", "", claudeProbe{}) }

// NeedsOAuth: Đường /api/oauth/usage đòi access token OAuth. Đây là probe mà số đo
// buộc phải khai điều này: cả 17 hàng claude trên máy này là api-key, nên
// không hàng nào dò được, và màn hình phải nói thế.
func (claudeProbe) NeedsOAuth() bool { return true }

func (claudeProbe) Kind() string { return "probe:claude" }

// Cadence ngắn vì bể ngắn nhất là cửa sổ 5 giờ.
func (claudeProbe) Cadence() Cadence { return CadenceShort }

const (
	claudeUsageURL = "https://api.anthropic.com/api/oauth/usage"
	// claudeOAuthBeta là cờ beta endpoint này đòi. Thiếu nó là 4xx.
	claudeOAuthBeta = "oauth-2025-04-20"
	// claudeUserAgent: endpoint này là đường của Claude Code, không phải đường
	// /v1/messages, và nó nhận dạng client qua User-Agent. Con số phiên bản ở
	// đây là con số PHẢI đối chiếu lại khi gọi thật lần đầu.
	claudeUserAgent = "claude-code/1.0.0"
)

type claudeCred struct {
	AccessTokenSnake string `json:"access_token"`
	AccessTokenCamel string `json:"accessToken"`
}

// Phản hồi có ba nhóm bể: five_hour, seven_day, và các khoá
// seven_day_<tên nội bộ> cho từng model. Nhóm thứ ba là map động nên cả phản
// hồi phải đọc bằng map, không bằng struct.
//
// claudeWindow là một bể. Utilization là con trỏ để phân biệt "khai 0" với
// "không khai", đúng luật của cả gói này.
type claudeWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    any      `json:"resets_at"`
}

func (claudeProbe) Probe(ctx context.Context, h Host, cred Credential, now int64) ([]Observation, error) {
	var cc claudeCred
	if err := json.Unmarshal(cred.JSON, &cc); err != nil {
		return nil, fmt.Errorf("đọc tệp xác thực claude: %w", err)
	}
	token := firstNonEmpty(cc.AccessTokenSnake, cc.AccessTokenCamel)
	if token == "" {
		// Credential api-key không có access token, và đó KHÔNG phải lỗi: nó
		// chỉ đơn giản không dò được bằng đường này.
		none := NoReading(DimPercent)
		none.AuthID = cred.AuthID
		none.Source = claudeProbe{}.Kind()
		return []Observation{none}, nil
	}
	resp, errDo := h.HTTPDo(ctx, HTTPRequest{
		Method: "GET", URL: claudeUsageURL,
		Headers: map[string][]string{
			"Authorization":  {"Bearer " + token},
			"Accept":         {"application/json"},
			"Content-Type":   {"application/json"},
			"User-Agent":     {claudeUserAgent},
			"anthropic-beta": {claudeOAuthBeta},
		},
	})
	if errDo != nil {
		return nil, fmt.Errorf("gọi hạn mức claude: %w", errDo)
	}
	// 429 của endpoint hạn mức KHÔNG nói gì về hạn mức trò chuyện: OmniRoute
	// ghi rõ hai đường bị chặn riêng, và họ hạ một khoảng nghỉ riêng cho đường
	// hạn mức. Ở đây sàn ba mươi giây của DueForProbe đã lo việc ấy, nên chỉ
	// cần không biến nó thành một con số hạn mức.
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hạn mức claude trả %d", resp.StatusCode)
	}

	// Đọc hai lần: một lần vào struct cho các trường cố định, một lần vào map
	// cho các bể theo model có tên động.
	var thô map[string]json.RawMessage
	if err := json.Unmarshal(resp.Body, &thô); err != nil {
		return nil, fmt.Errorf("đọc phản hồi hạn mức claude: %w", err)
	}

	out := make([]Observation, 0, 4)
	thêm := func(scope string, raw json.RawMessage) {
		var w claudeWindow
		if err := json.Unmarshal(raw, &w); err != nil {
			return
		}
		if w.Utilization == nil {
			// Không khai thì KHÔNG ghi thành 0 phần trăm.
			return
		}
		// Utilization là phần trăm ĐÃ DÙNG, nên phần còn lại là 100 trừ đi.
		o := FromRemainingPercent(100-*w.Utilization, DimPercent)
		o.AuthID = cred.AuthID
		o.Scope = scope
		o.Source = claudeProbe{}.Kind()
		o.ResetAt = resetAny(w.ResetsAt)
		out = append(out, o)
	}

	if raw, ok := thô["five_hour"]; ok {
		thêm("five_hour", raw)
	}
	if raw, ok := thô["seven_day"]; ok {
		thêm("seven_day", raw)
	}
	// Bể riêng theo model: khoá dạng seven_day_<tên nội bộ>. Giữ nguyên tên nhà
	// cung cấp đặt, không dịch: một bảng dịch tên nội bộ sẽ lạc hậu ngay khi họ
	// thêm model, và tên thô vẫn nói đủ cho người vận hành.
	for khoá, raw := range thô {
		if strings.HasPrefix(khoá, "seven_day_") && khoá != "seven_day" {
			thêm(khoá, raw)
		}
	}
	if len(out) == 0 {
		none := NoReading(DimPercent)
		none.AuthID = cred.AuthID
		none.Source = claudeProbe{}.Kind()
		return []Observation{none}, nil
	}
	return out, nil
}

// resetAny đọc mốc làm mới về dạng chuỗi hoặc dạng số, vì hai nhà cung cấp đã
// gặp thật dùng hai dạng khác nhau cho cùng một ý.
func resetAny(raw any) int64 {
	switch v := raw.(type) {
	case string:
		return ParseResetTime(v)
	case float64:
		if v <= 0 {
			return 0
		}
		if v < 1e12 {
			return int64(v * 1000)
		}
		return int64(v)
	}
	return 0
}
