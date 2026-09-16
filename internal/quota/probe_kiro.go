package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
)

// kiroProbe hỏi hạn mức của một credential Kiro.
//
// Kiro là nhà cung cấp cho số TUYỆT ĐỐI: currentUsage và usageLimit theo đơn vị
// lượt, nên nó vừa quy ra phần trăm được vừa trừ tại chỗ được. Vì thế nó là
// probe đầu tiên: nó chứng minh trọn cả hai đường của gói này.
//
// Đường gọi và tên trường lấy từ kiro-plugin, nơi chúng đã được đo trên
// credential thật. GIỮ KHỚP BẰNG TAY: MKP không nhập mã của plugin khác, vì
// một bản cập nhật của plugin ấy không được phép làm vỡ đường tiền của MKP.
// Nguồn đối chiếu: cmd/kiro-plugin/usage.go và internal/kiroroute/route.go.
type kiroProbe struct{}

func init() { Register("kiro", "", kiroProbe{}) }

// NeedsOAuth: Đường dò của kiro là API nội bộ của CodeWhisperer, chỉ nhận access
// token OAuth.
func (kiroProbe) NeedsOAuth() bool { return true }

func (kiroProbe) Kind() string     { return "probe:kiro" }
func (kiroProbe) Cadence() Cadence { return CadenceLong }

// kiroCred là phần tệp xác thực Kiro mà probe này cần.
//
// Hai cách viết cho mỗi trường, vì tệp thật mang CẢ HAI: đã đo trên máy, một
// tệp kiro có đồng thời accessToken và access_token, profileArn và profile_arn.
// Đọc một cách viết rồi cho rằng cách kia không tồn tại là chỗ dễ vỡ nhất.
type kiroCred struct {
	AccessTokenCamel string `json:"accessToken"`
	AccessTokenSnake string `json:"access_token"`
	AuthMethodCamel  string `json:"authMethod"`
	AuthMethodSnake  string `json:"auth_method"`
	ProfileARNCamel  string `json:"profileArn"`
	ProfileARNSnake  string `json:"profile_arn"`
	Region           string `json:"region"`
	APIRegion        string `json:"api_region"`
}

func (c kiroCred) accessToken() string { return firstNonEmpty(c.AccessTokenCamel, c.AccessTokenSnake) }
func (c kiroCred) authMethod() string  { return firstNonEmpty(c.AuthMethodCamel, c.AuthMethodSnake) }
func (c kiroCred) profileARN() string  { return firstNonEmpty(c.ProfileARNCamel, c.ProfileARNSnake) }
func (c kiroCred) region() string {
	return firstNonEmpty(strings.TrimSpace(c.APIRegion), strings.TrimSpace(c.Region), kiroDefaultRegion)
}

const kiroDefaultRegion = "us-east-1"

// kiroControlPlaneHosts là bảng vùng của mặt phẳng điều khiển Kiro.
//
// Bảng ĐÓNG có chủ ý, chép đúng cách kiroroute làm và vì cùng một lý do họ ghi:
// một vùng không nhận ra phải ra KHÔNG CÓ host, chứ không được ghép tên máy
// theo khuôn. Đoán tên máy là thứ đã sinh ra những lời gọi tới
// codewhisperer.eu-central-1.amazonaws.com, một tên không có bản ghi DNS.
var kiroControlPlaneHosts = map[string]string{
	"us-east-1":       "https://management.us-east-1.kiro.dev",
	"eu-central-1":    "https://management.eu-central-1.kiro.dev",
	"us-gov-east-1":   "https://management.us-gov-east-1.kiro.dev",
	"us-gov-west-1":   "https://management.us-gov-west-1.kiro.dev",
	"us-iso-east-1":   "https://kiro-management.us-iso-east-1.c2s.ic.gov",
	"us-isob-east-1":  "https://kiro-management.us-isob-east-1.sc2s.sgov.gov",
	"us-isof-south-1": "https://kiro-management.us-isof-south-1.csp.hci.ic.gov",
	"us-isof-east-1":  "https://kiro-management.us-isof-east-1.csp.hci.ic.gov",
}

// kiroAmazonQHosts là bảng vùng của Amazon Q, cũng đóng.
var kiroAmazonQHosts = map[string]string{
	"us-east-1":    "https://q.us-east-1.amazonaws.com",
	"eu-central-1": "https://q.eu-central-1.amazonaws.com",
}

// usageURL dựng đường gọi getUsageLimits.
//
// Hai mặt phẳng, và chọn sai là 400. Đã đo trên credential thật (kiroroute ghi
// lại số đo ngày 2026-09-06):
//
//	GET management.us-east-1.kiro.dev/getUsageLimits -> 400 "Invalid profileArn." với Builder ID
//	GET q.us-east-1.amazonaws.com/getUsageLimits     -> 200 với Builder ID
//
// Nên: có profileArn thì đi mặt phẳng điều khiển và GỬI profileArn; không có
// thì đi Amazon Q và KHÔNG gửi tham số ấy.
func (c kiroCred) usageURL() (string, error) {
	region := c.region()
	arn := c.profileARN()
	query := url.Values{}
	query.Set("origin", "AI_EDITOR")
	query.Set("resourceType", "AGENTIC_REQUEST")

	var base string
	if arn != "" {
		host, ok := kiroControlPlaneHosts[region]
		if !ok {
			return "", fmt.Errorf("vùng %q không có mặt phẳng điều khiển Kiro nào", region)
		}
		base = host
		query.Set("profileArn", arn)
	} else {
		host, ok := kiroAmazonQHosts[region]
		if !ok {
			return "", fmt.Errorf("vùng %q không có endpoint Amazon Q nào", region)
		}
		base = host
	}
	return base + "/getUsageLimits?" + query.Encode(), nil
}

// kiroUsageResponse là phần phản hồi probe này đọc. Tên trường chép từ
// kiro-plugin, nơi chúng đã đo trên credential thật.
type kiroUsageResponse struct {
	DaysUntilReset     *float64 `json:"daysUntilReset"`
	NextDateReset      any      `json:"nextDateReset"`
	UsageBreakdownList []struct {
		CurrentUsage              *float64 `json:"currentUsage"`
		CurrentUsageWithPrecision *float64 `json:"currentUsageWithPrecision"`
		UsageLimit                *float64 `json:"usageLimit"`
		UsageLimitWithPrecision   *float64 `json:"usageLimitWithPrecision"`
		ResourceType              string   `json:"resourceType"`
		Unit                      string   `json:"unit"`
		NextDateReset             any      `json:"nextDateReset"`
	} `json:"usageBreakdownList"`
}

func (kiroProbe) Probe(ctx context.Context, h Host, cred Credential, now int64) ([]Observation, error) {
	var kc kiroCred
	if err := json.Unmarshal(cred.JSON, &kc); err != nil {
		return nil, fmt.Errorf("đọc tệp xác thực kiro: %w", err)
	}
	token := kc.accessToken()
	if token == "" {
		return nil, fmt.Errorf("tệp xác thực kiro không có access token")
	}
	endpoint, errURL := kc.usageURL()
	if errURL != nil {
		return nil, errURL
	}

	headers := map[string][]string{
		"Authorization": {"Bearer " + token},
		"Accept":        {"application/json"},
	}
	// TokenType là thứ AWS dùng để biết token thuộc loại nào. Thiếu nó với
	// credential external_idp là 400.
	switch strings.ToLower(kc.authMethod()) {
	case "external_idp":
		headers["TokenType"] = []string{"EXTERNAL_IDP"}
	case "api_key", "apikey":
		headers["TokenType"] = []string{"API_KEY"}
	}

	resp, errDo := h.HTTPDo(ctx, HTTPRequest{Method: "GET", URL: endpoint, Headers: headers})
	if errDo != nil {
		return nil, fmt.Errorf("gọi hạn mức kiro: %w", errDo)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hạn mức kiro trả %d", resp.StatusCode)
	}
	var payload kiroUsageResponse
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("đọc phản hồi hạn mức kiro: %w", err)
	}

	reset := kiroResetMillis(payload.NextDateReset)
	out := make([]Observation, 0, len(payload.UsageBreakdownList))
	for _, item := range payload.UsageBreakdownList {
		used := preferFloat(item.CurrentUsageWithPrecision, item.CurrentUsage)
		limit := preferFloat(item.UsageLimitWithPrecision, item.UsageLimit)
		// Bể không có lời khai nào thì bỏ qua, KHÔNG ghi thành 0 phần trăm.
		if limit == nil && used == nil {
			continue
		}
		dim := DimRequest
		if strings.Contains(strings.ToUpper(item.Unit), "TOKEN") {
			dim = DimToken
		}
		var o Observation
		if limit != nil && *limit > 0 {
			o = FromUsedTotal(valueOr(used, 0), *limit, dim)
		} else {
			// Có mức dùng mà không có trần: giữ con số thô, không có phần trăm.
			o = NoReading(dim)
			o.Used = valueOr(used, 0)
		}
		o.AuthID = cred.AuthID
		// Mỗi loại tài nguyên là một bể riêng, nên nó là một scope riêng.
		o.Scope = strings.TrimSpace(item.ResourceType)
		o.Source = kiroProbe{}.Kind()
		o.ResetAt = firstReset(kiroResetMillis(item.NextDateReset), reset)
		out = append(out, o)
	}
	if len(out) == 0 {
		// Trả lời được mà không có bể nào: đã hỏi, nhà cung cấp không khai.
		// Đây KHÔNG phải lỗi, và phân biệt hai thứ là điều kiện để trần không
		// chặn oan một credential mà API im lặng.
		none := NoReading(DimRequest)
		none.AuthID = cred.AuthID
		none.Source = kiroProbe{}.Kind()
		none.ResetAt = reset
		return []Observation{none}, nil
	}
	return out, nil
}

// kiroResetMillis đọc nextDateReset, thứ AWS gửi bằng CẢ HAI dạng: chuỗi mốc
// và số giây từ 1970.
func kiroResetMillis(raw any) int64 {
	switch v := raw.(type) {
	case string:
		return ParseResetTime(v)
	case float64:
		if v <= 0 || math.IsNaN(v) {
			return 0
		}
		if v < 1e12 {
			return int64(v * 1000)
		}
		return int64(v)
	}
	return 0
}

func firstReset(values ...int64) int64 {
	for _, v := range values {
		if v > 0 {
			return v
		}
	}
	return 0
}

func preferFloat(values ...*float64) *float64 {
	for _, v := range values {
		if v != nil {
			return v
		}
	}
	return nil
}

func valueOr(v *float64, fallback float64) float64 {
	if v == nil {
		return fallback
	}
	return *v
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
