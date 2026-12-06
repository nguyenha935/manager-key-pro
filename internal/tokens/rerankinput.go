package tokens

import (
	"encoding/json"
	"sort"
	"strings"
	"unicode/utf8"
)

// MeasureRerankInput đo thân request rerank theo kiến trúc cross-encoder: mỗi
// tài liệu đi cặp với query qua bộ mã hoá, nên số ký tự ước lượng là
// len(docs)*runes(query) + sum(runes(doc_i)), còn Bytes là tổng byte chữ thật
// của query cộng các tài liệu (bỏ vỏ JSON).
//
// Nhận cả mảng documents (chuỗi hoặc object kiểu Cohere) lẫn texts (TEI). Trả
// false khi JSON không đọc được hoặc không có tài liệu nào để người gọi rơi về
// MeasureBody.
func MeasureRerankInput(body []byte) (BodySize, bool) {
	if len(body) == 0 {
		return BodySize{}, false
	}
	var raw struct {
		Query     string            `json:"query"`
		Documents []json.RawMessage `json:"documents"`
		Texts     []string          `json:"texts"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return BodySize{}, false
	}
	docs := make([]string, 0, len(raw.Documents)+len(raw.Texts))
	for _, item := range raw.Documents {
		if text, ok := rerankDocText(item); ok {
			docs = append(docs, text)
		}
	}
	if len(docs) == 0 && len(raw.Texts) > 0 {
		docs = append(docs, raw.Texts...)
	}
	if len(docs) == 0 {
		return BodySize{}, false
	}
	qBytes := int64(len(raw.Query))
	qRunes := int64(utf8.RuneCountInString(raw.Query))
	totalBytes := qBytes
	totalChars := int64(len(docs)) * qRunes
	for _, d := range docs {
		totalBytes += int64(len(d))
		totalChars += int64(utf8.RuneCountInString(d))
	}
	return BodySize{Bytes: totalBytes, Chars: totalChars}, true
}

func rerankDocText(raw json.RawMessage) (string, bool) {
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
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var parts []string
	hasStr := false
	for _, k := range keys {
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
