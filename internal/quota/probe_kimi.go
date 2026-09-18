package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// kimiProbe hỏi hạn mức của một credential Kimi Coding.
//
// CHƯA KIỂM CHỨNG TRÊN CREDENTIAL THẬT. Máy này không có credential kimi nào.
// Đường gọi và tên trường chép từ OmniRoute (open-sse/services/usage/kimi.ts),
// nơi họ ghi là đã đo trực tiếp: endpoint /usages nhận cùng khoá api dùng cho
// /messages, và trả authentication.method là METHOD_API_KEY.
//
// Kimi cho số TUYỆT ĐỐI (limit, used hoặc remaining), nên nó vừa quy ra phần
// trăm được vừa TRỪ TẠI CHỖ được, giống kiro và khác codex.
//
// Hai kiểu xác thực, và thứ tự có chủ ý: khoá api đi trước, vì nó là đường
// ngắn. OAuth cần thêm tiêu đề nhận dạng thiết bị mà tệp xác thực của máy chủ
// có thể không mang, nên đường ấy dễ hỏng hơn.
type kimiProbe struct{}

func init() { Register("kimi", "", kimiProbe{}) }

// NeedsOAuth: KHÔNG. Khác bốn probe kia, đường dò của kimi nhận cả khoá api
// lẫn access token, nên một credential api-key vẫn dò được.
func (kimiProbe) NeedsOAuth() bool { return false }

func (kimiProbe) Kind() string { return "probe:kimi" }

// Cadence ngắn: các bể của Kimi là cửa sổ trượt tính bằng giờ, kèm một bể bảy
// ngày. Nhịp chọn theo bể ngắn nhất.
func (kimiProbe) Cadence() Cadence { return CadenceShort }

const kimiUsageURL = "https://api.kimi.com/coding/v1/usages"

type kimiCred struct {
	APIKeyDash  string `json:"api-key"`
	APIKeySnake string `json:"api_key"`
	APIKeyCamel string `json:"apiKey"`
	AccessSnake string `json:"access_token"`
	AccessCamel string `json:"accessToken"`
}

// kimiDetail là một bể: trần, phần đã dùng hoặc phần còn lại, và mốc làm mới.
//
// Nhà cung cấp khai CẢ HAI cách viết hoa cho mỗi trường, nên đọc cả hai. Đó là
// cách OmniRoute làm, và cùng bài học mà tệp xác thực kiro đã dạy: một tệp thật
// mang đồng thời accessToken và access_token.
type kimiDetail struct {
	Limit      SốKhai `json:"limit"`
	LimitUpper SốKhai `json:"Limit"`
	Used       SốKhai `json:"used"`
	UsedUpper  SốKhai `json:"Used"`
	Remaining  SốKhai `json:"remaining"`
	RemUpper   SốKhai `json:"Remaining"`
	ResetTime  any    `json:"resetTime"`
	ResetAt    any    `json:"reset_at"`
	ResetAt2   any    `json:"resetAt"`
}

type kimiUsageResponse struct {
	// Usage là bể bảy ngày của gói Code.
	Usage *kimiDetail `json:"usage"`
	// Limits là các cửa sổ trượt độc lập. Mỗi mục một cửa sổ riêng, nên mỗi
	// mục một scope riêng: gộp chúng thành một hàng là mất đúng phân biệt
	// "cửa sổ ngắn cạn mà cửa sổ dài còn dư".
	Limits []struct {
		Window struct {
			Duration SốKhai `json:"duration"`
			TimeUnit string `json:"timeUnit"`
		} `json:"window"`
		Detail *kimiDetail `json:"detail"`
	} `json:"limits"`
}

func (kimiProbe) Probe(ctx context.Context, h Host, cred Credential, now int64) ([]Observation, error) {
	var kc kimiCred
	if err := json.Unmarshal(cred.JSON, &kc); err != nil {
		return nil, fmt.Errorf("đọc tệp xác thực kimi: %w", err)
	}
	headers := map[string][]string{"Content-Type": {"application/json"}}
	if key := firstNonEmpty(kc.APIKeyDash, kc.APIKeySnake, kc.APIKeyCamel); key != "" {
		headers["x-api-key"] = []string{key}
	} else if token := firstNonEmpty(kc.AccessSnake, kc.AccessCamel); token != "" {
		headers["Authorization"] = []string{"Bearer " + token}
	} else {
		return nil, fmt.Errorf("tệp xác thực kimi không có khoá api lẫn access token")
	}

	resp, errDo := h.HTTPDo(ctx, HTTPRequest{
		Method: "GET", URL: kimiUsageURL, Headers: headers,
	})
	if errDo != nil {
		return nil, fmt.Errorf("gọi hạn mức kimi: %w", errDo)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hạn mức kimi trả %d", resp.StatusCode)
	}
	var payload kimiUsageResponse
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("đọc phản hồi hạn mức kimi: %w", err)
	}

	out := make([]Observation, 0, 1+len(payload.Limits))
	if o, ok := kimiObservation(payload.Usage, "code_7d", cred.AuthID); ok {
		out = append(out, o)
	}
	for i, l := range payload.Limits {
		scope := kimiWindowName(l.Window.Duration.ConTrỏ(), l.Window.TimeUnit, i+1)
		if o, ok := kimiObservation(l.Detail, scope, cred.AuthID); ok {
			out = append(out, o)
		}
	}
	if len(out) == 0 {
		none := NoReading(DimRequest)
		none.AuthID = cred.AuthID
		none.Source = kimiProbe{}.Kind()
		return []Observation{none}, nil
	}
	return out, nil
}

// kimiObservation đổi một bể của Kimi thành một quan sát.
//
// Không có trần thì KHÔNG có bể: không quy ra phần trăm được, và đoán trần là
// bịa. Có trần mà không khai phần đã dùng thì suy từ phần còn lại; không khai
// cả hai thì coi như chưa dùng gì, vì đó là cách OmniRoute đọc và nó khớp với ý
// nghĩa của một bể vừa được cấp.
func kimiObservation(d *kimiDetail, scope, authID string) (Observation, bool) {
	if d == nil {
		return Observation{}, false
	}
	limit := preferFloat(d.Limit.ConTrỏ(), d.LimitUpper.ConTrỏ())
	if limit == nil || *limit <= 0 {
		return Observation{}, false
	}
	used := preferFloat(d.Used.ConTrỏ(), d.UsedUpper.ConTrỏ())
	if used == nil {
		if rem := preferFloat(d.Remaining.ConTrỏ(), d.RemUpper.ConTrỏ()); rem != nil {
			v := *limit - *rem
			used = &v
		}
	}
	o := FromUsedTotal(valueOr(used, 0), *limit, DimRequest)
	o.AuthID = authID
	o.Scope = scope
	o.Source = kimiProbe{}.Kind()
	o.ResetAt = firstReset(resetAny(d.ResetTime), resetAny(d.ResetAt), resetAny(d.ResetAt2))
	return o, true
}

// kimiWindowName đặt tên scope theo độ dài cửa sổ, để hai lần chạy ghi cùng một
// tên cho cùng một bể. Thứ tự trong mảng KHÔNG dùng làm tên chính vì nhà cung
// cấp có thể đổi thứ tự, và khi đó hai bể sẽ đè lên nhau.
func kimiWindowName(duration *float64, unit string, thứTự int) string {
	if duration != nil && *duration > 0 {
		d := int64(*duration)
		switch strings.ToUpper(strings.TrimSpace(unit)) {
		case "TIME_UNIT_MINUTE":
			if d%60 == 0 {
				return fmt.Sprintf("%dh", d/60)
			}
			return fmt.Sprintf("%dm", d)
		case "TIME_UNIT_HOUR":
			return fmt.Sprintf("%dh", d)
		case "TIME_UNIT_DAY":
			return fmt.Sprintf("%dd", d)
		}
	}
	return fmt.Sprintf("window-%d", thứTự)
}
