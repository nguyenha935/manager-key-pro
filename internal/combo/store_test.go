package combo

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// TestLuatLuuCombo: combo sai thì không lưu, và lưu hỏng thì không đổi gì.
func TestLuatLuuCombo(t *testing.T) {
	s, _ := kho(t, đặt("con", Priority, "a"), đặt("cha", Priority, "con", "b"))
	cha, _ := s.Book().Find("cha")
	con, _ := s.Book().Find("con")
	với := func(f func(*Combo)) Combo { c := đặt("moi", Priority, "a", "b"); f(&c); return c }
	sai := map[string]Combo{
		"thiếu tên":           với(func(c *Combo) { c.Alias = " " }),
		"tên có ngoặc":        với(func(c *Combo) { c.Alias = "moi(high)" }),
		"tên có khoảng trắng": với(func(c *Combo) { c.Alias = "mo i" }),
		"tên quá dài":         với(func(c *Combo) { c.Alias = strings.Repeat("a", maxName+1) }),
		"trùng tên":           với(func(c *Combo) { c.Alias = "CHA" }),
		"tên đang là model":   với(func(c *Combo) { c.Alias = "B" }),
		"không model nào":     với(func(c *Combo) { c.Targets = nil }),
		"model rỗng":          với(func(c *Combo) { c.Targets[1].Model = "" }),
		"model trùng":         với(func(c *Combo) { c.Targets[1].Model = "A" }),
		"cách chọn lạ":        với(func(c *Combo) { c.Strategy = "random" }),
		"cooldown 0":          với(func(c *Combo) { c.CooldownSeconds = 0 }),
		"cooldown quá dài":    với(func(c *Combo) { c.CooldownSeconds = maxCooldown + 1 }),
		"tỷ trọng âm":         với(func(c *Combo) { c.Targets[0].Weight = -1 }),
		"combo con có mức":    với(func(c *Combo) { c.Targets[0].Model = "con(high)" }),
		"chứa chính nó":       {ID: cha.ID, Strategy: Priority, CooldownSeconds: 60, Targets: []Target{{Model: "cha"}}},
		"vòng qua combo con":  {ID: con.ID, Strategy: Priority, CooldownSeconds: 60, Targets: []Target{{Model: "cha"}}},
	}
	trước := s.Book()
	for tên, c := range sai {
		if _, err := s.Save(c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", tên, err)
		}
	}
	if s.Book() != trước {
		t.Error("lưu hỏng mà bảng trong bộ nhớ đã đổi")
	}
	if _, err := s.Delete(con.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("xoá combo đang nằm trong combo khác: %v", err)
	}
	for _, err := range []error{
		func() error { _, err := s.Delete("khong-co"); return err }(),
		func() error { _, err := s.SetEnabled("khong-co", true); return err }(),
		func() error { _, err := s.Save(Combo{ID: "khong-co"}); return err }(),
	} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("mã lạ: %v", err)
		}
	}
}

// TestLuatDocLaiNhuDaLuu: mở lại từ DB ra đúng thứ đã lưu, kể cả thứ tự, và combo con đi theo mã
// chứ không theo tên.
func TestLuatDocLaiNhuDaLuu(t *testing.T) {
	s, _ := kho(t, đặt("Con", Priority, "a"), đặt("cha", RoundRobin, "z", "con", "m(high)"))
	cha, _ := s.Book().Find("CHA")
	sửa := *cha
	sửa.Alias, sửa.Description = "tên khác bị bỏ qua", "ghi chú"
	sửa.Targets = []Target{{Model: "m(high)", Weight: 5}, {Model: "con"}, {Model: "z"}}
	if _, err := s.Save(sửa); err != nil {
		t.Fatal(err)
	}
	mới, err := Open(s.db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(mới.Book().All(), s.Book().All()) {
		t.Fatalf("đọc lại %+v khác bộ nhớ %+v", mới.Book().All(), s.Book().All())
	}
	c, _ := mới.Book().Find("cha")
	if c.Alias != "cha" || c.CreatedAt != cha.CreatedAt || c.Description != "ghi chú" ||
		c.Targets[0].Model != "m(high)" || c.Targets[0].Weight != 5 || c.Targets[1].Model != "Con" || c.Targets[1].Kind != KindCombo {
		t.Fatalf("%+v", c)
	}
	if got := mới.Targets("cha(low)"); !reflect.DeepEqual(got, []string{"m(high)", "a", "z"}) {
		t.Fatalf("trải ra %v", got)
	}
}

// TestLuatDemLuot: mọi lượt được đếm đúng một lần dù xả lúc nào, ghi hỏng thì không mất, và số lượt
// của combo đã xoá đi theo nó.
func TestLuatDemLuot(t *testing.T) {
	s, now := kho(t, đặt("combo-a", Priority, "a", "b"))
	h := newCPA(map[string]cách{"a": {err: &Error{Status: 503, Message: "x"}}, "b": được(dữLiệu)})
	xem := func() []TargetView {
		t.Helper()
		v, err := s.Views(store.Now())
		if err != nil {
			t.Fatal(err)
		}
		return v[0].Targets
	}
	gọi(t, s, h, false, "combo-a")
	if v := xem(); v[0].CoolingSeconds != 60 || v[1].CoolingSeconds != 0 {
		t.Fatalf("cooldown trên màn hình: %+v", v)
	}
	gọi(t, s, h, true, "combo-a")
	*now = now.Add(time.Minute)
	if _, err := s.db.SQL().Exec(`ALTER TABLE combo_target_days RENAME TO tam`); err != nil {
		t.Fatal(err)
	}
	gọi(t, s, h, false, "combo-a")
	if err := s.Flush(); err == nil {
		t.Fatal("ghi hỏng mà không báo lỗi")
	}
	if _, err := s.db.SQL().Exec(`ALTER TABLE tam RENAME TO combo_target_days`); err != nil {
		t.Fatal(err)
	}
	v := xem()
	if a, b := v[0].tally, v[1].tally; a.Failed != 2 || a.Skipped != 1 || a.LastStatus != 503 || a.LastError != "x" || a.LastErrorAt == 0 || b.OK != 3 {
		t.Fatalf("a %+v, b %+v", a, b)
	}
	c, _ := s.Book().Find("combo-a")
	if err := s.Purge(store.Now() + 48*time.Hour.Milliseconds()); err != nil {
		t.Fatal(err)
	}
	if v := xem(); v[1].OK != 0 {
		t.Fatalf("dọn quá hạn mà còn %+v", v[1].tally)
	}
	gọi(t, s, h, false, "combo-a")
	if _, err := s.Delete(c.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.Flush(); err != nil {
		t.Fatalf("số lượt của combo vừa xoá: %v", err)
	}
	var n int
	if err := s.db.SQL().QueryRow(`SELECT (SELECT COUNT(*) FROM combo_target_days) + (SELECT COUNT(*) FROM combo_targets)`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("combo đã xoá còn để lại %d hàng (%v)", n, err)
	}
}

// TestLuatBatLaiXoaCooldown: sửa combo không làm mất cooldown của model vẫn còn trong đó; tắt rồi
// bật lại thì mọi cooldown về không.
func TestLuatBatLaiXoaCooldown(t *testing.T) {
	s, _ := kho(t, đặt("combo-a", Priority, "a", "b"))
	h := newCPA(map[string]cách{"a": {err: &Error{Status: 503, Message: "x"}}, "b": được(dữLiệu)})
	gọi(t, s, h, false, "combo-a")
	c, _ := s.Book().Find("combo-a")
	sửa := *c
	sửa.Targets = []Target{{Model: "c"}, {Model: "a"}, {Model: "b"}}
	c, err := s.Save(sửa)
	if err != nil || s.state.wait(c, c.Targets[1]) == 0 {
		t.Fatalf("thêm một model làm mất cooldown của model đang hỏng (%v)", err)
	}
	for _, on := range []bool{false, true} {
		if c, err = s.SetEnabled(c.ID, on); err != nil || c.Enabled != on {
			t.Fatal(err)
		}
	}
	if s.state.wait(c, c.Targets[1]) != 0 {
		t.Fatal("tắt bật lại mà cooldown còn nguyên")
	}
}

const cấuHìnhNhập = `
plugins:
  configs:
    model-router:
      enabled: false
      fallback:
        no_fallback_on_status: [429]
      routes:
        - alias: cha
          strategy: priority
          cooldown_seconds: 30
          targets:
            - model: m1
              weight: 1
            - group: con
            - provider: codex
              model: m2
            - family: openai
              model: m2
        - alias: con
          strategy: round-robin
          targets:
            - model: m3
              weight: 4
            - model: m1
        - alias: da-co
          models: [m9]
`

// TestLuatNhap: nhập từ model-router giữ đúng thứ tự, cách chọn, cooldown, lồng nhau; bỏ phần khoá
// nguồn và nói ra; mọi combo tạo ở trạng thái tắt; hỏng một cái thì không tạo cái nào.
func TestLuatNhap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(cấuHìnhNhập), 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := kho(t, đặt("da-co", Priority, "m9"))
	xem, err := s.Preview(path)
	if err != nil || !xem.Found || xem.Active || len(xem.Combos) != 3 || len(xem.Notes) != 1 {
		t.Fatalf("%+v %v", xem, err)
	}
	if cha := xem.Combos[0]; len(cha.Notes) != 3 || cha.Exists || !xem.Combos[2].Exists {
		t.Fatalf("ghi chú %v", cha.Notes)
	}
	for tên, chọn := range map[string][]string{
		"thiếu combo con": {"cha"}, "tên lạ": {"con", "khong-co"}, "đã có": {"con", "da-co"}, "không chọn gì": nil,
	} {
		if _, err := s.Import(path, chọn); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", tên, err)
		}
	}
	if n := len(s.Book().All()); n != 1 {
		t.Fatalf("nhập hỏng mà đã có %d combo", n)
	}
	made, err := s.Import(path, []string{"cha", "con"})
	if err != nil || len(made) != 2 {
		t.Fatal(made, err)
	}
	cha, _ := s.Book().Find("cha")
	con, _ := s.Book().Find("con")
	if cha.Enabled || con.Enabled || cha.CooldownSeconds != 30 || con.CooldownSeconds != DefaultCooldown || con.Strategy != RoundRobin {
		t.Fatalf("%+v\n%+v", cha, con)
	}
	muốn := []Target{{Kind: KindModel, Model: "m1", Weight: 1}, {Kind: KindCombo, Model: "con", Weight: 1, child: con.ID}, {Kind: KindModel, Model: "m2", Weight: 2}}
	if !reflect.DeepEqual(cha.Targets, muốn) || con.Targets[0].Weight != 4 {
		t.Fatalf("%+v", cha.Targets)
	}
	if s.Owns("cha") || s.Targets("cha") != nil {
		t.Fatal("combo vừa nhập đang tắt mà đã nhận tên gọi")
	}
	if _, err := s.Preview(filepath.Join(t.TempDir(), "khong-co.yaml")); !errors.Is(err, ErrNoRouter) {
		t.Fatalf("thiếu tệp: %v", err)
	}
}

// TestLuatDocModelRouter: hai cách đọc cùng một khối cấu hình phải nói cùng một điều về việc combo
// trỏ tới những model nào.
func TestLuatDocModelRouter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(strings.Replace(cấuHìnhNhập, "enabled: false", "enabled: true", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	r := NewRouter(func() string { return path })
	s, _ := kho(t)
	if _, err := s.Import(path, []string{"cha", "con", "da-co"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range s.Book().All() {
		if got, muốn := r.Targets(c.Alias), s.Book().Leaves(c); !reflect.DeepEqual(got, muốn) {
			t.Errorf("%s: đọc cấu hình ra %v, nhập ra %v", c.Alias, got, muốn)
		}
	}
}
