package scheduler

import (
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
)

// CHỌN GIỐNG MÁY CHỦ khi plugin buộc phải tự chọn trong một tập đã thu hẹp.
//
// Hook chọn credential không có cách nào trả "tập đã cắt" cho máy chủ tự chọn.
// Handled=false là máy chủ chọn lại trên cả tập gốc, tức đi qua đúng thứ vừa bị
// cắt. DelegateBuiltin cũng chọn lại trên toàn bộ credential của máy chủ
// (pickViaBuiltinScheduler, v8.0.2). Nên khi đã cắt thì plugin phải tự chọn, và
// chọn đúng như máy chủ sẽ chọn trong tập ấy.
//
// Bản trước lấy phần tử đầu với lý do "giữ thứ tự của máy chủ". Thứ tự ấy
// không tồn tại: máy chủ gửi danh sách ứng viên đã SẮP THEO ID
// (availableAuthsFromPriorityBuckets), và vì plugin khai
// scheduler_across_priorities nên danh sách còn trộn mọi bậc ưu tiên. Phần tử
// đầu chỉ là credential có ID nhỏ nhất. Đo ngày 2026-10-13 trên một key thu hẹp
// về kiro: 96% lượt thành công đi lại đúng credential của lượt trước, và cả 235
// request phải thử lại đều hỏng lần lượt trên các ID nhỏ hơn trước khi tới
// credential phục vụ.
//
// Ba bước, theo đúng máy chủ:
//
//  1. Chỉ giữ bậc ưu tiên CAO NHẤT, số lớn hơn thắng (highestPriorityAuths).
//     Bậc dưới chỉ tới lượt khi cả bậc trên đang nghỉ hoặc đã thử trong request
//     này: máy chủ bỏ chúng khỏi danh sách trước khi gọi hook.
//  2. Xoay theo routing.strategy trong config.yaml của máy chủ.
//  3. Giữ trạng thái xoay theo key và model. Máy chủ giữ theo nhà cung cấp và
//     model; ở đây mỗi key có một tập riêng nên trạng thái cũng riêng.
//
// Không mô phỏng session-affinity của máy chủ (bản thật đang tắt).

// Ba chiến lược của máy chủ, tên chuẩn như normalizedRoutingRuntimeState.
const (
	xoayVòng    = "round-robin"
	xoayTrọngSố = "weighted-round-robin"
	lấpĐầy      = "fill-first"
)

// trầnTrạngThái giới hạn số cặp key và model được nhớ, cùng trần với máy chủ.
const trầnTrạngThái = 4096

// trọngSốMặcĐịnh và trọngSốTrần chép credentialweight của máy chủ.
const (
	trọngSốMặcĐịnh int64 = 1
	trọngSốTrần    int64 = 1_000_000
)

// chọnNhưMáyChủ chọn một credential trong tập đã cắt. Không còn ứng viên nào
// dùng được (mọi trọng số trong bậc cao nhất đều không dương) thì từ chối với
// mã của người gọi, như máy chủ trả "no auth available with positive weight".
// Không được trả câu trả lời rỗng: máy chủ sẽ coi là chưa xử lý và chọn lại
// trên cả tập gốc.
func chọnNhưMáyChủ(keyID, model string, candidates []Candidate, mãHết outcome.Code, lờiHết string) (PickResponse, *Refusal) {
	tầng := bậcCaoNhất(candidates)
	if len(tầng) == 0 {
		return PickResponse{}, refuse(mãHết, 503, lờiHết)
	}
	var chọn *Candidate
	switch chiếnLượcMáyChủ() {
	case lấpĐầy:
		chọn = &tầng[0]
	case xoayTrọngSố:
		ghiTrọngSốLầnĐầu(tầng)
		chọn = xoayTheoTrọngSố(khoáXoay(keyID, model), tầng)
	default:
		chọn = xoayLầnLượt(khoáXoay(keyID, model), tầng)
	}
	if chọn == nil {
		return PickResponse{}, refuse(mãHết, 503, lờiHết+" (không credential nào có trọng số dương)")
	}
	return PickResponse{AuthID: chọn.ID, Handled: true}, nil
}

// bậcCaoNhất giữ các ứng viên cùng bậc ưu tiên cao nhất, sắp theo ID. Sắp lại
// chứ không tin thứ tự nhận vào: phép xoay lần lượt tìm ứng viên đứng SAU lần
// chọn trước theo ID, như successorIndex của máy chủ.
func bậcCaoNhất(candidates []Candidate) []Candidate {
	if len(candidates) == 0 {
		return nil
	}
	cao := candidates[0].Priority
	for _, c := range candidates[1:] {
		if c.Priority > cao {
			cao = c.Priority
		}
	}
	out := make([]Candidate, 0, len(candidates))
	for _, c := range candidates {
		if c.Priority == cao {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func khoáXoay(keyID, model string) string {
	return keyID + "\x00" + strings.ToLower(strings.TrimSpace(model))
}

// trạngTháiXoay là bộ nhớ của MỘT cặp key và model.
type trạngTháiXoay struct {
	// cuối là ID đã chọn ở lần xoay lần lượt trước.
	cuối string
	// điểm và trọngSố là bộ tích luỹ của phép xoay theo trọng số mượt, như
	// smoothWeightedState của máy chủ.
	điểm    map[string]int64
	trọngSố map[string]int64
}

var (
	xoayMu   sync.Mutex
	xoayTheo = map[string]*trạngTháiXoay{}
)

// trạngTháiCủa trả bộ nhớ của một cặp, tạo mới khi chưa có. Gọi khi đang giữ
// xoayMu. Vượt trần thì xoá sạch như máy chủ: chỉ vài lượt đầu sau đó lệch.
func trạngTháiCủa(khoá string) *trạngTháiXoay {
	s := xoayTheo[khoá]
	if s == nil {
		if len(xoayTheo) >= trầnTrạngThái {
			xoayTheo = map[string]*trạngTháiXoay{}
		}
		s = &trạngTháiXoay{}
		xoayTheo[khoá] = s
	}
	return s
}

// xoayLầnLượt lấy ứng viên đầu tiên có ID lớn hơn lần chọn trước, quay về đầu
// khi hết vòng. Cùng phép với RoundRobinSelector của máy chủ: một ứng viên
// đang nghỉ biến khỏi danh sách thì vòng xoay vẫn đi tiếp từ đúng chỗ.
func xoayLầnLượt(khoá string, tầng []Candidate) *Candidate {
	xoayMu.Lock()
	defer xoayMu.Unlock()
	s := trạngTháiCủa(khoá)
	i := sort.Search(len(tầng), func(i int) bool { return tầng[i].ID > s.cuối })
	if s.cuối == "" || i >= len(tầng) {
		i = 0
	}
	s.cuối = tầng[i].ID
	return &tầng[i]
}

// xoayTheoTrọngSố là phép xoay theo trọng số mượt của máy chủ
// (pickSmoothWeightedAuth): mỗi lượt cộng trọng số vào điểm của từng ứng viên,
// chọn điểm cao nhất (bằng nhau thì ID nhỏ hơn), rồi trừ tổng trọng số khỏi
// điểm của ứng viên được chọn. Trọng số không dương thì bỏ.
//
// Điểm chỉ xoá khi trọng số đã cấu hình của một credential ĐỔI, không xoá khi
// tập ứng viên tạm co lại vì cooldown hay vì đã thử: xoá ở đó là dồn mọi lượt
// về ứng viên đứng đầu, đúng như chú thích của máy chủ.
func xoayTheoTrọngSố(khoá string, tầng []Candidate) *Candidate {
	xoayMu.Lock()
	defer xoayMu.Unlock()
	s := trạngTháiCủa(khoá)
	đổi := false
	for _, c := range tầng {
		if cũ, có := s.trọngSố[c.ID]; có && cũ != trọngSốCủa(c) {
			đổi = true
		}
	}
	if s.điểm == nil || đổi {
		s.điểm = map[string]int64{}
	}
	if s.trọngSố == nil {
		s.trọngSố = map[string]int64{}
	}
	var (
		chọn *Candidate
		tổng int64
	)
	for i := range tầng {
		w := trọngSốCủa(tầng[i])
		s.trọngSố[tầng[i].ID] = w
		if w <= 0 {
			continue
		}
		s.điểm[tầng[i].ID] += w
		tổng += w
		if chọn == nil || s.điểm[tầng[i].ID] > s.điểm[chọn.ID] {
			chọn = &tầng[i]
		}
	}
	if chọn != nil {
		s.điểm[chọn.ID] -= tổng
	}
	return chọn
}

// trọngSốCủa đọc trọng số máy chủ gửi kèm ứng viên, theo đúng luật của
// credentialweight.ParseString: không khai là 1, không phải số nguyên, không
// dương hoặc vượt trần thì là 0, tức bị loại.
//
// Máy chủ chép trường "weight" ở đầu tệp xác thực vào Attributes lúc nạp tệp
// (ApplyAuthWeightMetadata) và gửi Attributes cho hook này sau khi bỏ các
// trường nhạy cảm (schedulerSafeAttributes). Trọng số chỉ nằm ở Metadata thì
// không tới được đây; ghiTrọngSốLầnĐầu cho biết điều đó trên máy thật.
func trọngSốCủa(c Candidate) int64 {
	raw, có := c.Attributes["weight"]
	if !có {
		return trọngSốMặcĐịnh
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return trọngSốMặcĐịnh
	}
	w, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || w <= 0 || w > trọngSốTrần {
		return 0
	}
	return w
}

// lầnChọnTrọngSốĐầu ghi MỘT dòng ở lần đầu tiến trình chọn theo trọng số: bao
// nhiêu ứng viên mang trường weight. Đó là cách duy nhất biết trên máy thật
// trọng số có tới được plugin không, vì máy chủ không ghi gì về Attributes.
var lầnChọnTrọngSốĐầu sync.Once

func ghiTrọngSốLầnĐầu(tầng []Candidate) {
	lầnChọnTrọngSốĐầu.Do(func() {
		có := 0
		for _, c := range tầng {
			if _, ok := c.Attributes["weight"]; ok {
				có++
			}
		}
		log.Printf("[mkp] lần đầu chọn credential theo trọng số trong tập đã thu hẹp:"+
			" %d/%d ứng viên mang trường weight", có, len(tầng))
	})
}

// ------------------------------------------------ chiến lược của máy chủ

// chiếnLượcMáyChủ trả chiến lược đang dùng. Là biến để phép kiểm đặt được.
var chiếnLượcMáyChủ = đọcChiếnLược

// nhớChiếnLược giữ kết quả đọc gần nhất theo đường dẫn, mốc sửa và cỡ tệp, để
// đường chọn credential không phải giải lại cả tệp cấu hình ở mỗi lượt.
var (
	nhớMu       sync.Mutex
	nhớĐườngDẫn string
	nhớMốcSửa   time.Time
	nhớCỡ       int64
	nhớGiáTrị   string
	nhớGhim     bool
	nhớĐãBáo    string
)

// máyChủGhimPhiên nói máy chủ đang bật session-affinity. Tự chọn khi ấy là làm mất chỗ ghim của
// phiên, nên lượt không bắt buộc cắt tập ứng viên thì để máy chủ chọn.
func máyChủGhimPhiên() bool {
	chiếnLượcMáyChủ()
	nhớMu.Lock()
	defer nhớMu.Unlock()
	return nhớGhim
}

// đọcChiếnLược đọc routing.strategy của tệp cấu hình máy chủ đang dùng.
func đọcChiếnLược() string { return chiếnLượcTừTệp(hostpath.Path()) }

// chiếnLượcTừTệp đọc routing.strategy của một tệp cấu hình. Không có tệp hoặc
// không đọc được thì dùng xoay lần lượt, mặc định của chính máy chủ.
func chiếnLượcTừTệp(path string) string {
	nhớMu.Lock()
	defer nhớMu.Unlock()
	info, err := os.Stat(path)
	if path == "" || err != nil {
		nhớĐườngDẫn, nhớGhim = "", false
		return xoayVòng
	}
	if path == nhớĐườngDẫn && info.ModTime().Equal(nhớMốcSửa) && info.Size() == nhớCỡ {
		return nhớGiáTrị
	}
	var cfg struct {
		Routing struct {
			Strategy string `yaml:"strategy"`
			Affinity bool   `yaml:"session-affinity"`
		} `yaml:"routing"`
	}
	giáTrị := xoayVòng
	if errRead := hostcfg.Read(path, &cfg); errRead != nil {
		log.Printf("[mkp] không đọc được routing.strategy của CPA, chọn trong tập đã thu hẹp theo %s: %v",
			xoayVòng, errRead)
	} else {
		giáTrị = chuẩnHoáChiếnLược(cfg.Routing.Strategy)
	}
	nhớĐườngDẫn, nhớMốcSửa, nhớCỡ, nhớGiáTrị = path, info.ModTime(), info.Size(), giáTrị
	nhớGhim = cfg.Routing.Affinity
	if giáTrị != nhớĐãBáo {
		log.Printf("[mkp] chọn credential trong tập đã thu hẹp theo routing.strategy = %s của CPA", giáTrị)
		nhớĐãBáo = giáTrị
	}
	return giáTrị
}

// chuẩnHoáChiếnLược nhận đúng các cách viết máy chủ nhận.
func chuẩnHoáChiếnLược(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "weighted-round-robin", "weightedroundrobin", "wrr":
		return xoayTrọngSố
	case "fill-first", "fillfirst", "ff":
		return lấpĐầy
	}
	return xoayVòng
}
