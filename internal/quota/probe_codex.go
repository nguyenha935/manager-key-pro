package quota

import (
	"context"
	"encoding/json"
	"fmt"
)

// codexProbe hỏi hạn mức của một credential codex.
//
// Endpoint lấy từ bảng của 9router và OmniRoute
// (open-sse/providers/registry/codex), rồi GỌI THẬT để đo hình dạng: đây là
// API nội bộ của ChatGPT, không có tài liệu, nên tên trường chỉ đáng tin khi
// đã thấy nó trong một phản hồi thật.
//
// Codex CHỈ cho phần trăm, không cho mẫu số, nên phép đếm tại chỗ không vào
// được: không biết một lượt bằng bao nhiêu phần trăm. Bù lại nó có nguồn bị
// động từ tiêu đề phản hồi, tức mỗi lượt gọi thật là một lần làm mới miễn phí,
// nên probe này chỉ cần chạy khi credential lâu không được dùng.
type codexProbe struct{}

func init() { Register("codex", "", codexProbe{}) }

// NeedsOAuth: Đường dò của codex nằm sau access token OAuth của ChatGPT.
func (codexProbe) NeedsOAuth() bool { return true }

func (codexProbe) Kind() string { return "probe:codex" }

// Cadence ngắn vì cửa sổ ngắn nhất của codex là 5 giờ (limit_window_seconds
// 18000). Gói miễn phí đo được là 2.592.000 giây, tức 30 ngày, nhưng nhịp phải
// chọn theo cửa sổ NGẮN NHẤT có thể gặp, không theo cửa sổ của một gói.
func (codexProbe) Cadence() Cadence { return CadenceShort }

const codexUsageURL = "https://chatgpt.com/backend-api/wham/usage"

type codexCred struct {
	AccessTokenSnake string `json:"access_token"`
	AccessTokenCamel string `json:"accessToken"`
}

// codexUsageResponse là phần phản hồi probe này đọc, chép từ phản hồi THẬT đo
// ngày 2026-09-15. Khối rate_limit là khối duy nhất mang hạn mức theo cửa sổ.
type codexUsageResponse struct {
	PlanType  string `json:"plan_type"`
	RateLimit *struct {
		Allowed         bool         `json:"allowed"`
		LimitReached    bool         `json:"limit_reached"`
		PrimaryWindow   *codexWindow `json:"primary_window"`
		SecondaryWindow *codexWindow `json:"secondary_window"`
	} `json:"rate_limit"`
	Credits *struct {
		HasCredits bool     `json:"has_credits"`
		Unlimited  bool     `json:"unlimited"`
		Balance    *float64 `json:"balance"`
	} `json:"credits"`
}

type codexWindow struct {
	// UsedPercent là con trỏ để phân biệt "khai 0" với "không khai".
	UsedPercent        *float64 `json:"used_percent"`
	LimitWindowSeconds *float64 `json:"limit_window_seconds"`
	ResetAfterSeconds  *float64 `json:"reset_after_seconds"`
	ResetAt            *float64 `json:"reset_at"`
}

func (codexProbe) Probe(ctx context.Context, h Host, cred Credential, now int64) ([]Observation, error) {
	var cc codexCred
	if err := json.Unmarshal(cred.JSON, &cc); err != nil {
		return nil, fmt.Errorf("đọc tệp xác thực codex: %w", err)
	}
	token := firstNonEmpty(cc.AccessTokenSnake, cc.AccessTokenCamel)
	if token == "" {
		return nil, fmt.Errorf("tệp xác thực codex không có access token")
	}
	resp, errDo := h.HTTPDo(ctx, HTTPRequest{
		Method: "GET", URL: codexUsageURL,
		Headers: map[string][]string{
			"Authorization": {"Bearer " + token},
			"Accept":        {"application/json"},
		},
	})
	if errDo != nil {
		return nil, fmt.Errorf("gọi hạn mức codex: %w", errDo)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hạn mức codex trả %d", resp.StatusCode)
	}
	var payload codexUsageResponse
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("đọc phản hồi hạn mức codex: %w", err)
	}

	out := make([]Observation, 0, 3)
	if payload.RateLimit != nil {
		for _, w := range []struct {
			scope string
			win   *codexWindow
		}{
			{"primary", payload.RateLimit.PrimaryWindow},
			{"secondary", payload.RateLimit.SecondaryWindow},
		} {
			// Cửa sổ null là cửa sổ KHÔNG TỒN TẠI, không phải cửa sổ rỗng. Đo
			// được trên gói miễn phí: secondary_window là null, y như tiêu đề
			// Secondary-Window-Minutes bằng 0.
			if w.win == nil || w.win.UsedPercent == nil {
				continue
			}
			o := FromRemainingPercent(100-*w.win.UsedPercent, DimPercent)
			o.AuthID = cred.AuthID
			o.Scope = w.scope
			o.Source = codexProbe{}.Kind()
			o.ResetAt = codexReset(w.win, now)
			out = append(out, o)
		}
	}
	// Số dư tiền là một bể riêng và một ĐẠI LƯỢNG riêng. Chỉ ghi khi nhà cung
	// cấp thật sự khai một con số: đo được balance là null trên gói miễn phí,
	// và ghi null thành 0 là khai một credential hết tiền.
	if c := payload.Credits; c != nil && c.Balance != nil {
		o := Observation{
			AuthID: cred.AuthID, Scope: "credits",
			Used: 0, Dimension: DimCurrency, Unlimited: c.Unlimited,
			Source: codexProbe{}.Kind(),
		}
		// Số dư không có trần, nên nó không quy ra phần trăm được. Giữ con số
		// thô trong Total để màn hình hiện được, và KHÔNG sinh phần trăm.
		o.Total = 0
		o.Used = *c.Balance
		out = append(out, o)
	}
	if len(out) == 0 {
		// KHÔNG suy ra "đã cạn" từ limit_reached ở đây. Cờ ấy nói credential
		// đang bị chặn, và chuyện chặn tạm thời đã là việc của cooldown phía
		// máy chủ; biến nó thành một bể hạn mức 100 phần trăm là để hai cơ chế
		// cùng chặn một thứ và không ai gỡ được khi chúng lệch nhau.
		none := NoReading(DimPercent)
		none.AuthID = cred.AuthID
		none.Source = codexProbe{}.Kind()
		return []Observation{none}, nil
	}
	return out, nil
}

// codexReset lấy mốc làm mới, ưu tiên mốc tuyệt đối.
//
// reset_at đo được là số giây từ 1970 (1791476668), không phải milli giây.
func codexReset(w *codexWindow, now int64) int64 {
	if w.ResetAt != nil && *w.ResetAt > 0 {
		v := *w.ResetAt
		if v < 1e12 {
			return int64(v * 1000)
		}
		return int64(v)
	}
	if w.ResetAfterSeconds != nil {
		return ResetAfterSeconds(*w.ResetAfterSeconds, now)
	}
	return 0
}
