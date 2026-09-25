package pricing

import (
	"strconv"
	"strings"
	"testing"

	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// TestAnhChupMangPhienBanCachDem: mỗi dòng chốt phải nói nó được đếm theo luật
// nào, dù bên gọi không điền.
func TestAnhChupMangPhienBanCachDem(t *testing.T) {
	got := Snapshot(Resolved{}, 1, TokenRatio{Input: 3.7, Output: 2.6})
	want := `"version":` + strconv.Itoa(tokens.CountingVersion)
	if !strings.Contains(got, want) {
		t.Fatalf("ảnh chụp thiếu %s: %s", want, got)
	}
}
