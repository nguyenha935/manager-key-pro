package plugin

import (
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nguyenha935/manager-key-pro/internal/billing"
	"github.com/nguyenha935/manager-key-pro/internal/catalog"
	"github.com/nguyenha935/manager-key-pro/internal/crypto"
	"github.com/nguyenha935/manager-key-pro/internal/logging"
	"github.com/nguyenha935/manager-key-pro/internal/portal"
	"github.com/nguyenha935/manager-key-pro/internal/pricing"
	"github.com/nguyenha935/manager-key-pro/internal/referral"
	"github.com/nguyenha935/manager-key-pro/internal/store"
)

// Config bundles the plugin's runtime settings.
type Config struct {
	DBPath    string
	SecretKey string // 64 hex chars = 32 bytes for AES-256
	// Portal settings.
	PortalListen string
	// PortalBaseURL is the operator's declared public address, if any.
	PortalBaseURL string
	// PortalPath is where the user page answers; every tier lives inside it.
	PortalPath string
	// TunnelMode is portal.TunnelOff | TunnelQuick | TunnelNamed.
	TunnelMode       string
	TunnelBinary     string
	TelegramBotToken string
	WebhookSecret    string
	RegistrationOpen bool
	RequireApproval  bool
	MinPasswordLen   int
	LoginLockAfter   int
	SessionTTLDays   int
	// PortalPublicURL is the operator's declared public address; it wins over
	// PortalBaseURL and over a tunnel's own URL.
	PortalPublicURL string
	// CPAConfigPath points at the host's config.yaml; boot hashes its credential
	// blocks to name the same upstream account IDs the host uses.
	CPAConfigPath string
}

// App is the plugin's global state: DB handle + repos + config.
type App struct {
	db        *store.DB
	secretKey []byte
	portal    *portal.Server
	// tunnel is the cloudflared child of tunnel_mode: quick, nil otherwise. It is
	// held here so Close can kill it — a CPA restart must not leave an orphaned
	// process holding a tunnel open to a listener that is gone.
	tunnel *portal.Tunnel
	// portalCfg keeps the resolved path/mode/declared-URL so the panel can report
	// the public address without re-reading the plugin config.
	portalCfg Config
	// onRecharge lets the management layer fire referral rewards without a
	// direct import of the referral package from management.go.
	onRecharge func(userID string, amount int64, refID string)
}

// Boot opens the database and prepares the repositories.
func Boot(cfg Config) (*App, error) {
	if cfg.DBPath == "" {
		return nil, fmt.Errorf("db_path is required")
	}
	db, errOpen := store.Open(cfg.DBPath)
	if errOpen != nil {
		return nil, fmt.Errorf("open db: %w", errOpen)
	}
	secretKey, errDecode := hex.DecodeString(cfg.SecretKey)
	if errDecode != nil || len(secretKey) != 32 {
		if errClose := db.Close(); errClose != nil {
			log.Printf("[mkp] close db after secret decode failure: %v", errClose)
		}
		return nil, fmt.Errorf("secret_key must be 64 hex chars (32 bytes)")
	}
	version, errVersion := db.SchemaVersion()
	if errVersion != nil {
		if errClose := db.Close(); errClose != nil {
			log.Printf("[mkp] close db after schema version failure: %v", errClose)
		}
		return nil, fmt.Errorf("schema version: %w", errVersion)
	}
	// Seed runtime settings and the pricing table (no-ops after the first boot).
	if errDefaults := db.Settings().InitDefaults(); errDefaults != nil {
		log.Printf("[mkp] init settings: %v", errDefaults)
	}
	// Lựa chọn admin đã lưu trong panel thắng config.yaml: panel là nơi đổi
	// được không cần restart, nên nó cũng phải là nơi lựa chọn SỐNG QUA restart.
	// config.yaml còn lại vai trò giá trị khởi tạo cho lần chạy đầu.
	if stored := strings.TrimSpace(db.Settings().Get(store.SettingTunnelMode)); stored != "" {
		switch stored {
		case portal.TunnelOff, portal.TunnelQuick, portal.TunnelNamed:
			cfg.TunnelMode = stored
		}
	}
	if stored := strings.TrimSpace(db.Settings().Get(store.SettingPortalPublicURL)); stored != "" {
		cfg.PortalPublicURL = stored
	}
	if stored := strings.TrimSpace(db.Settings().Get(store.SettingPortalPath)); stored != "" {
		cfg.PortalPath = normalizePortalPath(stored)
	}
	if errSeed := billing.SeedPricing(db); errSeed != nil {
		log.Printf("[mkp] seed pricing: %v", errSeed)
	}
	// One-shot: backfill keys.last4 by decrypting each ciphertext one final
	// time. After this boot no code path reads the plaintext again — the reveal
	// endpoints are gone and only the masked form is ever returned.
	backfillLast4(db, secretKey)
	// Free holds left open by a crash (older than one hour).
	billing.ReleaseStale(db, staleHoldMaxAgeMs)
	// Keep reclaiming stale holds and expiring full-mode logs in the background.
	// Neither belongs on the request path: Purge is a full-table predicate and
	// ReleaseStale scans every open reservation.
	startJanitor(db)
	// Seed the upstream-account catalog from the host config. Missing file or
	// parse failure only warns — the scheduler.pick feed fills the catalog
	// regardless, and boot must not depend on the host's file layout.
	// Ask the host who it is routing to. This is the authoritative list — files
	// and observed traffic are both approximations of it — so it runs first and
	// the file imports below only fill in metadata the callback does not carry
	// (base_url, declared models).
	go func() {
		if count, errSync := SyncHostAuths(db); errSync != nil {
			log.Printf("[mkp] host auth list unavailable: %v", errSync)
		} else {
			log.Printf("[mkp] host credentials synced: %d", count)
		}
	}()
	if cfg.CPAConfigPath != "" {
		go func() {
			if errImport := catalog.ImportFromCPAConfig(db, cfg.CPAConfigPath); errImport != nil {
				log.Printf("[mkp] cpa config import skipped: %v", errImport)
			}
			// OAuth-style credentials live as files in the host's state
			// directory, not in config.yaml — antigravity accounts are only ever
			// files. Without this import they exist for the host but not for the
			// catalog: an operator sees four live accounts in CPA and an empty
			// provider list here.
			// CPA's own state directory sits next to config.yaml in the common
			// layout (config at <state>/config.yaml). Prefer the config's own
			// directory; the sibling .cli-proxy-api guess stays for installs
			// that keep the two apart.
			// Quét CẢ HAI thư mục ứng viên rồi mới dọn, thay vì dừng ở thư
			// mục đầu tiên có credential. Dừng sớm thì tập "credential đang
			// có" bị thiếu thư mục còn lại, và vế dọn trong SyncAuthDirs sẽ
			// xoá oan hàng của thư mục chưa được quét.
			catalog.SyncAuthDirs(db, authDirCandidates(cfg.CPAConfigPath))
		}()
	}
	setDBPath(cfg.DBPath)
	log.Printf("[mkp] booted: schema v%d, db %s", version, cfg.DBPath)
	a := &App{
		db: db, secretKey: secretKey, portalCfg: cfg,
		onRecharge: func(userID string, amount int64, refID string) { referral.OnRecharge(db, userID, amount, refID) },
	}
	// Start the user page listener. Empty PortalListen still means "off", but the
	// config layer now defaults it to ":8788", so switching it off is a deliberate
	// choice rather than what a fresh install gets by accident.
	if cfg.PortalListen != "" {
		a.portal = portal.New(db, portal.Config{
			Listen: cfg.PortalListen,
			// The page and its API both answer under this prefix, so one proxy
			// rule (path: ^/user) routes the whole thing to this listener.
			Path:             cfg.PortalPath,
			BaseURL:          a.publicURL(),
			TelegramBotToken: cfg.TelegramBotToken,
			WebhookSecret:    cfg.WebhookSecret,
			RegistrationOpen: cfg.RegistrationOpen,
			RequireApproval:  cfg.RequireApproval,
			MinPasswordLen:   cfg.MinPasswordLen,
			LoginLockAfter:   cfg.LoginLockAfter,
			SessionTTLDays:   cfg.SessionTTLDays,
			SecretKey:        secretKey,
		})
		a.portal.Start()

		if cfg.TunnelMode == portal.TunnelQuick {
			// The tunnel points at the loopback side of our own listener, not at
			// the configured bind address: ":8788" is not a destination, and
			// cloudflared only has to reach us locally.
			a.tunnel = portal.NewTunnel(cfg.TunnelBinary, "127.0.0.1"+listenPort(cfg.PortalListen))
			if errTunnel := a.tunnel.Start(); errTunnel != nil {
				// A tunnel that will not start is not a reason to have no plugin.
				// The listener is up either way and the panel reports the failure.
				log.Printf("[mkp] quick tunnel not started: %v", errTunnel)
			} else if url := a.tunnel.URL(); url != "" {
				a.portal.SetBaseURL(portal.PublicURL(cfg.PortalBaseURL, url, cfg.PortalListen, cfg.PortalPath))
			}
		}
	}
	return a, nil
}

// publicURL is the address to hand a user right now — theo ĐÚNG chế độ admin
// đang chọn. Một domain còn sót trong config.yaml không được thắng lựa chọn
// "native" hay "quick": panel sẽ hiện link mà user không vào được bằng đường đó.
func (a *App) publicURL() string {
	declared := a.portalCfg.PortalPublicURL
	if declared == "" {
		declared = a.portalCfg.PortalBaseURL
	}
	// Mode rỗng được truyền NGUYÊN VẸN: resolveMode phân biệt "chưa ai chọn"
	// (suy ra từ domain đã khai) với "chọn native". Đổi nó thành off ở đây là
	// làm mất phân biệt đó và phá các cài đặt chỉ khai portal_public_url.
	return portal.PublicURLForMode(a.portalCfg.TunnelMode, declared, a.tunnel.URL(),
		a.portalCfg.PortalListen, a.portalCfg.PortalPath)
}

// listenPort extracts ":8788" from any of ":8788", "0.0.0.0:8788",
// "127.0.0.1:8788", so a tunnel can dial loopback whatever the bind address is.
func listenPort(listen string) string {
	if idx := strings.LastIndex(listen, ":"); idx >= 0 {
		return listen[idx:]
	}
	return ":" + listen
}

// Close releases the database handle.
func (a *App) Close() error {
	if a == nil || a.db == nil {
		return nil
	}
	if a.tunnel != nil {
		a.tunnel.Stop()
	}
	if a.portal != nil {
		a.portal.Stop()
	}
	return a.db.Close()
}

// RestoreDB replaces the live database with an uploaded SQLite file. It writes
// the file aside, validates it opens, closes the current handle and swaps in the
// restored file. Requires a plugin restart for the WAL/connections to settle;
// the swap here reopens the same path after VACUUM INTO wrote the new file.
func (a *App) RestoreDB(data []byte) error {
	if a == nil || a.db == nil {
		return fmt.Errorf("plugin not booted")
	}
	tmp := a.dbPath() + ".restore"
	if errWrite := os.WriteFile(tmp, data, 0600); errWrite != nil {
		return fmt.Errorf("write restore file: %w", errWrite)
	}
	// Close the current DB, move the restore file into place, reopen.
	path := a.dbPath()
	if errClose := a.db.Close(); errClose != nil {
		return fmt.Errorf("close db: %w", errClose)
	}
	// Remove WAL/SHM so they do not shadow the restored file.
	_ = os.Remove(path + "-wal")
	_ = os.Remove(path + "-shm")
	if errRename := os.Rename(tmp, path); errRename != nil {
		return fmt.Errorf("rename restore file: %w", errRename)
	}
	db, errOpen := store.Open(path)
	if errOpen != nil {
		return fmt.Errorf("reopen restored db: %w", errOpen)
	}
	a.db = db
	log.Printf("[mkp] database restored from upload (%d bytes)", len(data))
	return nil
}

func (a *App) dbPath() string {
	// The store does not expose the path; keep it in sync via a package var.
	return dbPathGlobal
}

// dbPathGlobal mirrors the path used at Boot so RestoreDB can locate the file.
var dbPathGlobal string

// BootPath stores the db path for later use (called from Boot via setDBPath).
func setDBPath(p string) { dbPathGlobal = strings.TrimSpace(p) }

// staleHoldMaxAgeMs is how long a reservation may stay open before the janitor
// assumes its request died and gives the hold back. It must stay comfortably
// above the slowest realistic upstream call so a live request is never refunded
// while it is still streaming.
const staleHoldMaxAgeMs int64 = 15 * 60 * 1000

// janitorInterval is how often the background sweep runs.
const janitorInterval = 5 * time.Minute

// startJanitor runs the periodic maintenance sweep for the life of the process.
// The plugin has no shutdown hook, so the goroutine is intentionally unbounded;
// it holds no state beyond the db handle.
func startJanitor(db *store.DB) {
	go func() {
		ticker := time.NewTicker(janitorInterval)
		defer ticker.Stop()
		lastPricingSync := int64(0)
		for range ticker.C {
			billing.ReleaseStale(db, staleHoldMaxAgeMs)
			logging.Purge(db)
			// Q49: dọn lại việc gán usage ↔ attempt của DỮ LIỆU CŨ, đúng MỘT LẦN
			// trong đời một DB. Chạy Ở ĐÂY, không ở boot: lần deploy đầu đặt nó
			// trong migrate v18 và nó chặn cửa hơn 4 phút — CPA không mở được cổng,
			// cả hệ thống trả 502. Mỗi vòng janitor một lô nhỏ, giữa các lô CPA
			// phục vụ bình thường; con trỏ tiến độ nằm trong settings nên restart
			// không mất chỗ dừng.
			//
			// Gác bằng BackfillFinalDone, KHÔNG chỉ BackfillDone: usage_records còn
			// được ghi liên tục nên MAX(id) luôn vượt con trỏ khi có lưu lượng, và
			// BackfillDone mở lại khối này mỗi nhịp. Đo trên journal sau Q58: hai
			// câu UPDATE toàn bảng (mỗi câu ~8 giây giữ khoá ghi) chạy gần như mọi
			// tick 5 phút — và ReaggregateRequestLogs chính là bước xoá input về 0
			// khép vòng lặp 62 hàng. Luồng chạy thật KHÔNG cần backfill: Claim ghép
			// usage ↔ attempt ngay khi usage về; đây chỉ là phần dọn lịch sử.
			if !db.BackfillFinalDone() {
				moved, errBackfill := db.BackfillUsageAttribution(200)
				if errBackfill != nil {
					log.Printf("[mkp] q49 backfill: %v", errBackfill)
				} else if moved > 0 {
					log.Printf("[mkp] q49 backfill: gan lai %d usage record ve dung request", moved)
				}
				// Ba bước tổng hợp là UPDATE TOÀN BẢNG (~8 giây/câu). Chỉ chạy khi
				// đã dồn hết lịch sử, rồi CHỐT CỜ để không bao giờ chạy lại — kể cả
				// khi lưu lượng mới đẩy MAX(id) lên và BackfillDone lại thành false.
				if db.BackfillDone() {
					// DeriveAttemptTotals chạy Ở ĐÂY để dọn hàng bị ĐẾM CACHE HAI
					// LẦN: công thức cũ của nó cộng cache lên trên input trong khi
					// input đã gồm cache, làm 22.437 lượt mang tổng gần gấp đôi.
					// Trước bản này nó chỉ chạy khi một lô có usage đổi chủ, nên
					// hàng x2 cũ không bao giờ được sửa lại.
					if n, errDer := db.DeriveAttemptTotals(); errDer != nil {
						log.Printf("[mkp] q49 dan xuat tong token luot goi: %v", errDer)
					} else if n > 0 {
						log.Printf("[mkp] q49 dan xuat lai tong token cho %d luot goi", n)
					}
					if _, errAtt := db.ReconcileAttemptOutcomes(); errAtt != nil {
						log.Printf("[mkp] q49 dong bo nhan luot goi: %v", errAtt)
					}
					if _, errAgg := db.ReaggregateRequestLogs(); errAgg != nil {
						log.Printf("[mkp] q49 tong hop hang request: %v", errAgg)
					}
					db.MarkBackfillFinalDone()
					log.Printf("[mkp] q49 backfill: XONG toan bo bang (chot mot lan)")
				}
			}
			// Q59: điền CÂU LỖI CỦA HOST vào cột bất biến host_error_message cho hàng
			// cũ. Chạy TRƯỚC mọi vòng gán nhãn, và vòng gán nhãn có cờ đợi riêng —
			// evidenceOf từ nay đọc CHÍNH cột đó làm bậc 4 của chuẩn phân loại, nên
			// gán nhãn trước khi điền là đọc một cột rỗng rồi kết luận "không nguồn
			// nào biết nguyên nhân", và con trỏ gán nhãn đi một chiều nên kết luận đó
			// đứng lại vĩnh viễn. Đo trên DB thật: 3.633 hàng còn câu thật ở
			// error_message, 104 hàng nữa cứu lại được từ request_attempts.
			if !db.HostErrorBackfillDone() {
				filled, errHost := db.BackfillHostErrorSweep()
				if errHost != nil {
					log.Printf("[mkp] q59 dien cau loi host: %v", errHost)
				} else if filled > 0 {
					log.Printf("[mkp] q59 dien cau loi host cho %d hang", filled)
				}
				if db.HostErrorBackfillDone() {
					log.Printf("[mkp] q59 dien cau loi host: XONG toan bo bang")
				}
			}
			// Q61: hiệu chuẩn tỉ lệ byte/token từ chính hàng mà nhà cung cấp ĐÃ tự đo.
			// Chạy TRƯỚC vòng cứu vì vòng cứu đọc tỉ lệ này. Rẻ: một câu GROUP BY, và
			// chỉ ghi khi trung vị thật sự đổi.
			if _, errCal := db.CalibrateBytesPerToken(); errCal != nil {
				log.Printf("[mkp] q61 hieu chuan ty le byte/token: %v", errCal)
			}
			// Q61: đọc token cho hàng mà đường usage của host không mang về. HAI nhánh,
			// hết: thân upstream khai thì dùng luôn, không khai thì tự đếm từ
			// request_bytes. Chạy TRƯỚC vòng gán nhãn — bậc 2 của ClassifyFinal coi
			// token đọc được là bằng chứng ĐÃ PHỤC VỤ.
			//
			// CỔNG CHỈ ĐẾM ỨNG VIÊN, không hỏi con trỏ ở đâu và luật bản mấy: điều kiện
			// ứng viên tự nó là cửa gác (hàng có token thì tự rời tập), nên không còn
			// con trỏ để đóng băng và không còn epoch để phá cái đóng băng đó. Bản trước
			// cần hai vế ở đây chính vì cổng đếm-sau-con-trỏ khoá việc đặt lại con trỏ.
			if db.RequestLogs().RecoveryPending() > 0 {
				fixed, seen, estimated := logging.RecoverSweep(db)
				if seen > 0 {
					log.Printf("[mkp] q61 doc token: xet %d hang, sua %d hang", seen, fixed)
				}
				// Hàng TỰ ĐẾM phải được tính tiền, bằng ĐÚNG hàm mà hook dùng. Vòng dọn
				// không tự làm được: internal/billing đã import internal/logging nên gọi
				// ngược lại là vòng tròn import — tầng này là chỗ duy nhất import cả hai.
				for _, row := range estimated {
					chargeEstimatedUsage(row.LogRow, row.Usage)
				}
			}
			// Q51: gán lại nhãn cho hàng log cũ theo chuẩn "kết quả nói theo lượt
			// fallback CUỐI". Chạy SAU Q49 (dồn usage về đúng request) và SAU Q52
			// (cứu token) — nhãn phụ thuộc token: bậc 2 của ClassifyFinal coi
			// TOKEN CỨU ĐƯỢC là bằng chứng đã phục vụ. Gán nhãn trước khi cứu là
			// ghi nhãn sai rồi để nó đứng yên: con trỏ gán nhãn đã đi qua, không
			// ai quay lại. Dry-run trên bản sao DB thật đã cho thấy đúng lỗi đó —
			// 15 hàng cứu được token ra mà nhãn không đổi.
			//
			// RelabelSweep chạy NHIỀU lô nhỏ trong một vòng, mỗi lô một giao dịch,
			// dừng ở trần 20 giây. 200 hàng mỗi 5 phút thì 34.874 hàng mất hơn 14
			// tiếng — admin phải đợi qua đêm mới thấy nhãn đúng; còn một câu quét cả
			// bảng là đúng lỗi Q49b (khoá ghi hàng phút, CPA trả 502). Giữa hai lô
			// khoá được nhả nên CPA vẫn phục vụ bình thường.
			// Gác bằng BackfillFinalDone, KHÔNG bằng BackfillDone — cùng bài học đã
			// ghi ở khối Q49 phía trên, chỉ đi theo chiều ngược.
			//
			// BackfillDone so con trỏ q49_backfill_cursor với MAX(usage_records.id).
			// Chỗ DUY NHẤT đẩy con trỏ đó nằm TRONG khối Q49, mà khối đó đã bị chính
			// cờ q49_backfill_final_done khoá MỘT LẦN cho cả đời DB (đúng thiết kế —
			// hai câu UPDATE toàn bảng không được chạy lại trên dữ liệu sống). Nên sau
			// phút cờ đó bật, con trỏ đóng băng vĩnh viễn, MAX(id) cứ tăng theo lưu
			// lượng, và BackfillDone false MÃI MÃI.
			//
			// Đo trên hệ thật 2026-08-31: q51 chạy lần cuối 07:58:35 — đúng tick cờ
			// bật — rồi im lặng suốt 5 tiếng. 20.500 hàng không được gán lại theo luật
			// mới, và mọi lần tăng RelabelStandardVersion vô hiệu lực từ khoá này.
			//
			// BackfillFinalDone là CỜ BỀN: "lịch sử đã dồn xong" là một sự đã xong,
			// không phải một phép so động. Đó cũng chính là từ khoá mà khối Q49 dùng để
			// tự khoá — cùng một câu hỏi thì phải cùng một câu trả lời.
			if db.BackfillFinalDone() && db.HostErrorBackfillDone() && !db.RelabelDone() {
				changed, seen := logging.RelabelSweep(db)
				if seen > 0 {
					log.Printf("[mkp] q51 relabel: xet %d hang, sua nhan %d hang", seen, changed)
				}
				if db.RelabelDone() {
					log.Printf("[mkp] q51 relabel: XONG toan bo bang")
				}
			}
			// Q57: gán lại nhãn cho CỬA SỔ HÀNG MỚI NHẤT, mỗi vòng, KHÔNG theo con trỏ.
			//
			// Con trỏ Q51 đi một chiều nên nó KHÔNG BAO GIỜ quay lại một hàng đã xét.
			// Hàng nào được xét trước khi bằng chứng của nó về thì mang nhãn sai vĩnh
			// viễn — và bằng chứng về muộn là chuyện thường xuyên (request.complete và
			// usage.handle đi trên hai hàng đợi, usage về trung bình ~1,2 giây sau khi
			// hàng log sinh). Đo được hàng 47196/47070 mang 'failed/client_canceled'
			// trong khi có 183.333 / 180.813 token vào và đã thu tiền, và 14 hàng
			// 'usage_missing' đứng lại cùng cơ chế.
			//
			// Chạy SAU Q51 và SAU Q52 vì cùng lý do: nhãn phụ thuộc token.
			//
			// CŨNG ĐỢI cờ Q59 như vòng Q51: từ bản 7 vòng này được HAI CHIỀU (nó có
			// thể HẠ nhãn), nên chạy nó trên một cột host_error_message chưa điền là
			// hạ nhãn của hàng cũ bằng một cột rỗng — đúng thứ mà cái chặn một hướng
			// vừa bỏ đã từng che.
			if db.HostErrorBackfillDone() {
				if changed, seen := logging.RelabelRecent(db); changed > 0 {
					log.Printf("[mkp] q57 gan nhan lai cua so moi: xet %d hang, sua %d hang",
						seen, changed)
				}
			}
			// Attempt đã đăng ký mà không bao giờ có usage (vài đường upstream
			// của CPA không publish) phải được đóng, nếu không chuỗi retry của
			// request đó hiện "đang xử lý" vĩnh viễn. Cùng trần 15 phút với hold.
			if n, errExpire := db.RequestAttempts().ExpireStaleInFlight(staleHoldMaxAgeMs); errExpire != nil {
				log.Printf("[mkp] expire stale attempts: %v", errExpire)
			} else if n > 0 {
				log.Printf("[mkp] closed %d stale in-flight attempts", n)
			}
			// Hàng REQUEST treo, cùng lý do và cùng trần tuổi: request.complete là
			// hook duy nhất đóng hàng, nên restart giữa lượt gọi để lại hàng
			// 'in_flight' vĩnh viễn (10 hàng trên DB thật, cũ nhất mười ngày).
			if n, errExpire := db.RequestLogs().ExpireStaleInFlight(staleHoldMaxAgeMs); errExpire != nil {
				log.Printf("[mkp] expire stale request logs: %v", errExpire)
			} else if n > 0 {
				log.Printf("[mkp] closed %d stale in-flight request logs", n)
			}
			if _, errPrune := db.Sessions().DeleteExpired(); errPrune != nil {
				log.Printf("[mkp] prune sessions: %v", errPrune)
			}
			// Daily price sweep, inside the janitor so neither boot nor any
			// request ever waits on network I/O.
			if now := store.Now(); now-lastPricingSync >= 24*time.Hour.Milliseconds() {
				lastPricingSync = now
				result := pricing.SyncAll(db)
				for _, src := range result.Sources {
					if src.OK {
						_ = db.Settings().SetInt(store.SettingPricingLastSync, now)
						break
					}
				}
			}
		}
	}()
}

// backfillLast4 fills keys.last4 for rows created before v4. Keys that fail to
// decrypt (encryption_key changed) keep an empty last4 and display prefix-only.
func backfillLast4(db *store.DB, secretKey []byte) {
	rows, errQuery := db.SQL().Query(
		`SELECT id, key_cipher, key_nonce FROM keys WHERE last4 IS NULL OR last4 = ''`)
	if errQuery != nil {
		log.Printf("[mkp] last4 backfill query: %v", errQuery)
		return
	}
	type pending struct {
		id     string
		cipher []byte
		nonce  []byte
	}
	var items []pending
	for rows.Next() {
		var p pending
		if errScan := rows.Scan(&p.id, &p.cipher, &p.nonce); errScan == nil {
			items = append(items, p)
		}
	}
	_ = rows.Close()
	failed := 0
	for _, p := range items {
		plain, errDec := crypto.DecryptKey(p.cipher, p.nonce, secretKey)
		if errDec != nil {
			failed++
			continue
		}
		if _, errExec := db.SQL().Exec(`UPDATE keys SET last4 = ? WHERE id = ?`,
			crypto.Last4(plain), p.id); errExec != nil {
			failed++
		}
	}
	if len(items) > 0 {
		log.Printf("[mkp] last4 backfill: %d keys, %d failed decrypt", len(items), failed)
	}
}

// authDirCandidates liệt kê chỗ CPA có thể giữ credential dạng file. Boot và nút
// "Quét lại" phải dùng CÙNG danh sách này: vế dọn trong SyncAuthDirs xoá theo
// "không thư mục nào còn chứa", nên hai chỗ quét hai danh sách khác nhau sẽ xoá
// oan hàng của thư mục mà danh sách kia mới thấy.
//
// CPA để state cạnh config.yaml trong layout thường gặp (config ở <state>/
// config.yaml); .cli-proxy-api cạnh nó là layout của bản cài tách hai chỗ.
func authDirCandidates(cpaConfigPath string) []string {
	base := filepath.Dir(cpaConfigPath)
	return []string{
		base,
		filepath.Clean(filepath.Join(base, "..", ".cli-proxy-api")),
	}
}
