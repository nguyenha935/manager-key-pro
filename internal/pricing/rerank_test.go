package pricing

import (
	"path/filepath"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func TestIsRerankTheoTenVaLiteLLM(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "mkp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	if _, err := db.SQL().Exec(`
		INSERT INTO model_modes (source, model, mode)
		VALUES ('litellm', 'jina_ai/jina-colbert-v2', 'rerank'),
		       ('litellm', 'baai/bge-reranker-v2-m3', 'rerank'),
		       ('litellm', 'openai/text-embedding-3-small', 'embedding')`); err != nil {
		t.Fatal(err)
	}

	if ok, why := IsRerank(db, "rerank-v3.5"); !ok || why != RerankByName {
		t.Fatalf("rerank-v3.5: (%v, %q), muốn (true, name)", ok, why)
	}
	if ok, why := IsRerank(db, "bge-reranker-v2-m3"); !ok || why != RerankByName {
		t.Fatalf("bge-reranker-v2-m3: (%v, %q), muốn (true, name)", ok, why)
	}
	if ok, why := IsRerank(db, "jina-colbert-v2"); !ok || why != RerankByLiteLLM {
		t.Fatalf("jina-colbert-v2: (%v, %q), muốn (true, litellm)", ok, why)
	}
	if ok, _ := IsRerank(db, "text-embedding-3-small"); ok {
		t.Fatalf("text-embedding-3-small không phải rerank")
	}
	if ok, _ := IsRerank(db, "gpt-5"); ok {
		t.Fatalf("gpt-5 không phải rerank")
	}
}
