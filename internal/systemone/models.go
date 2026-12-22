package systemone

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"errors"

	"github.com/nguyenha935/manager-key-pro/internal/extraprov"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// maxListBytes là trần thân danh sách model đọc từ nhà cung cấp. Danh sách
// công khai của AI/ML API ngày 2026-11-24 có 1.529 model kèm siêu dữ liệu.
const maxListBytes = 16 << 20

// ListInput là thứ form nguồn gửi lên để lấy danh sách model, kể cả khi nguồn
// chưa lưu. APIKey rỗng và ID khác rỗng thì dùng khoá riêng đã lưu của nguồn.
type ListInput struct {
	ID         string            `json:"id"`
	BaseURL    string            `json:"base_url"`
	KeyFrom    string            `json:"key_from"`
	BorrowRefs []string          `json:"borrow_refs"`
	APIKey     string            `json:"api_key"`
	ProxyURL   string            `json:"proxy_url"`
	Headers    map[string]string `json:"headers"`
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

// ModelList là kết quả một lần lấy danh sách. Error khác rỗng khi không đường
// nào cho danh sách; Attempts kể từng đường đã thử để trang nói được lý do.
type ModelList struct {
	URL      string        `json:"url"`
	Kind     string        `json:"kind"`
	Total    int           `json:"total"`
	Models   []ListedModel `json:"models"`
	Attempts []Attempt     `json:"attempts"`
	Error    string        `json:"error,omitempty"`
}

// listUpstream dựng khoá và tiêu đề để lấy danh sách, theo đúng luật của lượt
// gọi: mượn khoá CPA, khoá vừa gõ trên form, hoặc khoá riêng đã lưu.
func (s *Service) listUpstream(in ListInput) (upstream, error) {
	base := strings.TrimSpace(in.BaseURL)
	if base != "" {
		if u, err := url.Parse(base); err != nil || u.Host == "" || u.Scheme == "" {
			return upstream{}, invalid("địa chỉ %q không đọc được", base)
		}
	}
	kf := strings.TrimSpace(in.KeyFrom)
	typed := strings.TrimSpace(in.APIKey)
	proxy := strings.TrimSpace(in.ProxyURL)
	host, hostErr := s.hostCredentials()
	// Để trống địa chỉ mà không mượn khoá thì là TypeSafe như trước; mượn khoá
	// thì địa chỉ là của khoá mượn (upstreamsOfSource).
	orDefault := func(b string) string {
		if b == "" {
			return DefaultBaseURL
		}
		return b
	}

	if typed != "" {
		if extraprov.IsAccountTemplate(base) {
			return upstream{}, invalid("khoá vừa gõ chưa có Account ID")
		}
		base = orDefault(base)
		return upstream{
			ID: in.ID, SourceID: in.ID, Base: normBase(base),
			APIKey: typed, ProxyURL: proxy, Headers: extraprov.CleanHeaders(in.Headers),
		}, nil
	}

	if len(in.BorrowRefs) > 0 || kf != "" {
		refs := extraprov.NormalizeStrings(in.BorrowRefs)
		if len(refs) == 0 && kf != "" {
			if conv := extraprov.LegacyKeyFromToRef(s.DB, kf); conv != "" {
				refs = []string{conv}
			}
		}
		tmp := extraprov.Source{ID: in.ID, BaseURL: base, ProxyURL: proxy, Headers: in.Headers, BorrowRefs: refs}
		ups, why := s.upstreamsOfSource(tmp, host, hostErr)
		if why != "" || len(ups) == 0 {
			return upstream{}, invalid("%s", why)
		}
		return ups[0], nil
	}

	if in.ID != "" {
		saved, err := extraprov.GetSource(s.DB, extraprov.KindSystemOne, in.ID)
		if err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return upstream{}, invalid("không có nguồn %s", in.ID)
			}
			return upstream{}, err
		}
		if base != "" || len(saved.BorrowRefs) == 0 {
			saved.BaseURL = orDefault(base)
		}
		if proxy != "" {
			saved.ProxyURL = proxy
		}
		ups, why := s.upstreamsOfSource(saved, host, hostErr)
		if why != "" || len(ups) == 0 {
			return upstream{}, invalid("%s", why)
		}
		return ups[0], nil
	}

	return upstream{
		Base: normBase(orDefault(base)), ProxyURL: proxy, Headers: extraprov.CleanHeaders(in.Headers),
	}, nil
}

// ListModels dò danh sách model của nguồn (routes.go), giữ model quyết định,
// và đánh dấu model nào bảng giá của MKP đã có giá. Nguồn đã lưu thì địa chỉ
// danh sách dò được được lưu lại và lần sau được thử trước.
//
// Lỗi chỉ trả khi thân yêu cầu sai; không đường nào cho danh sách thì Error
// và Attempts nói lý do.
func (s *Service) ListModels(ctx context.Context, in ListInput) (ModelList, error) {
	u, err := s.listUpstream(in)
	if err != nil {
		return ModelList{}, err
	}
	cands, auth := listCandidates(u.Base), ""
	if rt, ok := s.route(in.ID, u.Base); ok {
		if rt.ListURL != "" {
			cands = dedupe(append([]string{rt.ListURL}, cands...))
		}
		auth = rt.ListAuth
		if auth == "" {
			auth = rt.CallAuth
		}
	}
	out := ModelList{Models: []ListedModel{}, Attempts: []Attempt{}}
	var chosen, fallback *parsedList
	chosenURL, fallbackURL, chosenAuth, fallbackAuth := "", "", "", ""
	for _, ep := range cands {
		status, data, why, used := s.fetchListAuth(ctx, u, ep, auth)
		auth = used
		if status == http.StatusOK {
			data = s.restOfPages(ctx, u, ep, used, data)
		}
		at := Attempt{URL: showURL(ep), Status: status, Note: why}
		if status == http.StatusOK {
			pl, ok := parseList(data)
			switch {
			case !ok:
				at.Note = "không phải danh sách model"
			case pl.kind == ListTypeSafe:
				at.Note = fmt.Sprintf("khuôn TypeSafe, %d model", len(pl.entries))
				chosen, chosenURL, chosenAuth = &pl, ep, used
			case pl.kind == ListMarked && len(pl.entries) > 0:
				at.Note = fmt.Sprintf("%d trên %d model là model quyết định", len(pl.entries), pl.total)
				chosen, chosenURL, chosenAuth = &pl, ep, used
			case pl.kind == ListMarked:
				at.Note = fmt.Sprintf("%d model, không model quyết định nào", pl.total)
			default:
				at.Note = fmt.Sprintf("%d model, danh sách không nói model nào là model quyết định", pl.total)
				if fallback == nil {
					fallback, fallbackURL, fallbackAuth = &pl, ep, used
				}
			}
		}
		out.Attempts = append(out.Attempts, at)
		if chosen != nil {
			break
		}
	}
	if chosen == nil {
		chosen, chosenURL, chosenAuth = fallback, fallbackURL, fallbackAuth
	}
	if chosen == nil {
		out.Error = "không đường nào trả danh sách model"
		return out, nil
	}
	out.URL, out.Kind, out.Total = showURL(chosenURL), chosen.kind, chosen.total
	for _, e := range chosen.entries {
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
	if in.ID != "" {
		s.saveList(in.ID, u.Base, chosenURL, chosen.kind, chosenAuth)
	}
	return out, nil
}

// fetchListAuth đọc một địa chỉ danh sách, thử các kiểu gửi khoá khi bị từ
// chối (401, 403); kiểu đã được nhận thử trước. used là kiểu của lần đọc cuối.
// Nguồn không khoá thì chỉ đọc một lần.
func (s *Service) fetchListAuth(ctx context.Context, u upstream, endpoint, preferred string) (int, []byte, string, string) {
	order := u.authOrder(preferred)
	if u.APIKey == "" {
		order = order[:1]
	}
	var status int
	var data []byte
	var why, used string
	for _, a := range order {
		status, data, why = s.fetchList(ctx, u, endpoint, a)
		used = a
		if status != http.StatusUnauthorized && status != http.StatusForbidden {
			break
		}
	}
	return status, data, why, used
}

// restOfPages đọc các trang sau của một danh sách có phân trang (Gemini mặc định
// 50 model một trang) và gộp lại thành một thân.
func (s *Service) restOfPages(ctx context.Context, u upstream, endpoint, auth string, first []byte) []byte {
	pages := [][]byte{first}
	next := extraprov.NextPageURL(endpoint, first)
	for i := 1; next != "" && i < extraprov.MaxModelPages; i++ {
		status, data, _ := s.fetchList(ctx, u, next, auth)
		if status != http.StatusOK {
			break
		}
		pages = append(pages, data)
		next = extraprov.NextPageURL(next, data)
	}
	return extraprov.MergeModelPages(pages)
}

// fetchList đọc thân một địa chỉ danh sách. why là lý do khi không đọc được.
func (s *Service) fetchList(ctx context.Context, u upstream, endpoint, auth string) (int, []byte, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, nil, scrub(err.Error())
	}
	for k, v := range u.Headers {
		req.Header.Set(k, v)
	}
	setAuth(req.Header, auth, u.APIKey)
	resp, err := s.clients.For(u.ProxyURL).Do(req)
	if err != nil {
		return 0, nil, scrub(err.Error())
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxListBytes+1))
	switch {
	case err != nil:
		return resp.StatusCode, nil, scrub(err.Error())
	case len(data) > maxListBytes:
		return resp.StatusCode, nil, fmt.Sprintf("danh sách vượt %d MB", maxListBytes>>20)
	case resp.StatusCode != http.StatusOK:
		return resp.StatusCode, nil, errorMessage(data, resp.StatusCode)
	}
	return resp.StatusCode, data, ""
}

// listedModel đọc tên và giá niêm yết của một mục. Giá theo khuôn của OpenCode
// (cost.text.input.price, USD mỗi triệu token) hoặc của OpenRouter
// (pricing.prompt, USD mỗi token, dạng chuỗi).
func listedModel(e map[string]json.RawMessage) ListedModel {
	m := ListedModel{ID: entryID(e)}
	if _, hasID := e["id"]; hasID {
		_ = json.Unmarshal(e["name"], &m.Name)
	}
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
	var or struct {
		Prompt     json.Number `json:"prompt"`
		Completion json.Number `json:"completion"`
	}
	if raw, ok := e["pricing"]; ok && m.InputPrice == nil && json.Unmarshal(raw, &or) == nil {
		if v, err := or.Prompt.Float64(); err == nil {
			v *= 1e6
			m.InputPrice = &v
		}
		if v, err := or.Completion.Float64(); err == nil {
			v *= 1e6
			m.OutputPrice = &v
		}
	}
	return m
}
