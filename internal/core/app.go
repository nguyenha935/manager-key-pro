package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/account"
	"github.com/nguyenha935/manager-key-pro/internal/api"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/combo"
	"github.com/nguyenha935/manager-key-pro/internal/config"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/embed"
	"github.com/nguyenha935/manager-key-pro/internal/history"
	"github.com/nguyenha935/manager-key-pro/internal/hostcfg"
	"github.com/nguyenha935/manager-key-pro/internal/hostpath"
	"github.com/nguyenha935/manager-key-pro/internal/keys"
	"github.com/nguyenha935/manager-key-pro/internal/live"
	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/outcome"
	"github.com/nguyenha935/manager-key-pro/internal/plans"
	"github.com/nguyenha935/manager-key-pro/internal/policy"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/quota"
	"github.com/nguyenha935/manager-key-pro/internal/request"
	"github.com/nguyenha935/manager-key-pro/internal/rerank"
	"github.com/nguyenha935/manager-key-pro/internal/scheduler"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/systemone"
)

// App là toàn bộ trạng thái sống của plugin.
type App struct {
	// vòngĐời giữ trọn một lần Boot hay một lần Close, để hai việc ấy không bao
	// giờ chồng nhau: CPA hết kiên nhẫn chờ plugin.quiesce thì gọi thẳng
	// plugin.reconfigure trong lúc Close còn chạy, và Close đóng nhầm cơ sở dữ
	// liệu Boot vừa mở. Tách khỏi mu vì việc nền đang chờ dừng vẫn cần mu.
	vòngĐời sync.Mutex
	mu      sync.Mutex

	DB      *store.DB
	Engine  *request.Engine
	Secret  []byte
	Started int64

	// DBLocation là tệp dữ liệu đang mở và vì sao nó nằm ở đó. Trang quản trị
	// hiện nó cạnh đường dẫn config của CPA.
	DBLocation DBLocation

	// SecretFault khác rỗng khi khoá mã hoá không dùng được. Nó đi ra /health
	// để người vận hành thấy ở MỌI trang, chứ không chỉ một dòng log lúc khởi
	// động - một dòng log là cách lỗi này sống được nhiều ngày mà không ai hay.
	SecretFault string
	// PortalFault khác rỗng khi cổng người dùng không mở được, ví dụ cổng đang bị
	// tiến trình khác giữ. Trang quản trị hiện nó thay cho một câu đoán.
	PortalFault string

	// HostAuths gọi ngược về máy chủ để lấy danh sách credential. Danh sách ấy
	// KHÔNG mang model, nên model phải lấy riêng qua cổng loopback.
	HostAuths func() ([]catalog.HostAuth, error)

	// Mgmt là mặt tiếp xúc của tuyến quản trị. Tách ra để cổng ABI không phải
	// biết gì về đường HTTP.
	Mgmt Management

	// Portal là cổng HTTP riêng cho người dùng cuối. Nil khi cấu hình tắt nó.
	Portal *portal.Server

	// Embed phục vụ /v1/embeddings trên cổng người dùng: máy chủ không có
	// đường embeddings nào, xem gói embed.
	Embed *embed.Service
	// Live phục vụ Gemini Live (WebSocket BidiGenerateContent) trên cổng người
	// dùng: máy chủ không có đường ấy, xem gói live.
	Live *live.Service
	// SystemOne phục vụ POST /v1/systemone (Jev và các model quyết định) trên
	// cổng người dùng: máy chủ không có đường ấy, xem gói systemone.
	SystemOne *systemone.Service
	// Rerank phục vụ POST /v1/rerank và /v2/rerank trên cổng người dùng.
	Rerank *rerank.Service
	// Combo là kho combo của MKP; comboRouter đọc combo của plugin model-router khi máy có cả hai.
	Combo       *combo.Store
	comboRouter *combo.Router
	// HostCall thay đường gọi ngược về CPA trong phép kiểm; nil là gọi CPA thật.
	HostCall func(method string, request any) ([]byte, error)

	// hostCache giữ bản đọc gần nhất của config.yaml (theo đường dẫn, mtime, cỡ)
	// để đường /v1/models đọc khoá mượn CPA và force-model-prefix không phải giải YAML mỗi lượt.
	hostCache catalog.HostCache

	booted bool
	// nay là đời đang chạy, nil trước lần Boot đầu. Xem đời.
	nay *đời
}

// đờiNay trả đời đang chạy.
func (a *App) đờiNay() *đời {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.nay
}

func (a *App) readHostCredentials() catalog.HostCredentials {
	return a.hostCache.Serving(hostpath.Path())
}

// hostRecordWait là thời gian tối đa một lượt đã trả chữ chờ bản ghi của máy
// chủ trước khi chốt. Đo ngày 2026-09-25 trên 8.456 lượt gọi thành công đã
// ghép: bản ghi tới sau lúc chốt lâu nhất 430 mili giây, p99,9 là 67. Xem
// request.Engine.finalize.
const hostRecordWait = time.Second

// Management là mặt tiếp xúc mà tầng tuyến quản trị cung cấp.
type Management interface {
	Registration() ([]byte, error)
	Handle(payload []byte) ([]byte, error)
}

// đọcKhoáMãHoá giải khoá mã hoá rồi hỏi thẳng dữ liệu xem nó có khớp, và trả
// về câu nói lý do khi không dùng được.
//
// Khoá mã hoá PHẢI đi qua phép giải, không ép kiểu thẳng. Cấu hình ghi 64 ký tự
// hex, và ép kiểu thẳng cho ra 64 byte trong khi phép mã hoá chỉ nhận 32: trên
// bản chạy thật, tạo key và lộ lại key đều hỏng, còn công cụ dòng lệnh thì chạy
// được vì nó tự giải đúng. Hai phép giải khác nhau ở hai nơi chính là cách lỗi
// đó sống sót.
//
// Và khoá ĐỌC ĐƯỢC vẫn có thể là khoá sai: đúng 32 byte mà không phải khoá đã
// bọc dữ liệu. Phép gác theo độ dài không bắt được ca ấy, nên hỏi dữ liệu.
//
// Tách khỏi Boot để phép kiểm gọi tới được: Boot mở cổng người dùng, gắn tuyến
// quản trị, và kết thúc bằng một lượt làm tươi có gọi mạng.
func đọcKhoáMãHoá(db *store.DB, raw string) ([]byte, string) {
	secret, errSecret := crypto.ParseSecret(raw)
	if errSecret != nil {
		return nil, errSecret.Error()
	}
	if errKhoá := keys.KiemKhoa(db, secret); errKhoá != nil {
		return secret, errKhoá.Error()
	}
	return secret, ""
}

// Boot mở cơ sở dữ liệu và dựng mọi thứ. Gọi lại là không làm gì.
//
// Việc duy nhất chạy lúc khởi động là những việc có chi phí cố định: mở tệp,
// áp lược đồ, nạp giá mồi nếu bảng giá trống, và đóng những request còn treo
// từ lần chạy trước. Không quét bảng, không điền cột, không dựng lại số liệu.
// Bản trước có một bậc nâng cấp quét 9.700 hàng trên tệp 160MB, làm khởi động
// mất hơn bốn phút, và suốt bốn phút đó máy chủ chưa mở cổng nào.
func (a *App) Boot(cfg config.Config) error {
	a.vòngĐời.Lock()
	defer a.vòngĐời.Unlock()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.booted {
		return nil
	}

	// Tìm config.yaml của CPA TRƯỚC khi mở tệp dữ liệu, vì tệp dữ liệu mặc
	// định nằm cạnh nó. Lần tìm này chưa có đường nhập tay: đường ấy nằm trong
	// chính tệp dữ liệu, nên phải tìm lại sau khi mở.
	hostpath.SetPluginPath(cfg.CPAConfigPath)
	early := hostpath.Refresh(nil)
	wd, _ := os.Getwd()
	userDir, _ := os.UserConfigDir()
	loc, errLoc := resolveDBPath(cfg.DBPath, early.Path, wd, userDir)
	if errLoc != nil {
		return fmt.Errorf("chọn tệp dữ liệu: %w", errLoc)
	}
	if warn := volumeWarning(loc.Path, inContainer(), mountPoints()); warn != "" {
		loc.Warning = strings.TrimSpace(loc.Warning + " " + warn)
	}
	db, err := store.Open(loc.Path)
	if err != nil {
		return fmt.Errorf("mở cơ sở dữ liệu %s: %w", loc.Path, err)
	}
	a.DB = db
	a.DBLocation = loc
	// Trước dòng nhật ký đầu tiên: nhật ký ra thứ tiếng chung của hệ.
	if errNgữ := api.ÁpNgônNgữ(db); errNgữ != nil {
		log.Printf("[mkp] %v", errNgữ)
	}
	log.Printf("[mkp] khởi động bản %s", config.Version)
	if loc.Warning != "" {
		log.Printf("[mkp] %s", loc.Warning)
	}
	// Một dòng nói cả hai đường dẫn và vì sao: không có API quản trị trong tay
	// thì journal là chỗ duy nhất trả lời được "plugin đang đọc tệp nào".
	found := hostpath.Refresh(db.SQL())
	if found.Path != "" {
		log.Printf("[mkp] config.yaml của CPA: %s (nguồn %s, cổng %d); tệp dữ liệu: %s (nguồn %s)",
			found.Path, found.Source, found.Port, loc.Path, loc.Source)
	} else {
		log.Printf("[mkp] CHƯA tìm thấy config.yaml của CPA (đã thử %d chỗ); tệp dữ liệu: %s (nguồn %s)",
			len(found.Tried), loc.Path, loc.Source)
	}
	// Khoá hỏng KHÔNG chặn khởi động: phần lớn hệ thống vẫn chạy được mà không
	// cần nó, và dừng cả plugin vì một tính năng là đổi một phiền toái lấy một
	// lần ngừng phục vụ. Hai tuyến cần khoá sẽ tự báo lý do.
	secret, fault := đọcKhoáMãHoá(db, cfg.EncryptionKey)
	if cfg.EncryptionKey == "" && cfg.EncryptionKeyEnv != "" {
		fault = "khoá mã hoá rỗng: biến môi trường " + cfg.EncryptionKeyEnv + " chưa có trong tiến trình CPA"
	}
	a.Secret = secret
	a.SecretFault = fault
	if fault != "" {
		log.Printf("[mkp] %s; tạo key và lộ lại key sẽ không dùng được", fault)
	}
	a.Started = store.Now()
	if err := a.mởCombo(hostpath.Path); err != nil {
		return errors.Join(err, db.Close())
	}

	a.Engine = &request.Engine{
		DB: db,
		Ledger: money.Ledger{
			Quota:  quotaAdapter{db: db},
			Wallet: walletAdapter{},
		},
		Gate:     gateAdapter{db: db, servedByKind: a.servedByKind},
		Served:   servedAdapter{db: db, own: a.ownServes},
		Settings: settingsAdapter{db: db},
		Combos:   comboNguồn{kho: a.Combo, router: a.comboRouter},
		HostWait: hostRecordWait,
		Epoch:    a.Started,
	}

	a.Embed = embed.New(db, a.Engine, hostpath.Path)
	a.Embed.Secret = a.Secret
	a.Live = live.New(db, a.Engine, hostpath.Path)
	a.Live.Secret = a.Secret
	a.SystemOne = systemone.New(db, a.Engine, hostpath.Path)
	a.SystemOne.Secret = a.Secret
	a.Rerank = rerank.New(db, a.Engine, hostpath.Path)
	a.Rerank.Secret = a.Secret

	if n, errOrphan := a.Engine.CloseOrphans(); errOrphan != nil {
		log.Printf("[mkp] đóng request còn treo: %v", errOrphan)
	} else if n > 0 {
		log.Printf("[mkp] đã đóng %d request còn treo từ lần chạy trước", n)
	}

	// Cổng người dùng dựng SAU khi mọi thứ khác đã sẵn sàng, vì mốc sống của
	// nó chính là tín hiệu mà quy trình triển khai chờ để kết luận bản mới đã
	// lên. Dựng sớm hơn thì nó báo khoẻ trong lúc cơ sở dữ liệu còn chưa mở.
	//
	// Lỗi mở cổng không làm hỏng plugin: mất trang người dùng thì khách vẫn gọi
	// được API, còn dừng plugin vì một cổng phụ là biến phiền toái thành một
	// lần ngừng phục vụ.
	if p, errPortal := portal.StartWith(db, portal.Config{
		Listen:      cfg.PortalListen,
		Secret:      a.Secret,
		BotTelegram: portal.BotThật,
		Embeddings:  a.Embed,
		Live:        a.Live,
		LivePaths:   live.Routes(),
		SystemOne:   a.SystemOne,
		Rerank:      a.Rerank,
	}); errPortal != nil {
		log.Printf("[mkp] không mở được cổng người dùng: %v", errPortal)
		a.PortalFault = errPortal.Error()
	} else {
		a.Portal, a.PortalFault = p, ""
	}

	// Bảng tuyến quản trị gắn sau khi cơ sở dữ liệu đã mở, vì nó cần kết nối.
	AttachManagement(a)

	// Bảng giá đồng bộ theo SỰ KIỆN, không theo đồng hồ: lúc khởi động, khi
	// máy chủ có model mới, khi một request gặp model chưa có giá, và khi
	// người vận hành bấm nút. Không còn vòng định kỳ nào trong plugin.
	// Nạp bản đo tỷ lệ token của lần chạy trước NGAY tại đây, đồng bộ: request
	// đầu tiên có thể tới trước khi lượt đo lại kịp chạy, và nó phải dùng con
	// số đã đo chứ không phải mặc định.
	request.LoadRatios(a.DB)

	// Con số của bản trước nằm dưới một khoá mã này không đọc, và đợt viết lại
	// v1 không có bước di trú. Lấp chỗ trống ngay lúc khởi động, không đè lên
	// một tỷ giá đã có.
	pricing.MigrateFXLegacy(a.DB)
	// Cấu hình hoa hồng cũng mất theo đúng cách ấy: bốn khoá của bản trước mang
	// tên gạch dưới, mã này đọc tên dấu chấm.
	if note, errRef := api.MigrateReferralLegacy(a.DB); errRef != nil {
		log.Printf("[mkp] %v", errRef)
	} else if note != "" {
		log.Printf("[mkp] %s", note)
	}

	a.booted = true
	a.nay = đờiMới()
	a.làmTươi(a.nay)
	return nil
}

// ownServes nói một model có thuộc một đường plugin tự phục vụ không: nguồn
// embedding riêng hoặc nguồn System One. Đọc hai con trỏ ở lúc hỏi, vì cổng
// nhận được dựng trước hai đường ấy.
func (a *App) ownServes(model string) bool {
	if a.Embed != nil && a.Embed.OwnServes(model) {
		return true
	}
	if a.Live != nil && a.Live.OwnServes(model) {
		return true
	}
	if a.SystemOne != nil && a.SystemOne.Serves(model) {
		return true
	}
	return a.Rerank != nil && a.Rerank.OwnServes(model)
}

// servedByKind kiểm model có được phục vụ theo ĐÚNG đường API khách đang gọi,
// tránh cho model nguồn riêng (Voyage, Jev...) lọt vào đường chat của CPA hay
// model chat lọt vào đường embeddings / Decision.
func (a *App) servedByKind(kind, model string) (bool, bool) {
	switch kind {
	case request.KindEmbed:
		if a.Embed == nil {
			return true, false
		}
		return a.Embed.Serves(model)
	case request.KindLive:
		if a.Live == nil {
			return true, false
		}
		return a.Live.Serves(model)
	case request.KindDecide:
		if a.SystemOne == nil {
			return true, false
		}
		return a.SystemOne.ServesLookup(model)
	case request.KindRerank:
		if a.Rerank == nil {
			return true, false
		}
		return a.Rerank.Serves(model)
	default:
		if a.Combo.Owns(model) {
			return true, true
		}
		// Đường chat và đếm token đi vào CPA nên chỉ tra host_models của CPA.
		cóMặt, biết := catalog.ServedLookup(a.DB)(model)
		return cóMặt && !a.comboĐãGỡ(model, catalog.OwnerOf(a.DB, model)), biết
	}
}

// mởCombo nạp kho combo. path trả đường dẫn config.yaml của CPA, nơi khai combo của model-router.
func (a *App) mởCombo(path func() string) error {
	kho, err := combo.Open(a.DB)
	if err != nil {
		return err
	}
	kho.OnCount(func() {
		a.đờiNay().chạyGộp("ghi số lượt combo", func(ctx context.Context) {
			if ngủ(ctx, gomSốLượtCombo) {
				a.ghiSốLượtCombo()
			}
		})
	})
	a.Combo, a.comboRouter = kho, combo.NewRouter(path)
	return nil
}

// gomSốLượtCombo là thời gian gom số lượt combo trước mỗi lần ghi, để lượt gọi dồn dập không thành
// chừng ấy giao dịch.
const gomSốLượtCombo = 3 * time.Second

// ghiSốLượtCombo xả số lượt combo đang gom trong bộ nhớ xuống bảng.
func (a *App) ghiSốLượtCombo() {
	if err := a.Combo.Flush(); err != nil {
		log.Printf("[mkp] %v", err)
	}
}

// làmTươi xin một lượt firstRefresh cho một đời.
//
// CPA gọi plugin.reconfigure từng loạt: năm lần trong vài giây sau mỗi lần khởi động. Mỗi
// lần một lượt chạy riêng thì các lượt tranh nhau khoá ghi và mọi kết nối của hồ, và hook
// của khách phải chờ theo.
func (a *App) làmTươi(d *đời) { d.chạyGộp("làm tươi", a.firstRefresh) }

// firstRefresh làm tươi danh mục lần đầu, SAU khi máy chủ đã mở cổng của nó.
//
// Plugin khởi động bên trong tiến trình máy chủ và chạy TRƯỚC khi máy chủ mở
// cổng nghe. Danh sách model chỉ lấy được qua cổng loopback của chính máy chủ,
// nên một lần gọi ngay lúc này luôn bị từ chối kết nối. Đo trên lần triển khai
// đầu: ba lần thử đều hỏng với cùng lý do, và bảng model trống cho tới khi có
// người bấm quét tay.
//
// Chờ bằng cách hỏi chính cổng đó chứ không ngủ một khoảng cố định: khoảng cố
// định vừa chậm khi máy rảnh vừa thiếu khi máy bận.
//
// Đời đóng giữa chừng thì dừng ở bước đang đứng: hàm này dài tới hai phút, và
// máy chủ tắt plugin lúc nào cũng được.
func (a *App) firstRefresh(ctx context.Context) {
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) && !a.hostPortOpen() {
		if !ngủ(ctx, 2*time.Second) {
			return
		}
	}
	a.refreshCatalog(ctx, true)
	if ctx.Err() != nil {
		return
	}
	pricing.RequestSync(a.DB, "khởi động")
	// Tỷ giá đi cùng lượt làm tươi này: nó cũng là một con số bên ngoài mà màn
	// hình dựa vào, và nó cũng không được nằm trên đường nóng.
	if fx := pricing.SyncFX(ctx, a.DB); fx.OK {
		log.Printf("[mkp] tỷ giá: 1 đô = %.2f đồng, nguồn %s", fx.Rate, fx.Source)
	} else if fx.Error != "" {
		log.Printf("[mkp] tỷ giá: %s", fx.Error)
	}
	if ctx.Err() != nil {
		return
	}
	a.mởVòngĐịnhKỳ()
}

// mởVòngĐịnhKỳ bật các vòng định kỳ, và bật ĐÚNG MỘT LẦN cho mỗi đời.
//
// VÌ SAO PHẢI CÓ sync.Once. Handlers.Reconfigure chạy lại firstRefresh mỗi lần
// máy chủ nạp lại cấu hình, nên nếu các vòng bật trần trong firstRefresh thì mỗi
// lần nạp lại là rò thêm một bộ vòng.
//
// Đo được trên máy thật: 194 lần dò hạn mức thất bại trong 180 giây trên đúng
// hai credential, tức 3.880 một giờ, trong khi một vòng năm phút chỉ cho 12 một
// giờ. Rất nhiều vòng đang cùng chạy. Máy chủ theo dõi cả thư mục xác thực, mà
// các credential OAuth làm mới token liên tục, nên số lần nạp lại rất lớn.
//
// Vòng sáu giờ đã rò y như vậy từ trước bản này và không ai thấy, vì mọi việc
// nó làm đều có khoảng nghỉ riêng: nhiều vòng cùng gọi thì các lời gọi thừa bị
// khoảng nghỉ ấy chặn. Vòng hạn mức ghi một hàng mỗi lượt nên nó làm cái rò cũ
// lộ ra. Đây là lý do một vòng định kỳ phải có chủ sở hữu rõ ràng, chứ không
// được bật kèm trong một hàm có thể bị gọi lại.
func (a *App) mởVòngĐịnhKỳ() {
	d := a.đờiNay()
	d.vòng.Do(func() {
		d.chạy("vòng làm tươi", a.refreshLoop)
		d.chạy("vòng hạn mức", a.quotaLoop)
		d.chạy("vòng chốt lượt im lặng", a.staleLoop)
		d.chạy("vòng nguồn model", a.modelSourceLoop)
		d.chạy("vòng dọn lịch sử", a.historyLoop)
	})
}

// modelSourceInterval là nhịp xả bản đồ nguồn của model (catalog/nguonmodel.go).
// Một phút: model mới xuất hiện trong danh sách khách trễ tối đa chừng ấy, và
// một lượt xả chỉ ghi vài trăm hàng.
const modelSourceInterval = time.Minute

// modelSourceLoop xả bản đồ nguồn model. Lượt đầu chạy ngay, đọc lại 30 ngày sổ
// request (đo 1,4 giây trên bản sao 1,6 GB), nên nó chạy ở vòng nền chứ không
// lúc mở cơ sở dữ liệu.
func (a *App) modelSourceLoop(ctx context.Context) {
	xả := func() {
		if err := catalog.FlushModelSources(a.DB, store.Now()); err != nil {
			log.Printf("[mkp] xả nguồn model: %v", err)
		}
	}
	xả()
	địnhKỳ(ctx, modelSourceInterval, xả)
}

// staleInterval là nhịp của vòng chốt request mà máy chủ đã im lặng, xem
// request.SettleStale. Năm phút là đủ: ngưỡng im lặng là một giờ, nên chốt
// muộn thêm vài phút không đổi gì, còn một lượt quét chỉ duyệt bộ nhớ.
const staleInterval = 5 * time.Minute

// staleLoop chốt request chat mà máy chủ không còn hook nào tới.
func (a *App) staleLoop(ctx context.Context) {
	địnhKỳ(ctx, staleInterval, func() {
		if n := a.Engine.SettleStale(store.Now(), request.StaleAfter); n > 0 {
			log.Printf("[mkp] đã chốt %d request mà máy chủ im lặng quá %s", n, request.StaleAfter)
		}
	})
}

// historyInterval là nhịp dọn lịch sử quá hạn, historyRest là quãng nghỉ giữa hai mẻ của
// một lượt. Lượt đầu chờ đủ một nhịp: người vừa cập nhật còn kịp đổi hạn giữ.
const (
	historyInterval = 30 * time.Minute
	historyRest     = 200 * time.Millisecond
)

// historyLoop xoá chi tiết lượt gọi quá hạn giữ, xem gói history.
func (a *App) historyLoop(ctx context.Context) {
	địnhKỳ(ctx, historyInterval, func() { a.dọnLịchSử(ctx) })
}

func (a *App) dọnLịchSử(ctx context.Context) {
	n, err := history.Sweep(ctx, a.DB, store.Now(), func(ctx context.Context) bool { return ngủ(ctx, historyRest) })
	if n != (history.Report{}) {
		log.Printf("[mkp] đã xoá lịch sử quá hạn giữ: %d request, %d dòng sổ hạn mức, %d lượt gọi không thuộc request nào",
			n.Requests, n.Ledger, n.Attempts)
	}
	if err != nil {
		log.Printf("[mkp] dọn lịch sử quá hạn giữ: %v", err)
	}
	mốc, err := history.Cutoff(a.DB, store.Now())
	if err == nil {
		err = a.Combo.Purge(mốc)
	}
	if err != nil {
		log.Printf("[mkp] dọn số lượt combo quá hạn giữ: %v", err)
	}
}

// refreshInterval là khoảng giữa hai lượt làm tươi định kỳ.
//
// VÌ SAO CẦN VÒNG NÀY. Trước đây plugin không có vòng định kỳ nào: giá, tỷ giá
// và tỷ lệ token chỉ được làm tươi lúc khởi động, khi máy chủ có model mới, và
// khi gặp model chưa có giá. Một máy chủ chạy nhiều ngày mà không có model mới
// sẽ đứng cả ba con số, trong khi nhà cung cấp đổi giá bất cứ lúc nào.
//
// Sáu giờ, vì ba con số này đều đổi theo ngày chứ không theo phút, và mỗi lượt
// làm tươi gọi ra ngoài mạng ba lần. Khoảng nghỉ riêng của từng đường vẫn giữ,
// nên vòng này không thể ép chúng chạy dày hơn mức chúng tự cho phép.
const refreshInterval = 6 * time.Hour

// refreshLoop làm tươi định kỳ những con số bên ngoài mà đường chốt tiền và màn
// hình dựa vào. Nó chạy ngoài đường nóng và không bao giờ giữ một request nào.
//
// Tỷ lệ ký tự trên token đo ngay lượt đầu rồi theo nhịp, và CHỈ ở đây: phép đo đọc cả sổ
// chốt, vài lần chồng nhau là chiếm hết kết nối của hồ. Nó đổi theo ngày, nên CPA nạp lại
// cấu hình không phải là lý do để đo lại.
func (a *App) refreshLoop(ctx context.Context) {
	// Việc dọn này không gọi ra mạng và chỉ đọc vài hàng, nên chạy ngay lúc mở
	// vòng: một máy hay khởi động lại không bao giờ chờ đủ sáu giờ.
	a.quétGóiChờXoá()
	a.measureRatios()
	địnhKỳ(ctx, refreshInterval, func() {
		pricing.RequestSync(a.DB, "định kỳ")
		if fx := pricing.SyncFX(ctx, a.DB); fx.OK {
			log.Printf("[mkp] tỷ giá định kỳ: 1 đô = %.2f đồng, nguồn %s", fx.Rate, fx.Source)
		} else if fx.Error != "" {
			log.Printf("[mkp] tỷ giá định kỳ: %s", fx.Error)
		}
		a.measureRatios()
		// Model API bổ sung đang chờ hay đã hỏng tự được gọi thử lại ở đây, kể cả khi CPA
		// không nạp lại cấu hình lần nào. Nhịp của từng model ở extraprov.DueProbes.
		a.syncExtras()
		// DỌN PHIÊN HẾT HẠN. account.DeleteExpiredSessions từng KHÔNG có người
		// gọi nào, trong khi comment của gói sessions nói "vòng dọn chạy theo
		// giờ" - vòng ấy không tồn tại, nên bảng sessions phình vô hạn: một
		// hàng mỗi lần đăng nhập, không bao giờ bị xoá kể cả sau expires_at.
		// Không có hệ quả xác thực vì SessionByToken vẫn lọc expires_at > now;
		// đây là dọn rác, và vòng sáu giờ này đúng là chỗ của nó.
		if n, err := account.DeleteExpiredSessions(a.DB); err != nil {
			log.Printf("[mkp] dọn phiên hết hạn: %v", err)
		} else if n > 0 {
			log.Printf("[mkp] đã dọn %d phiên hết hạn", n)
		}
		a.quétGóiChờXoá()
	})
}

// quétGóiChờXoá là LƯỚI ĐỠ cho lượt quét gói chờ xoá. Đường chính chạy sau mỗi
// lượt chốt của key đang giữ grant; lưới này bắt hai ca đường chính không thấy:
// gói chờ xoá mà KHÔNG còn grant nào, và grant xám trên một key đã im lặng từ
// lâu.
func (a *App) quétGóiChờXoá() {
	if n, err := plans.SweepPurged(a.DB); err != nil {
		log.Printf("[mkp] quét gói chờ xoá: %v", err)
	} else if n > 0 {
		log.Printf("[mkp] đã xoá hẳn %d gói sau khi grant cuối của chúng cạn", n)
	}
}

// quotaInterval và quotaPerTick là nhịp của vòng dò hạn mức. quotaPerTick là
// trần số lần DÒ THẬT trong một lượt, không phải trần số credential được xét.
//
// VÌ SAO KHÔNG DÙNG CHUNG VÒNG SÁU GIỜ. Cửa sổ hạn mức ngắn nhất đã gặp thật
// là năm giờ (codex primary_window), nên một vòng sáu giờ đọc lại sau khi cửa
// sổ đã sang lượt khác: con số trên màn hình luôn già hơn thực tế, và một trần
// phần trăm dựa vào nó sẽ chặn sai chiều.
//
// Năm phút một lượt, mỗi lượt nhiều nhất tám credential, nên cả đàn được quét
// dần qua nhiều lượt với nhịp trung bình chưa tới hai lời gọi một phút. Ở trạng thái ổn định phần lớn lượt chỉ gọi vài credential: quota.anyDue
// cho đi khi con số đã qua mốc làm mới của nhà cung cấp hoặc đã cũ, và credential nằm
// yên thì sáu giờ mới tính là cũ.
const (
	quotaInterval = 5 * time.Minute
	quotaPerTick  = 8
)

// quotaLoop dò hạn mức nhà cung cấp công bố, theo nhịp riêng của nó.
func (a *App) quotaLoop(ctx context.Context) {
	a.refreshQuota(ctx)
	địnhKỳ(ctx, quotaInterval, func() { a.refreshQuota(ctx) })
}

// ProbeQuotaNow dò hạn mức của MỘT credential ngay lập tức.
//
// Sàn ba mươi giây vẫn áp: nó nằm trong quota.anyDue chứ không nằm ở người gọi,
// nên một người bấm làm mới liên tục cũng không biến thành một loạt lời gọi vào
// nhà cung cấp.
func (a *App) ProbeQuotaNow(ctx context.Context, authID string) error {
	target, errTarget := quota.TargetFor(a.DB, authID)
	if errTarget != nil {
		return errTarget
	}
	rep := quota.RefreshNow(ctx, a.DB, quotaHost{}, []quota.Target{target}, store.Now())
	if rep.Lỗi > 0 {
		return fmt.Errorf("dò hạn mức %s không thành công, xem ghi chú trong bảng", authID)
	}
	if rep.KhôngCó > 0 {
		return fmt.Errorf("chưa có cách dò hạn mức cho nhà cung cấp %q, hãy đặt trần tay",
			target.Provider)
	}
	// NÓI THẬT KHI KHÔNG DÒ. Bản trước bỏ qua nhánh này và trả về nil, nên màn
	// hình báo đã dò xong trong khi không một lời gọi nào đi ra. Chỉ còn một lý
	// do duy nhất tới được đây: sàn ba mươi giây.
	if rep.ChưaĐếnH > 0 {
		return fmt.Errorf("vừa dò cách đây chưa tới ba mươi giây, hãy chờ một chút")
	}
	return nil
}

// refreshQuota làm tươi hạn mức nhà cung cấp công bố cho từng credential.
//
// Nó dò MỌI credential dò được, không chỉ credential đã đặt trần. Bản trước lọc
// theo bảng ràng buộc, và cửa ấy đóng kín: bảng rỗng nên vòng này xét 0
// credential và đường dò chủ động chưa từng chạy một lần nào. Lý lẽ đầy đủ ở
// quota.TargetsProbeable.
//
// Trần mỗi lượt là thứ giữ cho nó không tốn: quotaPerTick credential một lượt,
// credential đang bị trần phần trăm chặn xếp trước, rồi tới credential chưa dò
// lần nào. quota.anyDue vẫn là cửa cuối, nên ở trạng thái ổn định mỗi lượt chỉ gọi
// ra ngoài cho vài credential.
func (a *App) refreshQuota(ctx context.Context) {
	targets, errTargets := quota.TargetsProbeable(a.DB)
	if errTargets != nil {
		log.Printf("[mkp] liệt kê credential dò được hạn mức: %v", errTargets)
		return
	}
	if len(targets) == 0 {
		return
	}
	// Trần đi VÀO Refresh chứ không cắt danh sách ở đây: nó phải đếm số lần dò
	// thật, không đếm số credential được xét. Lý lẽ đầy đủ ở quota.Refresh.
	rep := quota.Refresh(ctx, a.DB, quotaHost{}, targets,
		store.Now(), quotaPerTick)
	// Im lặng khi cả lượt không có gì tới hạn: ở trạng thái ổn định đó là phần
	// lớn các lượt, và một dòng nhật ký mỗi năm phút nói "không làm gì" chỉ làm
	// loãng những dòng đáng đọc.
	if rep.ĐãDò > 0 || rep.Lỗi > 0 {
		log.Printf("[mkp] hạn mức nhà cung cấp: %s", rep)
	}
}

// measureRatios đo lại tỷ lệ quy đổi ký tự sang token và nói ra kết quả.
func (a *App) measureRatios() {
	state, err := request.MeasureRatios(a.DB)
	if err != nil {
		log.Printf("[mkp] đo tỷ lệ token: %v", err)
		return
	}
	log.Printf("[mkp] tỷ lệ token: %.2f ký tự một token vào, %.2f ra, "+
		"%d model có bản riêng, %d định dạng có bản riêng, %d model có hệ số khung mở đầu",
		state.Global.Input, state.Global.Output, len(state.ByModel), len(state.ByFormat),
		len(state.OpeningFactors))
}

// hostPortOpen thử mở một kết nối tới cổng API của máy chủ. Không biết cổng thì coi như đã
// mở: chờ cũng vô nghĩa, và làm tươi danh mục ngay vẫn tốt hơn không làm gì.
//
// Chỉ cần biết cổng đã nghe hay chưa, nên không gửi yêu cầu nào: một yêu cầu
// thật cần khoá API và sẽ ghi một dòng từ chối vào nhật ký máy chủ mỗi hai
// giây.
func (a *App) hostPortOpen() bool {
	addr := hostcfg.ServerAddr(hostpath.Path())
	if addr == "" {
		return true
	}
	conn, err := net.DialTimeout("tcp", addr, 2*time.Second)
	if err != nil {
		return false
	}
	if errClose := conn.Close(); errClose != nil {
		log.Printf("[mkp] đóng kết nối thử cổng máy chủ: %v", errClose)
	}
	return true
}

// refreshCatalog làm tươi danh mục credential và danh sách model.
//
// Chạy trên luồng riêng vì nó đọc tệp và gọi mạng, còn đường khởi động thì
// phải trả quyền lại cho máy chủ ngay.
func (a *App) refreshCatalog(ctx context.Context, force bool) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	report, err := catalog.Refresh(ctx, a.DB, catalog.Config{
		HostConfigPath: hostpath.Path(),
		FetchHostAuths: a.HostAuths,
	}, force)
	if err != nil {
		log.Printf("[mkp] làm tươi danh mục: %v", err)
		return
	}
	for _, e := range report.Errors {
		log.Printf("[mkp] danh mục: %s", e)
	}
	a.priceSyncIfNewModels(report)
	a.syncExtras()
}

// syncExtras quét lại cấu hình cho ba đường API bổ sung có bảng hàng quét:
// Embeddings, Gemini Live và Rerank. Mọi chỗ làm tươi danh mục gọi đúng hàm
// này. Trước đây mỗi chỗ tự liệt kê, và nút quét lại của trang quản trị (cùng
// lượt đổi đường dẫn config.yaml) quên Live: tab Gemini Live đứng nguyên tới
// lượt khởi động sau.
//
// Mỗi đường quét trên luồng riêng vì nó gọi thử model mới; không đường nào có
// vòng định kỳ của riêng nó, refreshLoop gọi hàm này theo nhịp của mình.
func (a *App) syncExtras() {
	if a.Embed != nil {
		a.quétNền("quét Embeddings", 10*time.Minute, func(ctx context.Context) { a.Embed.SyncNow(ctx) })
	}
	if a.Live != nil {
		a.quétNền("quét Gemini Live", 2*time.Minute, func(ctx context.Context) { a.Live.SyncNow(ctx) })
	}
	if a.Rerank != nil {
		a.quétNền("quét Rerank", 10*time.Minute, func(ctx context.Context) { a.Rerank.SyncNow(ctx) })
	}
}

// quétNền chạy một lượt quét của đường API bổ sung ở việc nền của đời đang chạy.
func (a *App) quétNền(tên string, hạn time.Duration, quét func(ctx context.Context)) {
	a.đờiNay().chạyGộp(tên, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, hạn)
		defer cancel()
		quét(ctx)
	})
}

// priceSyncIfNewModels xin đồng bộ giá khi máy chủ vừa phục vụ model chưa từng
// thấy: đó là đúng lúc bảng giá có thể thiếu, và là lý do duy nhất để hỏi lại
// nguồn giá ngoài giờ khởi động.
func (a *App) priceSyncIfNewModels(report catalog.Report) {
	if report.NewModels > 0 {
		pricing.RequestSync(a.DB, fmt.Sprintf("máy chủ có %d model mới", report.NewModels))
	}
}

// closeWait là thời gian tối đa Close chờ việc nền dừng.
const closeWait = 10 * time.Second

// Close đóng mọi thứ Boot đã mở, theo thứ tự ngược. Gọi lại là không làm gì, và
// sau đó Boot mở lại được.
//
// Ba nơi gọi: CPA tắt, CPA gỡ plugin, và CPA thay plugin bằng bản mới ngay lúc
// đang chạy (plugin.quiesce). Nơi thứ ba là lý do cổng nghe, bot Telegram, đường
// hầm và tệp dữ liệu đều phải thật sự nhả ra: bản mới cần đúng những thứ ấy.
//
// Con trỏ a.DB ở lại sau khi đóng: một lời gọi tới muộn gặp lỗi "đã đóng" của
// database/sql, còn con trỏ rỗng thì làm sập cả tiến trình.
func (a *App) Close() error {
	a.vòngĐời.Lock()
	defer a.vòngĐời.Unlock()
	a.mu.Lock()
	if !a.booted {
		a.mu.Unlock()
		return nil
	}
	a.booted = false
	d, cổng := a.nay, a.Portal
	a.Portal = nil
	a.mu.Unlock()

	d.huỷ()
	a.Engine.Flush()
	// Phiên Live đóng SAU Flush, khi cờ đang tắt của Engine đã bật: lượt dở
	// của chúng chốt thành lỗi hệ thống, không thu. Và TRƯỚC khi đóng cơ sở dữ
	// liệu, vì chốt lượt cần nó.
	a.Live.Close()
	if err := cổng.Close(); err != nil {
		log.Printf("[mkp] đóng cổng người dùng: %v", err)
	}
	if !d.đóng(closeWait) {
		log.Printf("[mkp] tắt plugin khi còn việc nền chưa dừng sau %s", closeWait)
	}
	a.ghiSốLượtCombo()
	return a.DB.Close()
}

// Ready nói plugin đã khởi động xong chưa.
func (a *App) Ready() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.booted
}

// ---------------------------------------------------------------- xác thực

type authRequest struct {
	Method  string              `json:"Method"`
	Path    string              `json:"Path"`
	Headers map[string][]string `json:"Headers"`
}

type authResponse struct {
	Authenticated bool              `json:"Authenticated"`
	Principal     string            `json:"Principal,omitempty"`
	Metadata      map[string]string `json:"Metadata,omitempty"`
}

// Authenticate trả lời máy chủ chuỗi khách gửi có phải key của plugin không.
//
// Principal chảy thẳng vào trường APIKey của bản ghi mức dùng, nên nó phải là
// mã key: đó là sợi dây duy nhất nối một bản ghi mức dùng về đúng key.
func (a *App) Authenticate(payload []byte) (authResponse, error) {
	var req authRequest
	if err := json.Unmarshal(payload, &req); err != nil {
		return authResponse{}, nil
	}
	// Cùng hàm với cổng nhận, nên khoá nào qua được đây thì cổng nhận cũng thấy.
	// Bản trước đọc thêm ?key= và ?auth_token= ở RIÊNG chỗ này: request qua xác
	// thực rồi mà cổng nhận không biết là của ai, nên máy chủ phục vụ nó không
	// hạn mức, không log, không tính tiền.
	plaintext := request.ExtractKey(req.Headers)
	if plaintext == "" || a.DB == nil {
		return authResponse{}, nil
	}
	key, err := keys.ByHash(a.DB, crypto.HashKey(plaintext))
	if err != nil {
		if isNotFound(err) {
			// Không phải key của plugin. Máy chủ thử nhà cung cấp danh tính kế.
			return authResponse{}, nil
		}
		return authResponse{}, fmt.Errorf("tra key: %w", err)
	}
	// Dùng ĐÚNG hai phép canh của chuỗi cổng, không viết lại.
	//
	// Đây từng là bản cài thứ ba của cùng một luật, và là bản duy nhất không có
	// mã lỗi lẫn dòng log: nó chỉ trả 401 trần. Bản trước còn dùng Active() và
	// Expired() với phép so lệch một mili giây so với gói policy, nên cùng một
	// key ở đúng mốc hết hạn có thể qua cửa này mà bị chặn ở cửa sau.
	if !policy.CheckKeyStatus(policy.Key{
		ID: key.ID, Status: key.Status, ExpiresAt: key.ExpiresAt,
	}, store.Now()).Allowed {
		return authResponse{}, nil
	}
	// Chủ key cũng là một cửa: chủ đang bị khoá thì key không phục vụ, dù hàng
	// key vẫn đang bật. Chủ KHÔNG TỒN TẠI cũng chặn, vì phục vụ tiếp nghĩa là
	// tiêu ví của một hàng không còn ở đó.
	if user, errUser := account.ByID(a.DB, key.UserID); errUser == nil {
		if !policy.CheckUserStatus(user.Status).Allowed {
			return authResponse{}, nil
		}
	} else if isNotFound(errUser) {
		return authResponse{}, nil
	}

	return authResponse{
		Authenticated: true,
		Principal:     key.ID,
		Metadata: map[string]string{
			"mkp.key_id":  key.ID,
			"mkp.user_id": key.UserID,
		},
	}, nil
}

func headerValue(m map[string][]string, name string) string {
	for k, v := range m {
		if strings.EqualFold(k, name) && len(v) > 0 {
			return strings.TrimSpace(v[0])
		}
	}
	return ""
}

// ------------------------------------------------------- chọn credential

// pickPayload là thân hook scheduler.pick. Nó mang thêm khối Options chứa tiêu
// đề, và đó là chỗ duy nhất lấy được chuỗi key ở hook này.
type pickPayload struct {
	scheduler.PickRequest
	Options struct {
		Headers  map[string][]string `json:"Headers"`
		Metadata map[string]any      `json:"Metadata"`
	} `json:"Options"`
}

// lầnĐọcVéĐầu ghi MỘT dòng cho lần chọn credential ĐẦU TIÊN của một tiến
// trình, và ghi dù có vé hay không.
//
// VÌ SAO CẦN MỘT DÒNG LOG CHO VIỆC NÀY. Phép kiểm chứng minh phía plugin, và
// mã máy chủ đọc được là nó chuyển tiêu đề của cổng nhận sang hook chọn
// credential. Nhưng trên bản chạy thật thì phép đo duy nhất có được là PHỦ
// ĐỊNH: tiêu đề không xuất hiện trong log request gửi lên nhà cung cấp. Số 0
// ấy nhất quán với CẢ HAI khả năng — "có tiêu đề nhưng không chuyển tiếp" và
// "chưa bao giờ đặt tiêu đề".
//
// VÀ BẢN ĐẦU CỦA DÒNG NÀY CŨNG KHÔNG PHÂN BIỆT ĐƯỢC HAI CHUYỆN. Nó chỉ ghi khi
// ĐỌC ĐƯỢC vé, nên không có dòng nào lại nhất quán với cả "chưa lượt nào đi
// qua cổng chọn" và "có đi qua mà vé không tới". Đúng ca ấy đã xảy ra: sau
// một bản trước, nhiều hàng danh mục được nuôi sau khi khởi động lại — tức cổng
// chọn CÓ chạy và CÓ rút được chuỗi key từ tiêu đề — mà không một dòng vé nào.
// Nên dòng này nay nổ cả hai chiều, và chiều âm kể luôn TÊN các tiêu đề nhận
// được: đó là thứ trả lời ngay "vé có nằm trong bộ tiêu đề không".
//
// HAI CỜ RIÊNG, không một cờ dùng chung. Máy chủ này còn phục vụ cả key của
// chính nó, và những lượt ấy không đi qua cổng nhận của plugin nên không bao
// giờ có vé. Một cờ dùng chung thì lượt đầu tiên thuộc loại đó sẽ ghi dòng âm
// rồi che chiều dương vĩnh viễn trong cả tiến trình — đúng cái bẫy mà dòng
// này được thêm vào để phá.
var (
	lầnĐọcVéĐầu   sync.Once
	lầnThiếuVéĐầu sync.Once
)

// tênTiêuĐề trả TÊN các tiêu đề, đã sắp, và KHÔNG BAO GIỜ trả giá trị: một
// trong những giá trị ấy là chuỗi key của người dùng.
func tênTiêuĐề(headers map[string][]string) []string {
	out := make([]string, 0, len(headers))
	for tên := range headers {
		out = append(out, tên)
	}
	sort.Strings(out)
	return out
}

// Pick chọn credential cho một request.
func (a *App) Pick(payload []byte) (scheduler.PickResponse, *scheduler.Refusal, error) {
	var req pickPayload
	if err := json.Unmarshal(payload, &req); err != nil {
		return scheduler.PickResponse{}, nil, nil
	}
	plaintext := request.ExtractKey(req.Options.Headers)
	if plaintext == "" {
		return scheduler.PickResponse{}, nil, nil
	}
	// Nuôi danh mục credential, bắn đi rồi quên. Đường chọn credential không
	// bao giờ được chờ một lần ghi danh mục, và phép ghi đó tự hạn chế tần suất
	// theo từng nhà cung cấp.
	if len(req.Candidates) > 0 {
		// Nguồn của model: chỉ ghi vào bộ nhớ, vòng nền xả xuống bảng.
		catalog.NoteModelCandidates(req.Model, req.Candidates)
		a.đờiNay().chạy("nuôi danh mục", func(context.Context) {
			if err := catalog.Harvest(a.DB, req.Provider, req.Candidates); err != nil {
				log.Printf("[mkp] nuôi danh mục: %v", err)
			}
		})
	}
	băm := crypto.HashKey(plaintext)
	// Vé phạm vi do cổng nhận ký. Có vé thì mã request là chắc chắn; không có
	// vé thì lượt này không đi qua cổng nhận của plugin, và phép ghép cũ theo
	// key và model là thứ duy nhất còn lại.
	phạmVi, cóPhạmVi := request.ParseScope(req.Options.Headers)
	if cóPhạmVi {
		lầnĐọcVéĐầu.Do(func() {
			log.Printf("[mkp] đọc được vé phạm vi ở cổng chọn credential, nhóm %q",
				phạmVi.GroupID)
		})
	} else {
		lầnThiếuVéĐầu.Do(func() {
			log.Printf("[mkp] cổng chọn credential KHÔNG thấy vé phạm vi; tên tiêu đề nhận được: %s",
				strings.Join(tênTiêuĐề(req.Options.Headers), ", "))
		})
	}
	// Phạm vi gói đi vào thân hook bằng một trường KHÔNG giải mã được từ JSON,
	// nên đường duy nhất vào được nó là qua chữ ký của vé, đã xác minh ở trên.
	pick := req.PickRequest
	if cóPhạmVi {
		pick.PackageScope = phạmVi.Refs
		pick.MustPick = a.Engine != nil && a.Engine.ComboTrying(phạmVi.RequestID)
	}
	resp, refusal, err := scheduler.HandlePick(a.DB, pick, băm)
	if pick.MustPick && refusal == nil {
		a.Engine.NotePicked(phạmVi.RequestID, resp.AuthID)
	}
	if refusal != nil {
		mãRequest := ""
		if cóPhạmVi {
			mãRequest = phạmVi.RequestID
		}
		a.ghiMãTừChối(mãRequest, băm, req.PickRequest.Model, refusal.Code)
	}
	return resp, refusal, err
}

// ghiMãTừChối nối một lần từ chối của cổng chọn credential về hàng request.
//
// HAI ĐƯỜNG, ưu tiên đường chắc chắn. Có vé phạm vi thì mã request là chính
// xác và gắn được đúng một hàng. Không có vé thì lùi về phép ghép theo key và
// model trong bộ nhớ của chính plugin, thứ không xác định thứ tự khi hai
// request cùng key cùng model đang chạy.
//
// Hook chọn credential của máy chủ không mang mã request; vé phạm vi là đường
// plugin tự dựng để bù, và nó không đòi sửa gì ở máy chủ.
//
// Không nối được thì IM LẶNG lùi về nhãn cũ. Một lần từ chối đã tới client
// rồi; chuyện còn lại chỉ là hàng trong sổ mang mã nào, và làm hỏng đường trả
// lời vì một cái nhãn là đổi sai chiều.
func (a *App) ghiMãTừChối(requestID, keyHash, model string, code outcome.Code) {
	if a.Engine == nil {
		return
	}
	if requestID != "" {
		a.Engine.NoteSchedulerRefusal(requestID, code)
		return
	}
	key, errKey := keys.ByHash(a.DB, keyHash)
	if errKey != nil {
		return
	}
	a.Engine.NoteSchedulerRefusalByKey(key.ID, model, code)
}
