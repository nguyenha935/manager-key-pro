// Command ratiocheck chạy phép đo tỷ lệ trên một BẢN SAO cơ sở dữ liệu và in
// kết quả, để đối chiếu trước khi deploy.
package main

import (
	"flag"
	"fmt"
	"os"
	"sort"

	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

func main() {
	path := flag.String("db", "", "bản sao cơ sở dữ liệu")
	flag.Parse()
	if *path == "" || *path == "/root/cliproxyapi/mkp.db" {
		fmt.Fprintln(os.Stderr, "phải trỏ vào một BẢN SAO, không phải bản đang chạy")
		os.Exit(1)
	}
	db, err := store.Open(*path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mở cơ sở dữ liệu: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()

	state, err := request.MeasureRatios(db)
	if err != nil {
		fmt.Fprintf(os.Stderr, "đo tỷ lệ: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("bản chung: vào %.3f, ra %.3f, nguồn %q\n",
		state.Global.Input, state.Global.Output, state.Global.Source)
	fmt.Printf("mẫu chung: vào %d, ra %d\n", state.Samples["vào"], state.Samples["ra"])
	fmt.Printf("\n%-34s %8s %8s %7s\n", "model | định dạng", "vào", "ra", "mẫu")
	keys := make([]string, 0, len(state.ByModel))
	for k := range state.ByModel {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		return state.Samples[keys[i]] > state.Samples[keys[j]]
	})
	for _, k := range keys {
		r := state.ByModel[k]
		fmt.Printf("%-34s %8.3f %8.3f %7d\n", k, r.Input, r.Output, state.Samples[k])
	}
	if len(keys) == 0 {
		fmt.Println("(không cặp nào đủ mẫu hoặc đủ gọn)")
	}
}
