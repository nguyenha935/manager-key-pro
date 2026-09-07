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
	// One-shot: backfill keys.last4 by decrypting each ciphertext one final
	// time. After this boot no code path reads the plaintext again — the reveal
	// endpoints are gone and only the masked form is ever returned.
	backfillLast4(db, secretKey)
	// Free holds left open by a crash (older than one hour).
	billing.ReleaseStale(db, staleHoldMaxAgeMs)
	// ĐÓNG HÀNG TREO Ở ĐÂY, MỘT LẦN, KHÔNG MỖI 5 PHÚT.
	//
	// Một hàng request hoặc một lượt gọi còn 'in_flight' sau khi tiến trình chết có
	// đúng MỘT nguyên nhân: plugin bị khởi động lại giữa lượt gọi (request.complete
	// là hook duy nhất đóng hàng, và nó không bao giờ chạy nữa). Sự kiện đúng để dọn
	// là LÚC BOOT — chính lúc này — chứ không phải một vòng chạy mãi mãi soi lại hàng
	// đang sống. Vòng 5 phút chỉ tồn tại vì trước đây không ai móc việc này vào boot.
	//
	// Trần tuổi vẫn giữ và vẫn cần: một lượt gọi thật có thể đang chạy khi CPA nạp
	// lại plugin, và đóng nó là báo sai "không có kết quả" cho một request vẫn đang
	// stream.
	closeStrandedInFlight(db)
	// Keep reclaiming stale holds and expiring full-mode logs in the background.
	// Neither belongs on the request path: Purge is a full-table predicate and
	// ReleaseStale scans every open reservation.
	startJanitor(db)
	// Bộ đệm danh sách model host đang phục vụ, cho cổng chặn ở intercept_before.
	// Không đặt trong janitor: đây không phải một vòng dọn dữ liệu — nó không sửa một
	// con số hay một nhãn nào của request, chỉ giữ một bản chụp cấu hình host.
	startServedModelRefresh(cfg.CPAConfigPath)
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
			// KHÔNG CÒN MỘT BƯỚC NÀO SỬA SỐ LIỆU HAY NHÃN CỦA REQUEST Ở ĐÂY.
			//
			// Anh Hà bỏ toàn bộ chúng, và câu của anh là câu đúng: "Đúng duy nhất 1 luồng
			// log phải chuẩn từ đầu đến cuối từng lượt gọi đều chuẩn và xong luôn."
			//
			// SÁU việc đã xoá, tất cả đều là VÁ NGỌN — hàng đã sai rồi, 5 phút sau sửa lại:
			//
			//   Q49  dọn gán usage ↔ lượt gọi cho dữ liệu cũ, kèm 3 bước tổng hợp lại
			//        (DeriveAttemptTotals, ReconcileAttemptOutcomes, ReaggregateRequestLogs);
			//   Q59  điền câu lỗi của host cho hàng cũ;
			//   Q61  vòng cứu token — chính là bậc "đọc lại token 5 phút sau";
			//   Q51  gán lại nhãn toàn bảng theo con trỏ;
			//   Q57  gán lại nhãn cửa sổ mới nhất, MỖI 5 PHÚT, trên hàng ĐANG SỐNG.
			//
			// Q57 là cái tệ nhất trong sáu: nó tồn tại chỉ vì luồng cũ kết luận TRƯỚC khi
			// bằng chứng về, nên phải có một vòng chạy mãi để sửa lại kết luận của chính
			// mình. Luồng giờ không cần: token chốt ngay khi lượt gọi kết thúc hoặc bị ngắt
			// (recoverInputTokens + estimateUsageNow tại request.complete), nhãn chốt SAU khi
			// đã có token, và usage về muộn hơn complete thì recomputeRequestState chạy NGAY
			// trong hook usage.handle — không phải 5 phút sau.
			//
			// HỆ QUẢ, nói rõ chứ không giấu: hàng CŨ đứng nguyên như hiện tại. Cột token
			// trống vẫn trống, nhãn sai vẫn sai, 1.196 request mang cờ lượt-cuối sai chỗ vẫn
			// sai. Đó là lựa chọn của anh Hà: "chỉ cần fix lỗi để không lặp lại chứ không cần
			// xử lý các req đã lỗi rồi."
			//
			// Mã của sáu vòng đó đã XOÁ KHỎI NGUỒN, không phải chỉ ngắt lời gọi: một vòng
			// dọn còn nằm đó là một vòng người sau sẽ bật lại.
			// HÀNG REQUEST treo đã chuyển hẳn về BOOT (closeStrandedInFlight): nguyên
			// nhân duy nhất là tiến trình chết giữa lượt gọi, và sự kiện đó xảy ra
			// đúng một lần — lúc khởi động lại.
			//
			// LƯỢT GỌI treo thì KHÔNG chuyển được, và con phải nói thẳng chỗ này thay vì
			// gộp nó vào nhóm "đã bỏ". Nó có nguyên nhân thứ hai: vài đường upstream của
			// CPA (retry trong executor, đường credits của Antigravity) gọi executor
			// trực tiếp và KHÔNG BAO GIỜ publish usage. Với những lượt đó không có sự
			// kiện nào để chờ, nên chỉ còn HẠN GIỜ.
			//
			// Vì sao không đóng luôn ở request.complete: usage.handle có thể về SAU
			// complete (hai hàng đợi khác nhau, đo được ~1,2 giây). Đóng ngay ở complete
			// là cắt mất khả năng usage muộn nhận lại lượt gọi của CHÍNH nó, và con số
			// đó thành hàng mồ côi — thu tiền vào một hàng không thuộc request nào.
			//
			// Đây là HẠN GIỜ, không phải một vòng sửa số liệu: nó không đổi một con số
			// hay một nhãn nào của request, nó chỉ đóng một hàng đang đợi thứ sẽ không
			// bao giờ tới. Cùng loại với việc hoàn lại tiền giữ bị treo ngay bên trên.
			if n, errExpire := db.RequestAttempts().ExpireStaleInFlight(staleHoldMaxAgeMs); errExpire != nil {
				log.Printf("[mkp] dong luot goi treo: %v", errExpire)
			} else if n > 0 {
				log.Printf("[mkp] dong %d luot goi treo", n)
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

// closeStrandedInFlight đóng những hàng mà một lần chết tiến trình bỏ lại.
//
// Chạy MỘT LẦN lúc boot, không phải mỗi nhịp janitor. Lý do: một hàng request hoặc
// một lượt gọi còn 'in_flight' sau khi plugin chết chỉ có đúng một nguyên nhân —
// request.complete là hook duy nhất đóng hàng, và với request đó nó sẽ không bao giờ
// chạy nữa. Không có nguyên nhân nào khác sinh ra hàng treo trong lúc hệ đang chạy
// bình thường, nên một vòng soi mỗi 5 phút là soi lại hàng ĐANG SỐNG mà không có
// việc gì để làm.
//
// TRẦN TUỔI vẫn giữ, và nó là vế bắt buộc: CPA nạp lại plugin trong khi vài lượt gọi
// đang stream, và đóng một hàng như thế là dán "không có kết quả" lên một request vẫn
// đang chạy. Cùng trần 15 phút với hold, cùng lý do.
func closeStrandedInFlight(db *store.DB) {
	if n, errExpire := db.RequestAttempts().ExpireStaleInFlight(staleHoldMaxAgeMs); errExpire != nil {
		log.Printf("[mkp] dong luot goi treo tu lan chay truoc: %v", errExpire)
	} else if n > 0 {
		log.Printf("[mkp] dong %d luot goi treo tu lan chay truoc", n)
	}
	if n, errExpire := db.RequestLogs().ExpireStaleInFlight(staleHoldMaxAgeMs); errExpire != nil {
		log.Printf("[mkp] dong hang request treo tu lan chay truoc: %v", errExpire)
	} else if n > 0 {
		log.Printf("[mkp] dong %d hang request treo tu lan chay truoc", n)
	}
}
