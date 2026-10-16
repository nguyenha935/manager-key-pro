package pricing

import "testing"

// TestLoaiModelLitellmDiVaoBangVaNhanRaEmbedding canh tầng thứ hai của phép nhận
// model embedding: một tên không nói gì (không chứa "embed") nhưng litellm khai
// mode embedding. Loại model phải sống qua phép gộp hàng của nguồn và đi vào
// bảng cùng lần thay bảng giá.
func TestLoaiModelLitellmDiVaoBangVaNhanRaEmbedding(t *testing.T) {
	db := newDB(t)
	raw := []byte(`{
		"acme/vector-large": {"input_cost_per_token": 0.0000001, "output_cost_per_token": 0, "mode": "embedding"},
		"vector-large": {"input_cost_per_token": 0.0000002, "output_cost_per_token": 0},
		"talker-7": {"input_cost_per_token": 0.000001, "output_cost_per_token": 0.000002, "mode": "chat"}
	}`)
	rows, err := parseLiteLLM(raw)
	if err != nil {
		t.Fatalf("đọc bảng giá: %v", err)
	}
	if err := replaceSource(db, "litellm", rows); err != nil {
		t.Fatalf("thay bảng giá: %v", err)
	}
	if ok, why := IsEmbedding(db, "vector-large"); !ok || why != EmbeddingByLiteLLM {
		t.Errorf("vector-large: (%v, %q), muốn (true, litellm)", ok, why)
	}
	if ok, _ := IsEmbedding(db, "talker-7"); ok {
		t.Errorf("model chat bị coi là embedding")
	}
	// Khớp theo tên sau dấu gạch chéo, không theo nửa chữ.
	if ok, _ := IsEmbedding(db, "large"); ok {
		t.Errorf("nửa tên 'large' khớp nhầm acme/vector-large")
	}
	if ok, why := IsEmbedding(db, "text-embedding-3-small"); !ok || why != EmbeddingByName {
		t.Errorf("tên có embed: (%v, %q), muốn (true, name)", ok, why)
	}
	// Đồng bộ lần sau không còn khai mode thì loại model cũ phải đi theo.
	if err := replaceSource(db, "litellm", nil); err != nil {
		t.Fatalf("thay bảng giá rỗng: %v", err)
	}
	if ok, _ := IsEmbedding(db, "vector-large"); ok {
		t.Errorf("loại model của lần đồng bộ cũ còn sót")
	}
}
