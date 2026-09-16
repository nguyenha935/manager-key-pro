package quota

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// antigravityProbe hỏi hạn mức của một credential antigravity.
//
// DÙNG retrieveUserQuotaSummary, KHÔNG dùng fetchAvailableModels, và đây là chỗ
// gói này đi khác cả hai bản tham khảo. Lý do là số đo, không phải sở thích:
//
//   - fetchAvailableModels trả 33 model, mỗi model một quotaInfo. Ba mươi ba
//     hàng một credential, và phần lớn nói về model máy chủ không phục vụ.
//     9router phải dựng một danh sách model quan trọng viết cứng để lọc bớt, và
//     một danh sách viết cứng thì lạc hậu ngay khi nhà cung cấp thêm model.
//   - retrieveUserQuotaSummary trả đúng BỐN bể, mỗi bể có tên, có cửa sổ, có
//     mốc làm mới riêng: gemini-weekly, gemini-5h, 3p-weekly, 3p-5h. Đó chính
//     là hình dạng mà bảng hạn mức cần.
//
// Cả hai đã gọi thật ngày 2026-09-15 trên credential thật, cả hai trả 200.
//
// Bỏ được bước hỏi project: tệp xác thực antigravity của máy chủ đã mang sẵn
// project_id, nên không cần gọi loadCodeAssist trước như 9router phải làm.
type antigravityProbe struct{}

func init() { Register("antigravity", "", antigravityProbe{}) }

// NeedsOAuth: Đường dò của antigravity đòi access token OAuth và project id, cả hai
// chỉ có trong tệp xác thực OAuth.
func (antigravityProbe) NeedsOAuth() bool { return true }

func (antigravityProbe) Kind() string { return "probe:antigravity" }

// Cadence ngắn vì hai trong bốn bể là cửa sổ 5 giờ.
func (antigravityProbe) Cadence() Cadence { return CadenceShort }

const (
	antigravityQuotaURL = "https://daily-cloudcode-pa.googleapis.com/v1internal:retrieveUserQuotaSummary"
	// antigravityIDEVersion đi vào User-Agent và hai tiêu đề X-Client-*.
	// Endpoint từ chối lời gọi không mang đủ ba thứ ấy.
	antigravityIDEVersion = "2.11.0"
	antigravityUserAgent  = "antigravity/ide/" + antigravityIDEVersion + " darwin/arm64"
)

type antigravityCred struct {
	AccessToken string `json:"access_token"`
	ProjectID   string `json:"project_id"`
}

// antigravityQuotaSummary là phản hồi retrieveUserQuotaSummary, chép từ phản
// hồi THẬT đo ngày 2026-09-15.
type antigravityQuotaSummary struct {
	Groups []struct {
		DisplayName string `json:"displayName"`
		Buckets     []struct {
			BucketID    string `json:"bucketId"`
			DisplayName string `json:"displayName"`
			Window      string `json:"window"`
			ResetTime   string `json:"resetTime"`
			// RemainingFraction là con trỏ để phân biệt "khai 0" với "không
			// khai". OmniRoute đặt hẳn một cờ fractionReported cho đúng chỗ
			// này, với bình luận rằng số 0 khi thiếu trường là giá trị mặc
			// định chứ KHÔNG phải xác nhận đã cạn.
			RemainingFraction *float64 `json:"remainingFraction"`
		} `json:"buckets"`
	} `json:"groups"`
}

func (antigravityProbe) Probe(ctx context.Context, h Host, cred Credential, now int64) ([]Observation, error) {
	var ac antigravityCred
	if err := json.Unmarshal(cred.JSON, &ac); err != nil {
		return nil, fmt.Errorf("đọc tệp xác thực antigravity: %w", err)
	}
	if strings.TrimSpace(ac.AccessToken) == "" {
		return nil, fmt.Errorf("tệp xác thực antigravity không có access token")
	}
	body, errBody := json.Marshal(map[string]string{"project": ac.ProjectID})
	if errBody != nil {
		return nil, fmt.Errorf("dựng thân lời gọi antigravity: %w", errBody)
	}
	resp, errDo := h.HTTPDo(ctx, HTTPRequest{
		Method: "POST", URL: antigravityQuotaURL, Body: body,
		Headers: map[string][]string{
			"Authorization":    {"Bearer " + ac.AccessToken},
			"Content-Type":     {"application/json"},
			"User-Agent":       {antigravityUserAgent},
			"X-Client-Name":    {"antigravity"},
			"X-Client-Version": {antigravityIDEVersion},
		},
	})
	if errDo != nil {
		return nil, fmt.Errorf("gọi hạn mức antigravity: %w", errDo)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("hạn mức antigravity trả %d", resp.StatusCode)
	}
	var payload antigravityQuotaSummary
	if err := json.Unmarshal(resp.Body, &payload); err != nil {
		return nil, fmt.Errorf("đọc phản hồi hạn mức antigravity: %w", err)
	}

	out := make([]Observation, 0, 4)
	for _, g := range payload.Groups {
		for _, b := range g.Buckets {
			scope := strings.TrimSpace(b.BucketID)
			if scope == "" {
				continue
			}
			// Thiếu remainingFraction là KHÔNG KHAI, không phải đã cạn.
			if b.RemainingFraction == nil {
				o := NoReading(DimPercent)
				o.AuthID = cred.AuthID
				o.Scope = scope
				o.Source = antigravityProbe{}.Kind()
				o.ResetAt = ParseResetTime(b.ResetTime)
				out = append(out, o)
				continue
			}
			o := FromRemainingPercent(*b.RemainingFraction*100, DimPercent)
			o.AuthID = cred.AuthID
			o.Scope = scope
			o.Source = antigravityProbe{}.Kind()
			o.ResetAt = ParseResetTime(b.ResetTime)
			out = append(out, o)
		}
	}
	if len(out) == 0 {
		none := NoReading(DimPercent)
		none.AuthID = cred.AuthID
		none.Source = antigravityProbe{}.Kind()
		return []Observation{none}, nil
	}
	return out, nil
}
