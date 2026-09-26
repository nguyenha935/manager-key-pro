// Command estcheck đo độ chuẩn của số tự đếm, tức con số chốt tiền khi nhà
// cung cấp không khai.
//
// Tỷ lệ ký tự trên token HỌC trên dòng chốt trước mốc, rồi đem đoán các lượt
// SAU mốc và so với lời khai của nhà cung cấp. Đo trên chính dữ liệu đã học thì
// phép đo chấm điểm cho chính nó.
//
// Hai chế độ:
//
//	-db <bản sao>              so trên dòng chốt có lời khai sau mốc
//	-db <bản sao> -logs <thư mục log gốc>
//	                           so ba nguồn trên log gốc của máy chủ: số máy
//	                           chủ tự đếm ở khung mở đầu (tiktoken o200k), số
//	                           tự đếm của plugin, và lời khai ở khung cuối
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

const liveDB = "/root/cliproxyapi/mkp.db"

// lech là dãy sai số tương đối (ước lượng/lời khai - 1) cùng tổng hai phía.
type lech struct {
	errs          []float64
	sumEst, sumOK float64
}

func (l *lech) add(est, truth float64) {
	if truth <= 0 || est <= 0 {
		return
	}
	l.errs = append(l.errs, est/truth-1)
	l.sumEst += est
	l.sumOK += truth
}

func (l *lech) String() string {
	if len(l.errs) == 0 {
		return "n=0"
	}
	s := append([]float64(nil), l.errs...)
	sort.Float64s(s)
	at := func(p float64) float64 { return 100 * s[int(p*float64(len(s)-1))] }
	trong := func(b float64) float64 {
		n := 0
		for _, x := range s {
			if math.Abs(x) <= b {
				n++
			}
		}
		return 100 * float64(n) / float64(len(s))
	}
	return fmt.Sprintf("n=%5d trung vị %+6.1f%% p10 %+6.1f%% p90 %+6.1f%% ±10%% %5.1f%% ±25%% %5.1f%% tổng %+6.1f%%",
		len(s), at(.5), at(.1), at(.9), trong(.10), trong(.25), 100*(l.sumEst/l.sumOK-1))
}

func main() {
	path := flag.String("db", "", "bản sao cơ sở dữ liệu")
	moc := flag.Int64("moc", 0, "mốc mili giây; 0 là 48 giờ trước")
	logs := flag.String("logs", "", "thư mục log gốc của máy chủ")
	flag.Parse()
	if *path == "" || filepath.Clean(*path) == liveDB {
		fmt.Fprintln(os.Stderr, "phải trỏ -db vào một BẢN SAO, không phải bản đang chạy")
		os.Exit(1)
	}
	db, err := store.Open(*path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mở cơ sở dữ liệu: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = db.Close() }()
	if *moc == 0 {
		*moc = time.Now().Add(-48 * time.Hour).UnixMilli()
	}
	state, err := request.MeasureRatiosBefore(db, *moc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "đo tỷ lệ: %v\n", err)
		os.Exit(1)
	}
	tokens.SetState(state)
	fmt.Printf("tỷ lệ học trên dòng chốt trước %s\n\n", time.UnixMilli(*moc).Format("2006-01-02 15:04"))
	if *logs != "" {
		soLogGoc(*logs, *moc)
		return
	}
	soDongChot(db, *moc)
}

// soDongChot so số tự đếm với lời khai trên dòng chốt đã phục vụ sau mốc.
func soDongChot(db *store.DB, moc int64) {
	rows, err := db.SQL().Query(`
		SELECT COALESCE(s.model, ''), COALESCE(r.source_format, ''), r.request_chars,
		       s.uncached_input + s.cache_read + s.cache_write, s.served_chars, s.output + s.reasoning,
		       COALESCE(a.attachment_chars, 0)
		  FROM settlements s JOIN requests r ON r.request_id = s.request_id
		  LEFT JOIN request_attachments a ON a.request_id = r.request_id
		 WHERE s.token_source = 'upstream' AND s.kind = 'served' AND s.settled_at >= ?`, moc)
	if err != nil {
		fmt.Fprintf(os.Stderr, "đọc dòng chốt: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = rows.Close() }()
	vao, ra := map[string]*lech{"TẤT CẢ": {}}, map[string]*lech{"TẤT CẢ": {}}
	boQua := 0
	for rows.Next() {
		var model, format string
		var reqChars, inTok, served, outTok, att int64
		if rows.Scan(&model, &format, &reqChars, &inTok, &served, &outTok, &att) != nil {
			continue
		}
		// Thân có đính kèm: số ký tự đã trừ phần ảnh mà lời khai gồm cả token
		// ảnh, nên phép so không nói gì về tỷ lệ.
		if att > 0 {
			boQua++
			continue
		}
		k := model + "|" + format
		for _, key := range []string{"TẤT CẢ", k} {
			if vao[key] == nil {
				vao[key], ra[key] = &lech{}, &lech{}
			}
			vao[key].add(float64(tokens.EstimateFrom(reqChars, format, model, false)), float64(inTok))
			// Dưới 50 token ra thì một vài ký tự lệch đã thành hàng chục phần trăm.
			if outTok >= 50 {
				ra[key].add(float64(tokens.EstimateFrom(served, format, model, true)), float64(outTok))
			}
		}
	}
	in(vao, ra, boQua)
}

func in(vao, ra map[string]*lech, boQua int) {
	keys := make([]string, 0, len(vao))
	for k := range vao {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "TẤT CẢ" || keys[j] == "TẤT CẢ" {
			return keys[i] == "TẤT CẢ"
		}
		return len(vao[keys[i]].errs) > len(vao[keys[j]].errs)
	})
	for _, k := range keys {
		if len(vao[k].errs) < 15 {
			continue
		}
		fmt.Printf("%-40s VÀO %s\n%-40s RA  %s\n", k, vao[k], "", ra[k])
	}
	fmt.Printf("(bỏ %d lượt có đính kèm)\n", boQua)
}

// soLogGoc so ba nguồn chiều vào trên log gốc v1-messages sau mốc: số máy chủ
// tự đếm ở message_start, số tự đếm của plugin từ thân request, và lời khai ở
// khung cuối. Chỉ lấy luồng máy chủ đã dịch (khung mở đầu có số, khung sau khai
// lại), vì chỉ ở đó khung mở đầu là số máy chủ tự đếm.
func soLogGoc(dir string, moc int64) {
	files, _ := filepath.Glob(filepath.Join(dir, "v1-messages-*.log"))
	mayChu, plugin := map[string]*lech{"TẤT CẢ": {}}, map[string]*lech{"TẤT CẢ": {}}
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil || st.ModTime().UnixMilli() < moc {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		// Nhà cung cấp gốc Claude tự gửi khung mở đầu, và con số ở đó là lời
		// khai thật chứ không phải số máy chủ tự đếm.
		if goiThangClaude(section(raw, "API REQUEST 1")) {
			continue
		}
		body, resp := section(raw, "REQUEST BODY"), section(raw, "RESPONSE")
		moDau, cuoi, ok := chieuVao(resp)
		if !ok {
			continue
		}
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(bytes.TrimSpace(body), &req)
		kc := tokens.MeasureBody(body)
		if kc.AttachmentChars > 0 {
			continue
		}
		est := float64(tokens.EstimateFrom(kc.Chars, "claude", req.Model, false))
		for _, key := range []string{"TẤT CẢ", req.Model + "|claude"} {
			if mayChu[key] == nil {
				mayChu[key], plugin[key] = &lech{}, &lech{}
			}
			mayChu[key].add(float64(moDau), float64(cuoi))
			plugin[key].add(est, float64(cuoi))
		}
	}
	keys := make([]string, 0, len(mayChu))
	for k := range mayChu {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i] == "TẤT CẢ" || keys[j] == "TẤT CẢ" {
			return keys[i] == "TẤT CẢ"
		}
		return len(mayChu[keys[i]].errs) > len(mayChu[keys[j]].errs)
	})
	for _, k := range keys {
		if len(mayChu[k].errs) < 15 {
			continue
		}
		fmt.Printf("%-40s MÁY CHỦ o200k %s\n%-40s PLUGIN        %s\n", k, mayChu[k], "", plugin[k])
	}
}

// goiThangClaude nói lượt gọi lên nhà cung cấp dùng chính giao thức Messages.
func goiThangClaude(api []byte) bool {
	for _, line := range strings.Split(string(api), "\n") {
		if strings.Contains(line, "URL:") {
			return strings.Contains(line, "/messages")
		}
	}
	return false
}

// section trả phần thân của một mốc "=== TÊN ===" trong tệp log gốc.
func section(raw []byte, name string) []byte {
	head := []byte("=== " + name + " ===")
	i := bytes.Index(raw, head)
	if i < 0 {
		return nil
	}
	rest := raw[i+len(head):]
	if j := bytes.Index(rest, []byte("\n=== ")); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// chieuVao đọc token vào ở khung message_start và TỔNG chiều vào ở khung khai
// lại cuối cùng sau nó.
func chieuVao(resp []byte) (moDau, cuoi int64, ok bool) {
	type use struct {
		Input      *int64 `json:"input_tokens"`
		CacheRead  int64  `json:"cache_read_input_tokens"`
		CacheWrite int64  `json:"cache_creation_input_tokens"`
	}
	var frame struct {
		Type    string `json:"type"`
		Usage   *use   `json:"usage"`
		Message *struct {
			Usage *use `json:"usage"`
		} `json:"message"`
	}
	sawStart := false
	sc := bufio.NewScanner(bytes.NewReader(resp))
	sc.Buffer(nil, 64<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		frame.Type, frame.Usage, frame.Message = "", nil, nil
		if json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &frame) != nil {
			continue
		}
		if frame.Type == "message_start" && frame.Message != nil && frame.Message.Usage != nil &&
			frame.Message.Usage.Input != nil {
			moDau, sawStart = *frame.Message.Usage.Input, true
			continue
		}
		if sawStart && frame.Usage != nil && frame.Usage.Input != nil {
			cuoi = *frame.Usage.Input + frame.Usage.CacheRead + frame.Usage.CacheWrite
		}
	}
	return moDau, cuoi, sawStart && moDau > 0 && cuoi > 0
}
