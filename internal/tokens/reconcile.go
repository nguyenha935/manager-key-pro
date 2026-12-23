package tokens

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Hai hằng số dưới đây là toàn bộ phần "đoán" còn lại của hệ thống. Tỷ lệ quy
// đổi ký tự sang token đã chuyển sang ratio.go, nơi nó được ĐO chứ không đoán.
const (
	// MaxBytesPerToken là ngưỡng nghi ngờ cho lời khai token VÀO, tính trên độ
	// dài thân request. Chọn từ số đo chứ không từ cảm tính: nhóm khai thật nằm
	// trong khoảng 0,33 tới 5,31 byte một token; nhóm khai gian nằm từ 87 tới
	// 25.315. Khoảng trống giữa hai nhóm rất rộng, và 40 nằm giữa.
	//
	// AUDIT 2026-09-21: lớp này CHƯA TỪNG BẮN. Trên 8.809 dòng chốt, 0 dòng
	// mang ghi chú của nó, và tỷ lệ byte trên token cao nhất đo được là 21,4 so
	// với ngưỡng 40. Nhóm khai gian 87 tới 25.315 không còn trong lưu lượng
	// hiện tại. Giữ vì nó gần như không tốn gì và gác một lớp lỗi thật, nhưng
	// đừng đọc sự tồn tại của nó thành "chiều vào đã được canh": nó chưa có
	// dịp chứng minh điều đó trên dữ liệu này.
	MaxBytesPerToken = 40.0

	// MinCharsPerOutputToken: khai ra ít hơn số ký tự chia cho ngần này thì coi
	// là khai thiếu. Ba là sàn vật lý cho một token tiếng Việt, nên mười hai là
	// khoảng bốn lần sàn — đủ rộng để không bắt nhầm, đủ chặt để bắt được lời
	// khai chỉ bằng một phần trăm thực tế.
	//
	// AUDIT 2026-09-21: lớp này đã bắn 6 lần trên 8.809 dòng chốt. Nó chỉ gác
	// chiều khai THIẾU; chiều khai VƯỢT không có lớp nào và mới chỉ được ghi
	// chú, xem NoteOutputVuotSan.
	MinCharsPerOutputToken = 12
)

// Source nói con số cuối cùng đến từ đâu.
type Source string

const (
	// SourceUpstream: nhà cung cấp có khai, và lời khai qua được kiểm chéo.
	SourceUpstream Source = "upstream"
	// SourceEstimated: tự ước lượng từ lượng nội dung đã đếm được.
	SourceEstimated Source = "estimated"
	// SourceNone: không có gì để tính.
	SourceNone Source = "none"
)

// ReconcileInput là mọi thứ biết được về một lượt tại thời điểm chốt.
type ReconcileInput struct {
	Usage        Usage
	ServedChars  int64
	RequestChars int64
	RequestBytes int64
	// Thân request có dùng bộ nhớ đệm nhắc hay không. Khi có, độ dài thân KHÔNG
	// còn là thước hợp lệ cho token vào: thân mang cả phần đã đệm mà nhà cung
	// cấp không tính vào token vào.
	HasCacheControl bool
	SourceFormat    string
	// Provider là nhà cung cấp của credential được chọn cho request. Với quy
	// ước nó chỉ lên tiếng ở hai chỗ: định dạng trình khách lạ, và một ngoại lệ
	// translator (antigravity vào OpenAI Chat). Khung plugin nhận đã được dịch
	// sang định dạng trình khách, nên SourceFormat mới quyết định. Xem
	// ConventionOf.
	Provider string
	// ImageTokens là token ảnh ước lượng từ kích thước ảnh trong thân, xem
	// BodySize.ImageTokens. Chỉ cộng vào phép ƯỚC LƯỢNG chiều vào: số ký tự của
	// thân đã trừ phần ảnh, nên thiếu khoản này là ước lượng hụt đúng bằng nó.
	ImageTokens int64
	// Upstream báo Usage là SỐ THÔ của upstream, tức bản ghi máy chủ gửi qua
	// usage.handle, chưa qua translator nào. Quy ước khi ấy đi theo nhà cung
	// cấp (ConventionOfUpstream), không theo định dạng trình khách. Mọi bước
	// còn lại giống hệt đường phản hồi: một pipeline cho cả hai biểu diễn.
	Upstream bool
	// Ratio là cặp tỷ lệ quy đổi ký tự sang token. Để trống thì dùng mặc định.
	//
	// Truyền VÀO chứ không tự tra: gói này là hàm thuần, và giữ nó thuần là lý
	// do nó kiểm được bằng khung mẫu thật. Người gọi biết tra tỷ lệ ở đâu.
	Ratio Ratios
	// OpeningFactor là hệ số hiệu chỉnh số máy chủ tự đếm ở khung mở đầu cho
	// model đã phục vụ, xem OpeningFactorFor. Để trống thì luồng bị cắt trước
	// khung usage cuối dùng số tự đếm của plugin.
	OpeningFactor OpeningFactor
	// Delivered nói người gọi đã nhận một kết quả KHÔNG PHẢI CHỮ, như vector
	// của embeddings hay một tấm ảnh. Bộ đếm ký tự không thấy kết quả ấy và lời khai không có
	// token ra nào, nên thiếu cờ này một lượt embeddings thành công bị coi là
	// chưa trả gì: không thu, và hoàn nguyên phần giữ chỗ.
	Delivered bool
	// MeasuredInput và MeasuredOutput là token đo được từ thứ KHÔNG phải ký tự:
	// thời lượng âm thanh đã phát và ngữ cảnh phiên của Gemini Live. Chỉ cộng vào
	// phép ước lượng, tức khi nhà cung cấp không khai gì, như ImageTokens.
	MeasuredInput, MeasuredOutput int64
	// Host là lời khai của bản ghi máy chủ cho chính lượt đã phục vụ, đã phân
	// loại. Nó phân xử ba ô chiều vào, xem takeHostInput. Nil khi không có bản
	// ghi nào vừa ghép chắc chắn vừa khai trọn, xem HostClaim.
	Host *Shape
}

// Result là kết quả hợp nhất.
type Result struct {
	Shape  Shape
	Source Source
	// Quality ghi lại vì sao con số ra như vậy, để soi về sau. Rỗng khi không
	// có gì đáng nói.
	Note string
	// RealOutput: lượt này đã thật sự trả chữ cho người dùng hay chưa.
	RealOutput bool
	// InputGuessed: không khung nào và không bản ghi nào khai chiều vào dùng được, nên
	// ba ô chiều vào là số ước lượng.
	InputGuessed bool
}

// DropInput bỏ chiều vào, chỉ giữ phần đã trả cho khách.
func (r *Result) DropInput(note string) {
	r.Shape.UncachedInput, r.Shape.CacheRead, r.Shape.CacheWrite = 0, 0, 0
	r.Shape.Total = r.Shape.Billable() + r.Shape.Unclassified
	r.Note = JoinNote(r.Note, note)
}

// NoteCacheSilent là ghi chú cho trường hợp thân có cờ đệm mà nhà cung cấp
// không khai token đệm nào. Nó là một hằng để cả phép đo của verify-prod lẫn
// màn hình nhận ra đúng chuỗi ấy.
const NoteCacheSilent = "thân xin dùng đệm nhưng nhà cung cấp không khai token đệm nào"

// NoteOutputVuotSan là ghi chú cho lời khai token ra vượt XA lượng chữ đã thật
// sự đi qua.
//
// TIỀN ĐỀ ĐẦU CỦA CHÍNH GHI CHÚ NÀY SAI, và nó báo oan ngay 100 giây sau khi
// lên bản chạy. Bản đầu lấy sàn là "một token không ngắn hơn một ký tự" rồi so
// shape.Output với ServedChars. Nhưng bộ đếm đếm RUNE, còn một rune nhiều byte
// tốn nhiều token, nên tỷ lệ ký tự trên token TỤT XUỐNG DƯỚI 1 một cách hoàn
// toàn hợp lệ với chữ nhiều byte. Sàn vật lý thật nằm ở BYTE trên token, không
// phải ký tự trên token, mà số byte đã phục vụ thì hệ này không lưu.
//
// ĐÃ ĐO TRỌN VẸN mức sai của sàn cũ, sau khi nó chạy 42 phút trên bản chạy: nó
// gán nhãn 8 lượt, và soi lại từng lượt thì 8 TRÊN 8 đều hợp lệ, không lượt nào
// vượt thật. Tỷ lệ của chúng nằm trong 0,641 tới 0,962, tổng tiền trên nhóm ấy
// 3.556.300 micro. Tám nhãn đó đã bị cắt khỏi sổ vì chúng làm phép đo của
// verify-prod nói sai; tệp dữ liệu được chụp trước khi cắt.
//
// NGƯỠNG LẤY TỪ KHOẢNG TRỐNG ĐO ĐƯỢC, cùng cách MaxBytesPerToken được chọn.
// Trên 1.680 phản hồi đo bằng chính bộ đếm này, mười bốn giá trị thấp nhất là
// 0,001 0,007 rồi một chùm 0,043 tới 0,049, sau đó nhảy lên 0,102. Ngưỡng 0,05
// nằm đúng trong khoảng trống ấy, bắn 14 trên 1.680 lượt, và cả mười bốn đều
// nằm trong dải vượt 20 tới 8.661 lần. Tỷ lệ hợp lệ thấp nhất đo được là 0,641,
// tức cách ngưỡng 12,8 lần.
//
// ĐÂY LÀ CHIỀU DUY NHẤT KHÔNG CÓ LỚP NÀO GÁC, và nó là chiều đắt nhất. Audit
// ngày 2026-09-21 đếm số lần bắn của từng lớp trên 8.809 dòng chốt: kiểm chéo
// chiều vào 0 lần, kiểm chéo chiều ra (khai THẤP) 6 lần, nhà cung cấp im lặng
// hoàn toàn 0 lần. Trong khi đo trên toàn bộ log gốc bằng chính bộ đếm này:
// 1.686 phản hồi khai từ 200 token ra trở lên, 38 lượt khai vượt sàn với bội
// số trung vị 21 lần và cao nhất 963 lần — một lượt claude-opus-5 khai 99.164
// token ra cho 103 ký tự chữ thật, thu 2.569.168 micro.
//
// VÌ SAO CHỈ GHI CHÚ, KHÔNG GHI LẠI CON SỐ. Ghi lại sẽ bắn trên 2,5% lưu lượng,
// tức nhiều hơn lớp chiều thấp 37 lần, và mỗi lần cắt tiền đi trung vị 21 lần
// dựa vào bộ đếm ký tự. Chính hôm nay bộ đếm ấy lộ ra hai chỗ hở (trường
// thinking của khối không luồng, và ba lần đếm một đoạn chữ trên Responses
// API), nên nó chưa đủ tin cậy để làm người quyết tiền ở chiều này. Ghi chú
// làm con số NHÌN THẤY được và verify-prod đếm được; khi phép đo đủ dày thì
// mới bàn tới việc ghi lại.
//
// KHÔNG SO VỚI shape.Output + shape.Reasoning, chỉ so với shape.Output. Suy
// luận của Anthropic có gửi chữ nên nó nằm trong số ký tự, còn suy luận của
// Responses API bị ẩn nên không có chữ nào. So với phần hiện là chiều an toàn
// cho cả hai: mẫu số nhỏ hơn thì ngưỡng khó bắn hơn.
const NoteOutputVuotSan = "nhà cung cấp khai token ra vượt xa lượng chữ đã gửi"

// NoteInputVang là ghi chú của dòng chốt có lời khai mà TỔNG token vào bằng 0
// trong khi thân request có chữ. Hằng để đếm được số lần nó bắn, xem vế dùng nó
// trong Reconcile.
const NoteInputVang = "nhà cung cấp không khai token vào, đã ước lượng từ độ dài yêu cầu"

// NoteInputMoDau là ghi chú của luồng đã dịch sang định dạng Claude mà dừng
// trước khung usage cuối: số token vào duy nhất có là số máy chủ tự đếm ở khung
// mở đầu, không phải lời khai. Phần sau của ghi chú nói con số đã dùng: số ấy
// nhân hệ số hiệu chỉnh của model, hoặc số tự đếm của plugin.
const NoteInputMoDau = "luồng dừng trước khung usage cuối; token vào ở khung mở đầu là số máy chủ tự đếm"

// minCharsPerOutputTokenSan là sàn của NoteOutputVuotSan, nghịch đảo viết ra
// mặt để phép so là phép nhân số nguyên chứ không phải phép chia dấu phẩy động.
// 0,05 ký tự một token, tức khai vượt hai mươi lần.
const sanVuotBoi = 20

// Reconcile hợp nhất lời khai của nhà cung cấp với số đo độc lập của chính
// plugin, rồi trả hình dạng token cuối cùng.
//
// Đây là CHỖ DUY NHẤT quyết định số token của một lượt. Bản trước có ba công
// thức nằm ở ba nơi và hai bảng hiển thị đọc hai công thức khác nhau, nên cùng
// một request cho hai con số lệch nhau tới mười tám triệu token trên toàn bộ
// lưu lượng đo được.
//
// Thứ tự: tin lời khai, nhưng kiểm chéo trước khi tin. Không khai, hoặc khai
// không qua được kiểm chéo, thì ước lượng và nói rõ là ước lượng.
func Reconcile(in ReconcileInput) Result {
	realOutput := in.ServedChars > 0 || in.Usage.RealOutput() || in.Delivered
	in.Ratio = in.Ratio.Normalized()
	if !realOutput {
		// Lượt chưa trả gì thì hoàn nguyên; chiều vào nhà cung cấp đã xử lý có dòng
		// chốt riêng tính thẳng từ bản ghi. Chép nó vào cả dòng này là đếm token hai lần.
		in.Host = nil
	}

	if !in.Usage.Any() {
		// Nhà cung cấp im lặng hoàn toàn. Một số cổng trung gian không bao giờ
		// khai số liệu, và với chúng đây là đường duy nhất. Đường tương thích
		// OpenAI của Google cũng vậy với embeddings: đo ngày 2026-10-11, không
		// lượt nào có usage.
		if in.ServedChars <= 0 && !in.Delivered {
			return Result{Source: SourceNone, RealOutput: realOutput}
		}
		sh := estimateShape(in)
		note := "nhà cung cấp không khai số liệu; " + in.noteVao()
		if in.Host != nil {
			sh.setInput(*in.Host)
			sh.Quality = QualityEstimated // chiều ra vẫn là số ước lượng
			note += "; " + NoteHostMissing
		}
		if realOutput {
			sh.SearchUnits = in.Usage.SearchUnits
		}
		return Result{
			Shape:      sh,
			Source:     SourceEstimated,
			Note:       note,
			RealOutput: realOutput,

			InputGuessed: in.Host == nil,
		}
	}

	raw := Raw{
		Input:      in.Usage.Input,
		Output:     in.Usage.Output,
		Reasoning:  in.Usage.Reasoning,
		CacheRead:  in.Usage.CacheRead,
		CacheWrite: in.Usage.CacheWrite,
		Total:      in.Usage.Total,
	}
	// note nói một con số đã bị THAY bằng số ước lượng, và nó hạ nguồn token xuống
	// ước lượng. ghiChu nói mọi điều còn lại đáng ghi mà không thay lời khai bằng
	// số đoán. Hai loại nằm ở hai biến để không phải phân biệt bằng phép so chuỗi.
	note, ghiChu := "", ""

	// Kiểm chéo chiều VÀO. Thước là độ dài thân request, thứ plugin tự đo ở cửa
	// vào và nhà cung cấp không chạm được. Nhóm khai gian đặt hẳn một khung số
	// liệu giả vào thân, nên không kiểm ở đây thì con số giả đi thẳng vào sổ.
	//
	// KHÔNG tha request dùng bộ nhớ đệm nữa. Lý lẽ tha trước đây là "thân chứa
	// cả phần đã đệm mà nhà cung cấp không tính vào token vào", và tiền đề ấy
	// đã sai từ lúc quy ước được sửa: totalIn dưới đây là TỔNG token vào, gồm
	// cả phần đệm, với cả hai quy ước. Thân tương ứng đúng con số đó.
	//
	// Cái giá của phép tha cũ: 2.018 trong 2.274 lượt, tức 89 phần trăm, không
	// được kiểm chéo. Đó đúng là nhóm mà một nhà cung cấp khai láo thấp sẽ lọt
	// qua, vì lượt có đệm là lượt có token vào lớn nhất.
	//
	// Bỏ phép tha KHÔNG làm dòng nào bị coi là khai láo oan: đo trên 2.019 lượt
	// có cờ đệm, tỷ lệ byte trên token cao nhất là 16,2 so với ngưỡng 40.
	totalIn := raw.Input + raw.CacheRead + raw.CacheWrite
	// TỔNG CHIỀU VÀO BẰNG 0 LÀ THIẾU LỜI KHAI, không phải một lời khai. Thân
	// request có chữ thì không thể tiêu 0 token vào, kể cả khi mọi token đều
	// đọc từ đệm: phần đệm cũng nằm trong tổng này. Đó là giới hạn vật lý, không
	// phải một ngưỡng chọn. inputPlausible tin mọi lời khai bằng 0, nên thiếu
	// vế này thì nhà cung cấp chỉ khai token ra làm chiều vào của lượt ấy miễn
	// phí. Đo ngày 2026-09-25: 0 trên 21.250 dòng chốt có tổng vào bằng 0 mà
	// token ra khác 0.
	// SỐ Ở KHUNG MỞ ĐẦU CỦA LUỒNG ĐÃ DỊCH KHÔNG PHẢI LỜI KHAI. Máy chủ đếm thân
	// request bằng tiktoken o200k rồi ghi vào message_start cho mọi luồng trình
	// khách Claude đi qua nhà cung cấp không phải Claude
	// (helps/claude_input_tokens.go). Luồng chạy trọn thì khung cuối khai lại và
	// thay nó; quét toàn bộ log gốc ngày 2026-09-25: 4.263 trên 4.263 luồng như
	// vậy có khung sau khai lại. Chỉ luồng bị cắt trước khung cuối (12 luồng) còn
	// giữ nó, và bản trước chốt nó như lời khai: request 7485eb4c thu 711.505
	// token vào cho 67 ký tự đã gửi. Thứ tự đúng là lời khai trước, không có lời
	// khai thì số tự đếm của plugin.
	//
	// Có hệ số hiệu chỉnh của model thì dùng số máy chủ đếm nhân hệ số, cộng
	// token ảnh vì máy chủ bỏ qua khối ảnh khi đếm. Xem OpeningFactor.
	hasBody := in.RequestChars > 0 || in.RequestBytes > 0
	opening := in.Usage.InputFromOpening && hasBody &&
		OpeningIsServerCount(in.SourceFormat, in.Provider)
	plausible := inputPlausible(in.RequestBytes, totalIn)
	// Khung không có lời khai chiều vào nào dùng được mà bản ghi của máy chủ có:
	// lấy của bản ghi, không ước lượng.
	fromHost := in.Host != nil && (opening || totalIn <= 0 || !plausible)
	guessed := false
	if fromHost {
		if !plausible {
			ghiChu = daKhaiVao(raw)
		}
		raw.Input, raw.CacheRead, raw.CacheWrite, raw.Total = 0, 0, 0, 0
	} else if opening {
		guessed = true
		raw.CacheRead, raw.CacheWrite, raw.Total = 0, 0, 0
		if f := in.OpeningFactor; f.Usable() && in.Usage.OpeningInput > 0 {
			raw.Input = int64(math.Round(float64(in.Usage.OpeningInput)*f.Value)) + in.ImageTokens
			note = fmt.Sprintf("%s; đã nhân hệ số hiệu chỉnh %.3f của model (%d mẫu)",
				NoteInputMoDau, f.Value, f.Samples)
			if in.ImageTokens > 0 {
				note += "; gồm " + strconv.FormatInt(in.ImageTokens, 10) + " token ảnh ước lượng"
			}
		} else {
			raw.Input = estimateInput(in)
			note = NoteInputMoDau + "; đã dùng số tự đếm; " + in.noteVao()
		}
	} else if totalIn <= 0 && hasBody {
		guessed = true
		raw.Input = estimateInput(in)
		raw.Total = 0
		if in.Usage.SearchUnits > 0 {
			note = fmt.Sprintf("nhà cung cấp khai %d search_units, không khai token; %s",
				in.Usage.SearchUnits, in.noteVao())
		} else {
			note = NoteInputVang + "; " + in.noteVao()
		}
	} else if !plausible {
		if est := estimateInput(in); est > totalIn {
			note = "token vào khai không tương xứng độ dài yêu cầu, đã ước lượng lại; " +
				in.noteVao() + "; " + daKhaiVao(raw)
			guessed = true
			raw.Input, raw.CacheRead, raw.CacheWrite = est, 0, 0
			raw.Total = 0
		}
	}

	conv := in.convention()
	// Tổng nhà cung cấp khai phân xử khi quy ước đã chọn nói sai. Xem
	// ArbitrateByTotal: không có vế này thì một credential mang nhãn claude
	// trỏ vào cổng khuôn OpenAI làm lượt ấy miễn phí.
	//
	// Đứng TRƯỚC phép kiểm chéo chiều ra: phép ấy cần biết phần suy luận nằm trong
	// hay ngoài token ra, và nó bỏ tổng đã khai khi thay con số.
	if moi, doi := ArbitrateByTotal(raw, conv); doi {
		conv = moi
		// Vào ghiChu, KHÔNG vào note: trọng tài không thay con số nào, nó chỉ
		// đọc lời khai theo đúng quy ước, nên một dòng có lời khai đầy đủ không
		// được mang nhãn "tôi bịa ra con số này".
		ghiChu = "quy ước đã chọn không khớp tổng đã khai, tổng phân xử là " + string(moi)
	}

	// Kiểm chéo chiều RA. Số ký tự đã phục vụ là số đo độc lập, đếm ngay khi
	// khung đi qua, nên nó bắt được lời khai hụt.
	// KHÔNG đòi raw.Output > 0 nữa. "Khai 0" là khai hụt TỆ NHẤT, không phải
	// ngoại lệ: vế gác cũ cho một nhà cung cấp khai output_tokens: 0 sau khi đã
	// gửi hàng nghìn ký tự đi qua toàn bộ phép kiểm chéo, và chiều ra của lượt
	// ấy miễn phí. Đo trên dữ liệu thật: 20 dòng chốt khai ra 0 trong khi đã
	// phục vụ hơn 500 ký tự, tổng 250.719 ký tự.
	//
	// SÀN là chính MinCharsPerOutputToken. Dưới ngần ấy ký tự thì
	// ServedChars/MinCharsPerOutputToken bằng 0 và không có gì chứng minh được
	// một token nào - đó là hình dạng của luồng đứt ngay sau khung mở đầu, đo
	// được 948 dòng có 1 tới 11 ký tự. Viết sàn ra mặt chứ không dựa vào phép
	// chia nguyên tự cho 0, để người đọc sau thấy ngưỡng là một lựa chọn.
	//
	// SỐ KÝ TỰ GỒM CẢ CHỮ SUY LUẬN, nên phần suy luận khai ngoài token ra phải được
	// cộng vào trước khi so, và trừ lại khỏi số ước lượng. So với riêng token ra thì
	// lượt nghĩ dài đáp ngắn bị coi là khai hụt, và khách trả phần suy luận hai lần.
	outputClaimed := raw.Output > PlaceholderOutput
	separate := int64(0)
	if conv == ConventionSeparateReasoning && raw.CacheRead+raw.CacheWrite <= raw.Input {
		separate = raw.Reasoning
	}
	if in.ServedChars >= MinCharsPerOutputToken &&
		raw.Output+separate < in.ServedChars/MinCharsPerOutputToken {
		outputClaimed = false
		if note != "" {
			note += "; "
		}
		note += "token ra khai thấp hơn nhiều so với lượng chữ đã gửi, đã ước lượng lại; " +
			in.Ratio.Note() + "; nhà cung cấp khai " + strconv.FormatInt(raw.Output, 10) + " token ra"
		if separate > 0 {
			note += " và " + strconv.FormatInt(separate, 10) + " token suy luận"
		}
		raw.Output = max64(0, estimateFromChars(in.ServedChars, in.Ratio.Output)-separate)
		raw.Total = 0
	}
	shape := Classify(raw, conv)

	// THÂN CÓ CỜ ĐỆM MÀ NHÀ CUNG CẤP IM LẶNG.
	//
	// Trình khách gửi cache_control, tức nó xin dùng bộ nhớ đệm, nhưng khung
	// usage không khai một token đệm nào. Phần lớn nhà bán lại không chuyển
	// tiếp thông tin ấy: đo được 821 trong 946 lượt của nhà cung cấp claude có
	// cờ đệm mà chỉ 3 lượt có lời khai.
	//
	// Hệ tính toàn bộ token vào theo giá thường, tức THU GIÁ ĐẦY cho phần thật
	// ra chỉ là đệm đọc, và đệm đọc chỉ khoảng một phần mười giá vào. Đó là
	// chiều thu vượt, và nó được giữ có chủ đích: không có lời khai thì không
	// có cách nào biết bao nhiêu token là đệm, và đoán ra một con số là tệ hơn.
	//
	// Nhưng nó phải NHÌN THẤY được, nếu không thì tiền thu vượt nằm im mãi.
	// LỜI KHAI KHÔNG PHÂN LOẠI ĐƯỢC KHOẢN NÀO THÌ SANG ĐƯỜNG TỰ ĐẾM.
	//
	// Đây là chỗ tiền biến mất mà không để lại dấu. Khi bộ số tự mâu thuẫn,
	// Classify dồn cả tổng vào khoản không phân loại, và khoản ấy KHÔNG tính
	// tiền. Ba đường đếm cùng tồn tại mà lượt ấy vẫn ra không đồng nào, vì hai
	// đường còn lại chỉ được dùng để so sánh. Đo trên bản đang phục vụ: 5 lượt,
	// 574.882 token, thu 0, và ghi nợ cũng 0 nên sổ báo "không thu được: 0".
	//
	// Chỉ nhận đường tự đếm khi lời khai không phân loại được KHOẢN NÀO. Ca
	// tổng khai LỚN HƠN phần phân loại được thì các khoản vẫn có số thật, và
	// vứt chúng đi để lấy một con số ước lượng là đổi số đúng thành số đoán.
	if shape.Quality == QualityInconsistent && shape.Unclassified > 0 &&
		shape.UncachedInput+shape.CacheRead+shape.CacheWrite+shape.Output+shape.Reasoning == 0 {
		if est := estimateShape(in); est.Total > 0 {
			if note != "" {
				note += "; "
			}
			note += "lời khai tự mâu thuẫn nên không phân loại được khoản nào, đã dùng số tự đếm; " +
				in.noteVao() + "; nhà cung cấp khai tổng " + strconv.FormatInt(shape.Unclassified, 10) + " token"
			shape = est
			fromHost = in.Host != nil
			guessed = !fromHost
		}
	}

	if fromHost {
		shape.setInput(*in.Host)
		ghiChu = JoinNote(ghiChu, NoteHostMissing)
	} else if in.Host != nil {
		ghiChu = JoinNote(ghiChu, shape.takeHostInput(*in.Host, outputClaimed))
	}

	if in.HasCacheControl && shape.CacheRead == 0 && shape.CacheWrite == 0 {
		ghiChu = JoinNote(ghiChu, NoteCacheSilent)
	}

	// Số ký tự bằng 0 KHÔNG phải bằng chứng: nó có thể là bộ đếm chưa đọc được
	// định dạng ấy. Chỉ khi đã đếm được chữ thì phép so mới nói được điều gì.
	if in.ServedChars > 0 && shape.Output > in.ServedChars*sanVuotBoi {
		ghiChu = JoinNote(ghiChu, NoteOutputVuotSan)
	}

	source := SourceUpstream
	// Chỉ con số bị thay bằng số ĐOÁN mới hạ nguồn xuống ước lượng. Đệm im lặng,
	// phán quyết của trọng tài và chiều vào lấy theo bản ghi máy chủ đều vẫn là
	// lời khai.
	if note != "" {
		source = SourceEstimated
		// Hai cột PHẢI nói cùng một chuyện. Classify đặt Quality trước và độc
		// lập với việc số liệu có bị thay hay không, nên trước đợt này cả 23
		// dòng "estimated" trên production đều mang chất lượng "complete": cột
		// nguồn bảo "tôi bịa ra con số này", cột chất lượng bảo "hoàn chỉnh,
		// đẳng thức khớp". Người vận hành đọc cột chất lượng sẽ tin nhầm.
		shape.Quality = QualityEstimated
	}
	if realOutput {
		shape.SearchUnits = in.Usage.SearchUnits
	}
	return Result{Shape: shape, Source: source, Note: JoinNote(note, ghiChu), RealOutput: realOutput,
		InputGuessed: guessed}
}

// OpeningIsServerCount nói số token vào ở khung message_start là số máy chủ tự
// đếm: trình khách nói định dạng Claude mà nhà cung cấp đã phục vụ không phải
// Claude. Nhà cung cấp Claude tự gửi khung ấy, và con số ấy là lời khai thật.
//
// Không biết nhà cung cấp thì KHÔNG kết luận gì: không có bằng chứng con số ấy
// là của máy chủ. Trên bản chạy thật, request có khung mà không có nhà cung cấp
// chỉ là combo chưa về được credential, và settle điền credential từ lượt gọi
// đã phục vụ trước khi hỏi hàm này.
func OpeningIsServerCount(sourceFormat, provider string) bool {
	switch normalizeFormat(sourceFormat) {
	case "claude", "anthropic":
	default:
		return false
	}
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "", "claude", "anthropic", "kiro":
		return false
	}
	return true
}

// inputPlausible kiểm tỷ lệ độ dài thân trên số token vào.
//
// Không có thước thì tin: thân rỗng không phải bằng chứng của gian dối. Lời
// khai bằng 0 cũng trả true ở đây, nhưng Reconcile đã tách nó ra trước khi hỏi
// hàm này, xem NoteInputVang.
func inputPlausible(requestBytes, inputTokens int64) bool {
	if requestBytes <= 0 || inputTokens <= 0 {
		return true
	}
	return float64(requestBytes)/float64(inputTokens) <= MaxBytesPerToken
}

func estimateShape(in ReconcileInput) Shape {
	input := estimateInput(in) + in.MeasuredInput
	output := estimateFromChars(in.ServedChars, in.Ratio.Output) + in.MeasuredOutput
	return Shape{
		UncachedInput: input,
		Output:        output,
		Total:         input + output,
		Quality:       QualityUnclassified,
		Convention:    in.convention(),
	}
}

// convention chọn quy ước theo biểu diễn của Usage: khung đã dịch hay số thô.
func (in ReconcileInput) convention() Convention {
	if in.Upstream {
		return ConventionOfUpstream(in.Usage, in.Provider)
	}
	return ConventionOf(in.Usage, in.SourceFormat, in.Provider)
}

// estimateInput ước lượng token vào từ độ dài thân request.
//
// Ưu tiên số ký tự hơn số byte: một chữ tiếng Việt là một ký tự nhưng ba byte,
// nên đếm byte thổi phồng gần gấp ba.
//
// KHÔNG còn trả 0 khi thân dùng bộ nhớ đệm. Lý lẽ cũ là "thân gồm cả phần đã
// đệm, ước lượng từ nó sẽ tính cả phần nhà cung cấp không tính", và nó sai từ
// lúc quy ước được sửa: con số này là ước lượng TỔNG token vào, và tổng ấy là
// thứ nhà cung cấp có tính.
//
// Trả 0 là thu thiếu toàn bộ token vào của một lượt. Chưa dòng nào trên bản
// chạy thật bị vậy, nhưng nó là bẫy chờ đúng lúc một nhà cung cấp im lặng hoàn
// toàn về số liệu, và lượt có đệm là lượt có token vào lớn nhất.
//
// Đặt cả ước lượng vào khoản chưa đệm là chiều an toàn có chủ đích: không có
// lời khai thì không biết bao nhiêu là đệm, nên thu theo giá thường.
func estimateInput(in ReconcileInput) int64 {
	if in.RequestChars > 0 {
		return estimateFromChars(in.RequestChars, in.Ratio.Input) + in.ImageTokens
	}
	return estimateFromChars(in.RequestBytes, in.Ratio.Input) + in.ImageTokens
}

// daKhaiVao ghi lại lời khai chiều vào bị THAY, để dòng chốt tự nói con số nhà
// cung cấp đã khai. Thiếu nó thì lời khai mất hẳn khỏi sổ: ngày 2026-09-30 phải
// mở 12 tệp log gốc 19 MB mới tìm lại được 53.691 token của một lượt đã bị thay
// thành 1.838.932, và mới biết lớp kiểm chéo đã bắn oan cả 12 lần.
func daKhaiVao(r Raw) string {
	return fmt.Sprintf("nhà cung cấp khai %d token vào (đệm đọc %d, đệm ghi %d)",
		r.Input, r.CacheRead, r.CacheWrite)
}

// noteVao là ghi chú của một phép ước lượng có chiều vào: tỷ lệ đã dùng, và
// phần token ảnh nếu có, để dòng chốt tự nói con số của nó gồm những gì.
func (in ReconcileInput) noteVao() string {
	n := in.Ratio.Note()
	if in.ImageTokens > 0 {
		n += "; gồm " + strconv.FormatInt(in.ImageTokens, 10) + " token ảnh ước lượng"
	}
	return n
}

func estimateFromChars(chars int64, charsPerToken float64) int64 {
	if chars <= 0 {
		return 0
	}
	if !usableRatio(charsPerToken) {
		charsPerToken = DefaultOutputCharsPerToken
	}
	n := int64(float64(chars) / charsPerToken)
	if n < 1 {
		return 1
	}
	return n
}
