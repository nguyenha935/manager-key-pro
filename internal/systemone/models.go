package systemone

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/pricing"
)

// maxListBytes là trần thân danh sách model đọc từ nhà cung cấp. Danh sách của
// OpenCode ngày 2026-11-24 có 105 model kèm siêu dữ liệu, cỡ vài trăm KB.
const maxListBytes = 8 << 20

// Cách danh sách được lọc, theo thông tin nhà cung cấp cho.
const (
	// FilterSystemOne: mục có trường api, giữ mục có api.systemone. Đây là
	// khuôn của OpenCode: mỗi model ghi đường gọi của nó.
	FilterSystemOne = "systemone"
	// FilterDecision: không có api nhưng có type, giữ mục type = decision.
	FilterDecision = "decision"
	// FilterNone: danh sách kiểu OpenAI trơn, không nói model nào là System
	// One, nên trả hết.
	FilterNone = "none"
)

// ListInput là thứ form nguồn gửi lên để lấy danh sách model, kể cả khi nguồn
// chưa lưu. APIKey rỗng và ID khác rỗng thì dùng khoá riêng đã lưu của nguồn.
type ListInput struct {
	ID       string `json:"id"`
	BaseURL  string `json:"base_url"`
	KeyFrom  string `json:"key_from"`
	APIKey   string `json:"api_key"`
	ProxyURL string `json:"proxy_url"`
}

// ListedModel là một model nhà cung cấp liệt kê.
type ListedModel struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// InputPrice và OutputPrice là giá niêm yết của nhà cung cấp, USD mỗi
	// triệu token; nil khi danh sách không nêu.
	InputPrice  *float64 `json:"input_price,omitempty"`
	OutputPrice *float64 `json:"output_price,omitempty"`
	// Priced: bảng giá của MKP giải được giá cho tên này. Không thì lượt gọi
	// được phục vụ miễn phí, nên trang phải nói ra trước khi người vận hành
	// chọn nó.
	Priced      bool   `json:"priced"`
	PriceOrigin string `json:"price_origin"`
}

// ModelList là kết quả một lần lấy danh sách.
type ModelList struct {
	URL    string        `json:"url"`
	Filter string        `json:"filter"`
	Total  int           `json:"total"`
	Models []ListedModel `json:"models"`
}

// listURLs trả các địa chỉ thử lấy danh sách, theo thứ tự. Thứ nhất là
// <gốc>/models như mọi API kiểu OpenAI. Thứ hai dành cho nhà cung cấp đặt
// System One dưới một đoạn đường riêng: OpenCode gọi ở
// /inference/systemone/v1 mà liệt kê ở /inference/v1/models (đo ngày
// 2026-11-24: /inference/systemone/v1/models trả 404).
func listURLs(base string) []string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	out := []string{base + "/models"}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" {
		return out
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	kept := segs[:0:0]
	for _, s := range segs {
		if !strings.EqualFold(s, "systemone") {
			kept = append(kept, s)
		}
	}
	if len(kept) != len(segs) {
		u.Path = "/" + strings.Join(kept, "/")
		u.RawQuery, u.Fragment = "", ""
		out = append(out, strings.TrimRight(u.String(), "/")+"/models")
	}
	return out
}

// listUpstream dựng khoá và tiêu đề để lấy danh sách, theo đúng luật của lượt
// gọi: mượn khoá CPA, khoá vừa gõ trên form, hoặc khoá riêng đã lưu.
func (s *Service) listUpstream(in ListInput) (upstream, error) {
	r := sourceRow{Source: Source{
		ID: in.ID, BaseURL: strings.TrimSpace(in.BaseURL), KeyFrom: strings.TrimSpace(in.KeyFrom),
		ProxyURL: strings.TrimSpace(in.ProxyURL),
	}}
	if r.BaseURL == "" {
		r.BaseURL = DefaultBaseURL
	}
	if u, err := url.Parse(r.BaseURL); err != nil || u.Host == "" || u.Scheme == "" {
		return upstream{}, invalid("địa chỉ %q không đọc được", r.BaseURL)
	}
	typed := strings.TrimSpace(in.APIKey)
	if r.KeyFrom == "" && typed == "" && in.ID != "" {
		saved, err := s.sourceRow(in.ID)
		if err != nil {
			return upstream{}, err
		}
		r.cipher, r.nonce, r.HasKey = saved.cipher, saved.nonce, saved.HasKey
	}
	host, hostErr := s.hostCredentials()
	u, why := s.upstreamOf(r, host, hostErr)
	if why != "" {
		return upstream{}, invalid("%s", why)
	}
	if r.KeyFrom == "" && typed != "" {
		u.APIKey = typed
	}
	return u, nil
}

// ListModels lấy danh sách model của nguồn, giữ model đi được đường System One,
// và đánh dấu model nào bảng giá của MKP đã có giá.
func (s *Service) ListModels(ctx context.Context, in ListInput) (ModelList, error) {
	u, err := s.listUpstream(in)
	if err != nil {
		return ModelList{}, err
	}
	var tried []string
	for _, endpoint := range listURLs(strings.TrimSuffix(u.Endpoint, "/systemone")) {
		entries, why := s.fetchList(ctx, u, endpoint)
		if why != "" {
			tried = append(tried, why)
			continue
		}
		out := ModelList{URL: endpoint, Total: len(entries), Models: []ListedModel{}}
		out.Filter, entries = filterSystemOne(entries)
		for _, e := range entries {
			m := listedModel(e)
			if m.ID == "" {
				continue
			}
			if r, err := pricing.ResolveForBilling(s.DB, m.ID); err == nil {
				m.Priced = r.Origin != pricing.OriginUnpricedFree
				m.PriceOrigin = r.Origin
			}
			out.Models = append(out.Models, m)
		}
		sort.Slice(out.Models, func(i, j int) bool { return out.Models[i].ID < out.Models[j].ID })
		return out, nil
	}
	return ModelList{}, errors.New("không lấy được danh sách model: " + strings.Join(tried, "; "))
}

// fetchList đọc một danh sách model, nhận cả {"data":[...]} lẫn mảng trần.
func (s *Service) fetchList(ctx context.Context, u upstream, endpoint string) ([]map[string]json.RawMessage, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, scrub(err.Error())
	}
	for k, v := range u.Headers {
		req.Header.Set(k, v)
	}
	if u.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+u.APIKey)
	}
	resp, err := s.client(u.ProxyURL).Do(req)
	if err != nil {
		return nil, scrub(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxListBytes+1))
	switch {
	case err != nil:
		return nil, scrub(err.Error())
	case len(data) > maxListBytes:
		return nil, fmt.Sprintf("%s trả danh sách vượt %d MB", scrub(endpoint), maxListBytes>>20)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Sprintf("%s trả HTTP %d", scrub(endpoint), resp.StatusCode)
	}
	var wrapped struct {
		Data []map[string]json.RawMessage `json:"data"`
	}
	if json.Unmarshal(data, &wrapped) == nil && wrapped.Data != nil {
		return wrapped.Data, ""
	}
	var bare []map[string]json.RawMessage
	if json.Unmarshal(data, &bare) == nil && bare != nil {
		return bare, ""
	}
	return nil, scrub(endpoint) + " không trả danh sách model"
}

// filterSystemOne chọn cách lọc theo thông tin danh sách có, rồi lọc.
func filterSystemOne(entries []map[string]json.RawMessage) (string, []map[string]json.RawMessage) {
	hasAPI, hasType := false, false
	for _, e := range entries {
		if _, ok := e["api"]; ok {
			hasAPI = true
		}
		if _, ok := e["type"]; ok {
			hasType = true
		}
	}
	keep := func(pred func(map[string]json.RawMessage) bool) []map[string]json.RawMessage {
		var out []map[string]json.RawMessage
		for _, e := range entries {
			if pred(e) {
				out = append(out, e)
			}
		}
		return out
	}
	switch {
	case hasAPI:
		return FilterSystemOne, keep(func(e map[string]json.RawMessage) bool {
			var api map[string]json.RawMessage
			if json.Unmarshal(e["api"], &api) != nil {
				return false
			}
			_, ok := api["systemone"]
			return ok
		})
	case hasType:
		return FilterDecision, keep(func(e map[string]json.RawMessage) bool {
			var t string
			return json.Unmarshal(e["type"], &t) == nil && strings.EqualFold(t, "decision")
		})
	}
	return FilterNone, entries
}

// listedModel đọc tên và giá niêm yết của một mục. Giá theo khuôn của OpenCode:
// cost.text.input.price và cost.text.output.price, USD mỗi triệu token.
func listedModel(e map[string]json.RawMessage) ListedModel {
	var m ListedModel
	_ = json.Unmarshal(e["id"], &m.ID)
	_ = json.Unmarshal(e["name"], &m.Name)
	m.ID = strings.TrimSpace(m.ID)
	var cost struct {
		Text struct {
			Input struct {
				Price *float64 `json:"price"`
			} `json:"input"`
			Output struct {
				Price *float64 `json:"price"`
			} `json:"output"`
		} `json:"text"`
	}
	if raw, ok := e["cost"]; ok && json.Unmarshal(raw, &cost) == nil {
		m.InputPrice, m.OutputPrice = cost.Text.Input.Price, cost.Text.Output.Price
	}
	return m
}
