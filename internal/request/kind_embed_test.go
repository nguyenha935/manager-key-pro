package request

import "testing"

func TestLoaiRequestTheoDuongDan(t *testing.T) {
	cases := map[string]string{
		"/v1/messages":                                   KindChat,
		"/v1/chat/completions":                           KindChat,
		"/v1/messages/count_tokens":                      KindCount,
		"/v1beta/models/gemini-3:countTokens":            KindCount,
		"/v1/embeddings":                                 KindEmbed,
		"/user/v1/embeddings":                            KindEmbed,
		"/v1beta/models/gemini-embedding-2:embedContent": KindEmbed,
		"/v1beta/models/x:batchEmbedContents":            KindEmbed,
		// Một tên model chứa "embeddings" không biến lượt chat thành embed.
		"/v1/chat/completions?model=embeddings": KindChat,
		"/v1/rerank":                            KindRerank,
		"/v2/rerank":                            KindRerank,
		"/rerank":                               KindRerank,
		"/user/v1/rerank":                       KindRerank,
		"/user/v2/rerank":                       KindRerank,
		"/v1/chat/completions?model=rerank":     KindChat,
	}
	for path, want := range cases {
		if got := KindFromPath(path); got != want {
			t.Errorf("%s: %s, muốn %s", path, got, want)
		}
	}
}
