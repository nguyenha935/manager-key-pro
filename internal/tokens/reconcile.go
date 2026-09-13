package tokens

// Ba hằng số dưới đây là toàn bộ phần "đoán" của hệ thống. Chúng nằm cùng một
// chỗ để đổi được mà không phải đi tìm.
const (
	// CharsPerToken là tỷ lệ quy đổi khi phải tự ước lượng. Một hằng cho mọi
	// model, không phải tỷ lệ học theo từng model: một tỷ lệ học được sẽ trôi
	// theo dữ liệu và làm hai lần chạy cùng một bộ số cho hai kết quả.
	CharsPerToken = 4.0

	// MaxBytesPerToken là ngưỡng nghi ngờ cho lời khai token VÀO, tính trên độ
	// dài thân request. Chọn từ số đo chứ không từ cảm tính: nhóm khai thật nằm
	// trong khoảng 0,33 tới 5,31 byte một token; nhóm khai gian nằm từ 87 tới
	// 25.315. Khoảng trống giữa hai nhóm rất rộng, và 40 nằm giữa.
	MaxBytesPerToken = 40.0

	// MinCharsPerOutputToken: khai ra ít hơn số ký tự chia cho ngần này thì coi
	// là khai thiếu. Ba là sàn vật lý cho một token tiếng Việt, nên mười hai là
	// khoảng bốn lần sàn — đủ rộng để không bắt nhầm, đủ chặt để bắt được lời
	// khai chỉ bằng một phần trăm thực tế.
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
}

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
	realOutput := in.ServedChars > 0 || in.Usage.RealOutput()

	if !in.Usage.Any() {
		// Nhà cung cấp im lặng hoàn toàn. Một số cổng trung gian không bao giờ
		// khai số liệu, và với chúng đây là đường duy nhất.
		if in.ServedChars <= 0 {
			return Result{Source: SourceNone, RealOutput: realOutput}
		}
		return Result{
			Shape:      estimateShape(in),
			Source:     SourceEstimated,
			Note:       "nhà cung cấp không khai số liệu",
			RealOutput: realOutput,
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
	note := ""

	// Kiểm chéo chiều VÀO. Thước là độ dài thân request, thứ plugin tự đo ở cửa
	// vào và nhà cung cấp không chạm được. Nhóm khai gian đặt hẳn một khung số
	// liệu giả vào thân, nên không kiểm ở đây thì con số giả đi thẳng vào sổ.
	//
	// Tha khi thân dùng bộ nhớ đệm nhắc: lúc đó thân chứa cả phần đã đệm mà nhà
	// cung cấp không tính vào token vào, nên tỷ lệ byte trên token vô nghĩa.
	// Chính chỗ này từng làm cột token vào hiện 0 cho hàng trăm request thật.
	totalIn := raw.Input + raw.CacheRead + raw.CacheWrite
	if !in.HasCacheControl && !inputPlausible(in.RequestBytes, totalIn) {
		if est := estimateInput(in); est > totalIn {
			raw.Input, raw.CacheRead, raw.CacheWrite = est, 0, 0
			raw.Total = 0
			note = "token vào khai không tương xứng độ dài yêu cầu, đã ước lượng lại"
		}
	}

	// Kiểm chéo chiều RA. Số ký tự đã phục vụ là số đo độc lập, đếm ngay khi
	// khung đi qua, nên nó bắt được lời khai hụt.
	if in.ServedChars > 0 && raw.Output > 0 &&
		raw.Output < in.ServedChars/MinCharsPerOutputToken {
		raw.Output = estimateFromChars(in.ServedChars)
		raw.Total = 0
		if note != "" {
			note += "; "
		}
		note += "token ra khai thấp hơn nhiều so với lượng chữ đã gửi, đã ước lượng lại"
	}

	shape := Classify(raw, ConventionOf(in.Usage, in.SourceFormat))
	source := SourceUpstream
	if note != "" {
		source = SourceEstimated
	}
	return Result{Shape: shape, Source: source, Note: note, RealOutput: realOutput}
}

// inputPlausible kiểm tỷ lệ độ dài thân trên số token vào.
//
// Không có thước thì tin: thân rỗng hoặc lời khai bằng 0 đều không phải bằng
// chứng của gian dối.
func inputPlausible(requestBytes, inputTokens int64) bool {
	if requestBytes <= 0 || inputTokens <= 0 {
		return true
	}
	return float64(requestBytes)/float64(inputTokens) <= MaxBytesPerToken
}

func estimateShape(in ReconcileInput) Shape {
	input := estimateInput(in)
	output := estimateFromChars(in.ServedChars)
	return Shape{
		UncachedInput: input,
		Output:        output,
		Total:         input + output,
		Quality:       QualityUnclassified,
		Convention:    ConventionOf(in.Usage, in.SourceFormat),
	}
}

// estimateInput ước lượng token vào từ độ dài thân request.
//
// Ưu tiên số ký tự hơn số byte: một chữ tiếng Việt là một ký tự nhưng ba byte,
// nên đếm byte thổi phồng gần gấp ba.
//
// Trả 0 khi thân dùng bộ nhớ đệm nhắc: khi đó thân gồm cả phần đã đệm, ước
// lượng từ nó sẽ tính cả phần mà nhà cung cấp không tính, tức thu vượt.
func estimateInput(in ReconcileInput) int64 {
	if in.HasCacheControl {
		return 0
	}
	if in.RequestChars > 0 {
		return estimateFromChars(in.RequestChars)
	}
	return estimateFromChars(in.RequestBytes)
}

func estimateFromChars(chars int64) int64 {
	if chars <= 0 {
		return 0
	}
	n := int64(float64(chars) / CharsPerToken)
	if n < 1 {
		return 1
	}
	return n
}
