package rerank

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

type respFormat int

const (
	formatStandard respFormat = iota
	formatCohereV2
	formatVoyage
)

type rerankRequest struct {
	model           string
	query           string
	docs            []string
	topN            int
	returnDocuments bool
	maxTokensPerDoc int
	truncation      *bool
	format          respFormat
}

func parseRerankRequest(body []byte, path, userAgent string) (rerankRequest, error) {
	var raw struct {
		Model           string            `json:"model"`
		Query           string            `json:"query"`
		Documents       []json.RawMessage `json:"documents"`
		Texts           []string          `json:"texts"`
		TopN            *int              `json:"top_n"`
		TopK            *int              `json:"top_k"`
		ReturnDocuments *bool             `json:"return_documents"`
		ReturnText      *bool             `json:"return_text"`
		MaxTokensPerDoc *int              `json:"max_tokens_per_doc"`
		Truncation      *bool             `json:"truncation"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return rerankRequest{}, errors.New("thân request không phải JSON hợp lệ")
	}
	model := strings.TrimSpace(raw.Model)
	if model == "" {
		return rerankRequest{}, errors.New("thiếu tên model")
	}
	query := strings.TrimSpace(raw.Query)
	if query == "" {
		return rerankRequest{}, errors.New("thiếu chuỗi truy vấn query")
	}
	docs := make([]string, 0, len(raw.Documents)+len(raw.Texts))
	for i, item := range raw.Documents {
		txt, ok := docToText(item)
		if !ok {
			return rerankRequest{}, fmt.Errorf("mục documents[%d] không phải chuỗi hay đối tượng chứa văn bản", i)
		}
		docs = append(docs, txt)
	}
	if len(docs) == 0 && len(raw.Texts) > 0 {
		docs = append(docs, raw.Texts...)
	}
	if len(docs) == 0 {
		return rerankRequest{}, errors.New("thiếu danh sách tài liệu documents")
	}
	if raw.TopN != nil && *raw.TopN <= 0 {
		return rerankRequest{}, errors.New("top_n phải lớn hơn 0")
	}
	if raw.TopK != nil && *raw.TopK <= 0 {
		return rerankRequest{}, errors.New("top_k phải lớn hơn 0")
	}
	topN := 0
	if raw.TopN != nil {
		topN = *raw.TopN
	} else if raw.TopK != nil {
		topN = *raw.TopK
	}
	retDocs := false
	if raw.ReturnDocuments != nil && *raw.ReturnDocuments {
		retDocs = true
	} else if raw.ReturnText != nil && *raw.ReturnText {
		retDocs = true
	}
	maxTokDoc := 0
	if raw.MaxTokensPerDoc != nil && *raw.MaxTokensPerDoc > 0 {
		maxTokDoc = *raw.MaxTokensPerDoc
	}

	pathOnly := strings.ToLower(path)
	if i := strings.IndexByte(pathOnly, '?'); i >= 0 {
		pathOnly = pathOnly[:i]
	}
	format := formatStandard
	switch {
	case strings.HasSuffix(pathOnly, "/v2/rerank"):
		format = formatCohereV2
	case strings.Contains(strings.ToLower(userAgent), "voyage") || (raw.TopK != nil && raw.TopN == nil):
		format = formatVoyage
	}

	return rerankRequest{
		model:           model,
		query:           raw.Query,
		docs:            docs,
		topN:            topN,
		returnDocuments: retDocs,
		maxTokensPerDoc: maxTokDoc,
		truncation:      raw.Truncation,
		format:          format,
	}, nil
}

func docToText(raw json.RawMessage) (string, bool) {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s, true
	}
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil || len(obj) == 0 {
		return "", false
	}
	if t, ok := obj["text"].(string); ok {
		return t, true
	}
	ks := make([]string, 0, len(obj))
	for k := range obj {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	var parts []string
	hasStr := false
	for _, k := range ks {
		if v, ok := obj[k].(string); ok {
			hasStr = true
			if v != "" {
				parts = append(parts, v)
			}
		}
	}
	if !hasStr {
		return "", false
	}
	return strings.Join(parts, " "), true
}

type rankedItem struct {
	Index int
	Score float64
}

func formatClientResponse(req rerankRequest, reqID string, res callResult) ([]byte, error) {
	if len(res.items) == 0 {
		return nil, errors.New("nhà cung cấp không trả kết quả xếp hạng nào")
	}
	for _, it := range res.items {
		if it.Index < 0 || it.Index >= len(req.docs) {
			return nil, fmt.Errorf("chỉ số kết quả %d vượt biên danh sách tài liệu (%d)", it.Index, len(req.docs))
		}
	}
	items := append([]rankedItem(nil), res.items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].Score > items[j].Score })
	if req.topN > 0 && len(items) > req.topN {
		items = items[:req.topN]
	}

	switch req.format {
	case formatCohereV2:
		results := make([]map[string]any, 0, len(items))
		for _, it := range items {
			row := map[string]any{
				"index":           it.Index,
				"relevance_score": it.Score,
			}
			if req.returnDocuments {
				row["document"] = map[string]string{"text": req.docs[it.Index]}
			}
			results = append(results, row)
		}
		meta := map[string]any{
			"api_version": map[string]string{"version": "2"},
		}
		if res.searchUnits > 0 {
			meta["billed_units"] = map[string]int64{"search_units": res.searchUnits}
		}
		if res.tokens > 0 {
			meta["tokens"] = map[string]int64{"input_tokens": res.tokens}
		}
		return json.Marshal(map[string]any{
			"id":      reqID,
			"results": results,
			"meta":    meta,
		})

	case formatVoyage:
		data := make([]map[string]any, 0, len(items))
		for _, it := range items {
			row := map[string]any{
				"index":           it.Index,
				"relevance_score": it.Score,
			}
			if req.returnDocuments {
				row["document"] = req.docs[it.Index]
			}
			data = append(data, row)
		}
		return json.Marshal(map[string]any{
			"object": "list",
			"data":   data,
			"model":  req.model,
			"usage":  map[string]int64{"total_tokens": res.tokens},
		})

	default:
		results := make([]map[string]any, 0, len(items))
		for _, it := range items {
			row := map[string]any{
				"index":           it.Index,
				"relevance_score": it.Score,
			}
			if req.returnDocuments {
				row["document"] = map[string]string{"text": req.docs[it.Index]}
			}
			results = append(results, row)
		}
		usage := map[string]int64{
			"total_tokens":  res.tokens,
			"prompt_tokens": res.tokens,
		}
		if res.searchUnits > 0 {
			usage["search_units"] = res.searchUnits
		}
		return json.Marshal(map[string]any{
			"id":      reqID,
			"model":   req.model,
			"results": results,
			"usage":   usage,
		})
	}
}
