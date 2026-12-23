package request

import (
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"

	"github.com/nguyenha935/manager-key-pro/internal/money"
	"github.com/nguyenha935/manager-key-pro/internal/store"
	"github.com/nguyenha935/manager-key-pro/internal/tokens"
)

// SettingTokenRatio là nơi cất các cặp tỷ lệ đã đo, kèm cỡ mẫu và mốc đo.
const SettingTokenRatio = "token_ratio_state"

// Ngưỡng nhận một bộ tỷ lệ đo được.
//
// minRatioRows là cỡ mẫu tối thiểu. Nó thấp hơn bản trước vì bản đo giờ chia
// theo từng model: một model đông khách có vài trăm lượt, model thưa thì vài
// chục, và một bộ 30 lượt đo bằng trung vị đáng tin hơn một bộ 2.000 lượt trộn
// mọi model đo bằng tổng chia tổng.
//
// ratioSpreadMax là trần độ tản của một bộ, tính bằng phân vị 75 chia phân vị
// 25. Bộ nào tản hơn thế thì số liệu của nó không mô tả một tỷ lệ nào cả và bị
// bỏ. Đo được trên bản chạy thật: qwen3.8-max qua đường openai có trung vị
// 33,3 và phân vị 75 là 133,5, tức tản hơn 38 lần; các bộ lành thì tản 1,02
// tới 1,25 lần.
const (
	minRatioRows    = 30
	ratioSpreadMax  = 1.6
	ratioGlobalRows = 150
)

// LoadRatios nạp bản đo đã lưu vào bộ nhớ.
//
// Lỗi đọc không nổi lên: thiếu bản đo chỉ có nghĩa là dùng mặc định, không có
// nghĩa là hệ hỏng.
func LoadRatios(db *store.DB) {
	if state, ok := readRatioState(db); ok {
		tokens.SetState(state)
	}
}

// readRatioState đọc bản đo đã lưu. Không có hoặc hỏng thì trả false.
func readRatioState(db *store.DB) (tokens.State, bool) {
	var raw string
	if err := db.SQL().QueryRow(
		`SELECT value FROM settings WHERE key = ?`, SettingTokenRatio).Scan(&raw); err != nil {
		return tokens.State{}, false
	}
	var state tokens.State
	if err := json.Unmarshal([]byte(raw), &state); err != nil {
		log.Printf("[mkp] bản đo tỷ lệ token hỏng, dùng mặc định: %v", err)
		return tokens.State{}, false
	}
	return state, true
}

// mẫu một lượt: tỷ lệ ký tự trên token của chính lượt đó.
type ratioSample struct {
	key   string
	ratio float64
	toks  int64
}

// MeasureRatios đo lại tỷ lệ ký tự trên token từ chính dữ liệu của hệ, rồi lưu.
//
// VÌ SAO ĐO ĐƯỢC MÀ KHÔNG VÒNG TRÒN: chỉ lấy các dòng nhà cung cấp CÓ khai số
// liệu (token_source = 'upstream'). Số ký tự là plugin tự đếm, số token là lời
// khai của nhà cung cấp; hai phép đo độc lập nhau, nên tỷ lệ giữa chúng là một
// số đo thật chứ không phải hệ tự soi gương.
//
// BA ĐIỀU BẢN TRƯỚC LÀM SAI, và mỗi điều đều đo được:
//
// Một, nó lọc `has_cache_control = 0` cho chiều vào với lý lẽ "thân của request
// có đệm mang cả phần đã đệm, mà phần ấy không nằm trong token vào chưa đệm".
// Lý lẽ sai ở tiền đề: số ký tự của thân tương ứng TỔNG token vào, tức cả phần
// đệm, nên phải chia cho tổng ấy chứ không phải cho phần chưa đệm. Chính phép
// lọc mới là thứ tạo mẫu thiên lệch: nó để lại 214 lượt cho ra 5,154 ký tự một
// token, trong khi 1.961 lượt chia đúng cho ra 3,005.
//
// Hai, nó dùng tổng chia tổng với lý lẽ "mục tiêu là tổng token ước lượng khớp
// tổng token thật". Nhưng tiền được thu theo TỪNG LƯỢT, nên sai số của từng
// lượt mới là thứ người dùng trả. Tổng chia tổng để một vài lượt có đuôi dài
// kéo cả tỷ lệ: đo trên relaygate cho 4,843 trong khi trung vị là 4,159 và
// nửa số lượt nằm trong khoảng 4,074 tới 4,283.
//
// Ba, nó chỉ chia theo định dạng trình khách. Tỷ lệ phụ thuộc bộ tách từ của
// MODEL: đo được 3,161 cho claude-fable-5-1 và 4,632 cho gpt-5.6-terra, lệch
// nhau 47 phần trăm. Một tỷ lệ chung không phục vụ được cả hai.
//
// VÌ SAO LOẠI DÒNG CHỐT BẰNG QUY ƯỚC CŨ: tổng token vào của một dòng chốt phụ
// thuộc quy ước đã dùng lúc chốt nó. Dòng chốt trước bản sửa quy ước mang hình
// dạng sai, nên đo trên chúng là học lại chính cái sai. Loại bằng cách so
// convention đã ghi với quy ước mà khung đã dịch PHẢI mang
// (tokens.ExpectedConvention: định dạng trình khách trước, nhà cung cấp sau).
//
// KHOÁ KHÔNG ĐỦ MẪU GIỮ SỐ ĐO CỦA LẦN TRƯỚC. Bản đo dựng lại từ đầu mỗi lần
// khởi động, trên chính các dòng chốt đang có, nên xoá lịch sử (người vận hành chốt xoá
// log cũ ngày 2026-09-26) làm lần đo sau chỉ còn vài dòng, và bản trước sẽ ghi
// đè bộ tỷ lệ đo trên hơn hai vạn dòng bằng hằng số mặc định. Không đủ mẫu là
// không có thông tin mới, không phải thông tin rằng số cũ sai. Khoá nào lần này
// đủ mẫu thì số mới thay số cũ như trước; khoá đủ mẫu mà bị loại vì tản thì
// cũng không giữ số cũ.
func MeasureRatios(db *store.DB) (tokens.State, error) {
	prev, ok := readRatioState(db)
	if !ok {
		return measureRatios(db, 0, nil)
	}
	return measureRatios(db, 0, &prev)
}

// MeasureRatiosBefore là MeasureRatios chỉ trên dòng chốt TRƯỚC mốc before
// (mili giây); 0 là mọi dòng. Dùng để đo độ chuẩn của số tự đếm trên dữ liệu nó
// chưa học, xem cmd/estcheck. Không giữ số đo của lần trước: bản đã lưu học cả
// trên dữ liệu sau mốc, và giữ nó là cho phép đo chấm điểm chính nó.
func MeasureRatiosBefore(db *store.DB, before int64) (tokens.State, error) {
	return measureRatios(db, before, nil)
}

func measureRatios(db *store.DB, before int64, prev *tokens.State) (tokens.State, error) {
	// Dòng của công cụ (kind tool) bị loại: chiều vào của nó là câu mô tả ảnh do
	// model chữ viết, không phải thân request.
	rows, err := db.SQL().Query(`
		SELECT COALESCE(s.model, ''), COALESCE(r.source_format, ''),
		       COALESCE(s.provider, ''), COALESCE(s.convention, ''),
		       r.request_chars, s.uncached_input + s.cache_read + s.cache_write,
		       s.served_chars, s.output, s.reasoning,
		       COALESCE(a.attachment_chars, 0)
		  FROM settlements s JOIN requests r ON r.request_id = s.request_id
		  LEFT JOIN request_attachments a ON a.request_id = r.request_id
		 WHERE s.token_source = 'upstream' AND s.kind NOT IN ('released', 'tool')
		   AND (? = 0 OR s.settled_at < ?)`, before, before)
	if err != nil {
		return tokens.State{}, fmt.Errorf("đọc dữ liệu đo tỷ lệ: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var vao, ra []ratioSample
	for rows.Next() {
		var (
			model, format, provider, convention             string
			reqChars, inTok, servedChars, output, reasoning int64
			attachment                                      int64
		)
		if errScan := rows.Scan(&model, &format, &provider, &convention,
			&reqChars, &inTok, &servedChars, &output, &reasoning,
			&attachment); errScan != nil {
			continue
		}
		outTok := output + reasoning
		// Dòng chốt bằng quy ước không còn hiệu lực thì không nói được gì về
		// tỷ lệ: hình dạng token của nó đã sai từ lúc ghi.
		if want := tokens.ExpectedConvention(format, provider); want != tokens.ConventionUnknown &&
			convention != "" && convention != string(want) {
			continue
		}
		// MẪU BẤT KHẢ THI KHÔNG ĐƯỢC VÀO BẢN ĐO.
		//
		// Một token không thể ngắn hơn một ký tự theo bất kỳ bộ mã hoá nào đang
		// dùng, nên tỷ lệ dưới sàn là mẫu KHÔNG ĐO ĐƯỢC chứ không phải một
		// ngôn ngữ lạ. Khoảng tin được trước đây chỉ áp lúc đọc, trong
		// Ratios.Normalized, nên mẫu ấy vẫn đi vào bản đo và chỉ bị thay ở đầu
		// ra: phép tính không sai, nhưng bản đo mang số rác và màn hình hiện nó.
		//
		// BA NGUỒN SINH RA MẪU DƯỚI SÀN, đo trên toàn bộ log gốc: trong 1.679
		// phản hồi khai từ 200 token ra trở lên, 183 mẫu nằm dưới sàn, và
		//
		//	104 là SUY LUẬN ẨN: nhà cung cấp tính tiền token suy luận nhưng
		//	    không gửi chữ của nó. Đây là nguyên nhân VĨNH VIỄN, không sửa
		//	    được ở đâu cả, vì chữ ấy không tồn tại để mà đếm;
		//	 64 là khung đơn, gồm khối thinking không luồng mà bộ đếm từng bỏ
		//	    (đã sửa ở content.go) và lời khai vượt của cổng trung gian;
		//	 15 là nhà cung cấp khai VƯỢT hẳn: một lượt khai 99.164 token ra
		//	    cho 103 ký tự chữ thật, tức vượt 963 lần.
		//
		// Không nguồn nào trong ba nguồn ấy nói được gì về tỷ lệ ký tự trên
		// token, nên phép đo phải bỏ chúng. Cụ thể trước đợt này: cặp
		// gpt-6-astra và openai-response học ra 0,29 ký tự một token chiều ra;
		// lọc xong trung vị của chính bộ ấy là 2,39, và trung vị toàn hệ chiều
		// ra đi từ 2,042 lên 2,429 sau khi bỏ 1.378 mẫu không đo được.
		key := model + "|" + format
		// THÂN CÓ ĐÍNH KÈM không vào mẫu chiều vào: số ký tự đã trừ phần ảnh,
		// còn token nhà cung cấp khai thì gồm cả token ảnh, nên tỷ lệ của nó là
		// tỷ lệ của chữ trộn với công thức ảnh. Đo trên log gốc trước bản trừ
		// đính kèm: thân có ảnh đọc ra 2,028 ký tự một token, thân không ảnh
		// 2,660.
		if reqChars > 0 && inTok > 0 && attachment == 0 {
			if r := float64(reqChars) / float64(inTok); tokens.RatioUsable(r) {
				vao = append(vao, ratioSample{key: key, ratio: r, toks: inTok})
			}
		}
		// LƯỢT CÓ SUY LUẬN không vào mẫu chiều ra: suy luận ẩn được tính tiền
		// mà không có chữ, nên tỷ lệ của nó đo lượng suy luận của model chứ
		// không đo bộ tách từ. Đo ngày 2026-09-25, trung vị gộp so với trung vị
		// chỉ lượt không suy luận: openai-response 1,599 so với 2,87 (759 trên
		// 843 lượt có suy luận), openai 2,333 so với 2,622, claude 2,574 so với
		// 2,636. Phần suy luận ẩn không ước lượng được từ chữ theo bất kỳ tỷ lệ
		// nào, và đường ước lượng nói rõ nó chỉ đếm chữ đã thấy.
		if servedChars > 0 && outTok > 0 && reasoning == 0 {
			if r := float64(servedChars) / float64(outTok); tokens.RatioUsable(r) {
				ra = append(ra, ratioSample{key: key, ratio: r, toks: outTok})
			}
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return tokens.State{}, fmt.Errorf("duyệt dữ liệu đo tỷ lệ: %w", errRows)
	}

	state := tokens.State{
		Global:         tokens.DefaultRatios(),
		ByFormat:       map[string]tokens.Ratios{},
		ByModel:        map[string]tokens.Ratios{},
		Samples:        map[string]int64{},
		OpeningFactors: map[string]tokens.OpeningFactor{},
		At:             store.Now(),
	}
	kept := 0

	// Bản chung: mọi lượt gộp lại, làm lưới đỡ cho model chưa đủ mẫu.
	if r, n, ok := medianOf(vao, ratioGlobalRows, false); ok {
		state.Global.Input = r
		state.Samples["vào"] = n
	} else if prev != nil && prev.Samples["vào"] > 0 {
		state.Global.Input, state.Samples["vào"] = prev.Global.Input, prev.Samples["vào"]
		kept++
	}
	if r, n, ok := medianOf(ra, ratioGlobalRows, false); ok {
		state.Global.Output = r
		state.Samples["ra"] = n
	} else if prev != nil && prev.Samples["ra"] > 0 {
		state.Global.Output, state.Samples["ra"] = prev.Global.Output, prev.Samples["ra"]
		kept++
	}
	if state.Samples["vào"] > 0 || state.Samples["ra"] > 0 {
		state.Global.Source = "trung vị toàn hệ"
		if state.Samples["vào"] > 0 {
			state.Global.InputSource = state.Global.Source
		}
		if state.Samples["ra"] > 0 {
			state.Global.OutputSource = state.Global.Source
		}
	}

	// Bản theo ĐỊNH DẠNG, tức bậc giữa của thang lùi.
	//
	// BẬC NÀY CHƯA TỪNG ĐƯỢC ĐIỀN. tokens.RatioFor lùi theo ba bậc từ ngày nó
	// được viết: cặp model và định dạng, rồi định dạng, rồi bản chung. Nhưng
	// không dòng nào ở đây ghi vào state.ByFormat, nên bậc giữa là mã chết, và
	// một model chưa đủ ba mươi mẫu rơi thẳng xuống bản chung trộn mọi bộ tách
	// từ. Đo trên dữ liệu thật: một cặp phải dùng bản chung thì lệch từ -17%
	// tới +76%, còn bậc theo định dạng lệch tuyệt đối trung vị 8,9% so với
	// 10,1% của bản chung.
	//
	// TẮT trần độ tản, cùng lý do bản chung tắt nó: một định dạng trộn nhiều
	// model có bộ tách từ khác nhau nên tất yếu tản, và từ chối nó chỉ làm hệ
	// rơi xuống một bậc còn xa hơn.
	//
	// KHÔNG làm bậc theo HỌ MODEL, dù nghe hợp lý hơn. Số đo bác nó: cùng họ
	// gpt cùng định dạng claude mà gpt-5.6-sol có tỷ lệ 1,889 còn gpt-5.6-terra
	// có 2,819, lệch một phẩy năm lần, nên một bậc theo họ sẽ nói sai 69% cho
	// model thứ nhất. Tên họ nói về bảng giá, không nói về bộ tách từ.
	inByFormat, outByFormat := groupByFormat(vao), groupByFormat(ra)
	for format := range unionKeys(inByFormat, outByFormat) {
		if format == "" {
			continue
		}
		nguon := "trung vị của định dạng " + format
		r := tokens.Ratios{Source: nguon}
		var n int64
		if v, cnt, ok := medianOf(inByFormat[format], minRatioRows, false); ok {
			r.Input, n = v, cnt
			r.InputSource = nguon
		}
		if v, cnt, ok := medianOf(outByFormat[format], minRatioRows, false); ok {
			r.Output = v
			r.OutputSource = nguon
			if cnt > n {
				n = cnt
			}
		}
		if r.Input == 0 && r.Output == 0 {
			continue
		}
		if r.Input == 0 {
			r.Input, r.InputSource = state.Global.Input, state.Global.Source
		}
		if r.Output == 0 {
			r.Output, r.OutputSource = state.Global.Output, state.Global.Source
		}
		state.ByFormat[format] = r
		state.Samples["định dạng "+format] = n
	}
	if prev != nil {
		kept += keepEarlier(state.ByFormat, prev.ByFormat, func(format string) bool {
			return len(inByFormat[format]) >= minRatioRows || len(outByFormat[format]) >= minRatioRows
		}, func(format string) {
			state.Samples["định dạng "+format] = prev.Samples["định dạng "+format]
		})
	}

	// Bản theo từng cặp model và định dạng.
	inByKey, outByKey := groupBy(vao), groupBy(ra)
	for key := range unionKeys(inByKey, outByKey) {
		nguon := "trung vị của " + key
		r := tokens.Ratios{Source: nguon}
		var n int64
		if v, cnt, ok := medianOf(inByKey[key], minRatioRows, true); ok {
			r.Input, n = v, cnt
			r.InputSource = nguon
		}
		// TRẦN ĐỘ TẢN CHỈ ÁP CHO CHIỀU VÀO.
		//
		// Đo độ tản thật (phân vị 75 chia phân vị 25) trên dữ liệu của hệ:
		// chiều vào 1,04 tới 1,63, chiều ra 1,00 tới 10,02. Chiều ra tản là
		// tất yếu - một câu trả lời có thể là mã nguồn, JSON hay văn xuôi - và
		// một TRUNG VỊ trên từ ba mươi mẫu đã bền với chuyện đó. Áp trần 1,6
		// cho chiều ra chỉ làm SÁU cặp mất số đo của chính mình và phải dùng
		// 1,857 của bản chung, sai tới 53% (cặp gemini|openai: 1,857 so với
		// trung vị thật 1,211 trên 300 mẫu).
		//
		// Trần vẫn cần cho chiều vào: nó sinh ra cho một ca chiều vào thật
		// (qwen trung vị 33,3, phân vị 75 là 133,5), và khoảng tin được [1; 40]
		// của Normalized không bắt được ca ấy.
		if v, cnt, ok := medianOf(outByKey[key], minRatioRows, false); ok {
			r.Output = v
			r.OutputSource = nguon
			if cnt > n {
				n = cnt
			}
		}
		if r.Input == 0 && r.Output == 0 {
			continue
		}
		// Ô còn trống LÙI ĐỦ BA BẬC: cặp, rồi định dạng, rồi bản chung.
		//
		// Bản trước nhảy thẳng từ bậc một xuống bản chung, bỏ qua bậc giữa mà
		// chính bình luận của hàm này tuyên bố có. Khi đó có bản riêng của cặp
		// lại TỆ HƠN không có: không có thì RatioFor tự lùi xuống định dạng.
		dinhDang := key
		if i := strings.LastIndex(key, "|"); i >= 0 {
			dinhDang = key[i+1:]
		}
		nen := state.ByFormat[dinhDang]
		if r.Input == 0 {
			if nen.Input > 0 {
				r.Input, r.InputSource = nen.Input, nen.InputSource
			} else {
				r.Input, r.InputSource = state.Global.Input, state.Global.Source
			}
		}
		if r.Output == 0 {
			if nen.Output > 0 {
				r.Output, r.OutputSource = nen.Output, nen.OutputSource
			} else {
				r.Output, r.OutputSource = state.Global.Output, state.Global.Source
			}
		}
		state.ByModel[key] = r
		state.Samples[key] = n
	}
	if prev != nil {
		kept += keepEarlier(state.ByModel, prev.ByModel, func(key string) bool {
			return len(inByKey[key]) >= minRatioRows || len(outByKey[key]) >= minRatioRows
		}, func(key string) { state.Samples[key] = prev.Samples[key] })
	}

	// Hệ số hiệu chỉnh số máy chủ tự đếm ở khung mở đầu, theo từng model.
	heSo, errFactor := measureOpeningFactors(db, before)
	if errFactor != nil {
		return tokens.State{}, errFactor
	}
	byModel := groupBy(heSo)
	for model, list := range byModel {
		if v, n, ok := medianOf(list, minRatioRows, true); ok {
			state.OpeningFactors[model] = tokens.OpeningFactor{Value: v, Samples: n}
		}
	}
	if prev != nil {
		kept += keepEarlier(state.OpeningFactors, prev.OpeningFactors, func(model string) bool {
			return len(byModel[model]) >= minRatioRows
		}, func(string) {})
	}
	if kept > 0 {
		log.Printf("[mkp] bản đo tỷ lệ: giữ %d khoá của lần đo trước vì lần này không đủ mẫu", kept)
	}

	if errSave := saveRatioState(db, state); errSave != nil {
		return state, errSave
	}
	tokens.SetState(state)
	return state, nil
}

// measureOpeningFactors đọc mẫu của hệ số hiệu chỉnh: lời khai chiều vào cuối
// chia số máy chủ tự đếm ở khung mở đầu, trên luồng đã dịch chạy trọn.
//
// Bỏ thân có đính kèm: máy chủ bỏ qua khối ảnh khi đếm còn lời khai gồm cả
// token ảnh, nên tỷ số của chúng là tỷ số của chữ trộn với công thức ảnh. Chỉ
// lấy dòng chốt của chính luồng (attempt_key served) có lời khai; luồng bị cắt
// mang nguồn ước lượng nên tự rơi ra.
func measureOpeningFactors(db *store.DB, before int64) ([]ratioSample, error) {
	rows, err := db.SQL().Query(`
		SELECT COALESCE(s.model, ''), o.opening_input,
		       s.uncached_input + s.cache_read + s.cache_write
		  FROM settlements s JOIN request_opening_counts o ON o.request_id = s.request_id
		 WHERE s.token_source = 'upstream' AND s.kind <> 'released' AND s.attempt_key = ?
		   AND NOT EXISTS (SELECT 1 FROM request_attachments a WHERE a.request_id = s.request_id)
		   AND (? = 0 OR s.settled_at < ?)`, money.AttemptKeyServed, before, before)
	if err != nil {
		return nil, fmt.Errorf("đọc dữ liệu đo hệ số khung mở đầu: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []ratioSample
	for rows.Next() {
		var model string
		var opening, declared int64
		if rows.Scan(&model, &opening, &declared) != nil || model == "" || opening <= 0 || declared <= 0 {
			continue
		}
		if r := float64(declared) / float64(opening); tokens.FactorPlausible(r) {
			out = append(out, ratioSample{key: model, ratio: r, toks: declared})
		}
	}
	if errRows := rows.Err(); errRows != nil {
		return nil, fmt.Errorf("duyệt dữ liệu đo hệ số khung mở đầu: %w", errRows)
	}
	return out, nil
}

// keepEarlier chép sang bản đo mới các khoá của bản trước mà lần đo này không
// có và không đủ mẫu để nói lại, rồi trả số khoá đã chép. Xem MeasureRatios.
func keepEarlier[V any](dst, prev map[string]V, enough func(key string) bool, onKeep func(key string)) int {
	n := 0
	for k, v := range prev {
		if _, ok := dst[k]; ok || enough(k) {
			continue
		}
		dst[k] = v
		onKeep(k)
		n++
	}
	return n
}

// groupByFormat gom mẫu theo ĐỊNH DẠNG, cắt lấy nửa sau của khoá "model|định
// dạng". Khoá của bậc giữa là định dạng một mình, nên phép gom phải khác phép
// gom của bậc một.
func groupByFormat(list []ratioSample) map[string][]ratioSample {
	out := map[string][]ratioSample{}
	for _, s := range list {
		i := strings.LastIndex(s.key, "|")
		if i < 0 {
			continue
		}
		format := s.key[i+1:]
		out[format] = append(out[format], s)
	}
	return out
}

// medianOf trả trung vị của một bộ mẫu, và chỉ nhận bộ đủ lớn.
//
// capSpread bật thì bộ còn phải đủ GỌN: phân vị 75 chia phân vị 25 không quá
// trần. Bật nó cho bản theo model, nơi ta kỳ vọng một tỷ lệ duy nhất và một bộ
// tản là dấu hiệu dữ liệu rác. TẮT nó cho bản chung, vì bản chung trộn nhiều
// model có bộ tách từ khác nhau nên tất yếu tản: từ chối nó chỉ làm hệ rơi về
// hằng số dựng trong mã, mà hằng số ấy còn xa sự thật hơn. Đo được: trung vị
// chiều ra toàn hệ là 1,95 trong khi hằng số mặc định là 2,80, lệch 43 phần
// trăm.
func medianOf(list []ratioSample, minRows int, capSpread bool) (float64, int64, bool) {
	if len(list) < minRows {
		return 0, 0, false
	}
	vals := make([]float64, 0, len(list))
	for _, s := range list {
		vals = append(vals, s.ratio)
	}
	sort.Float64s(vals)
	n := len(vals)
	if capSpread {
		p25, p75 := vals[n/4], vals[(3*n)/4]
		if p25 <= 0 || p75/p25 > ratioSpreadMax {
			return 0, 0, false
		}
	}
	median := vals[n/2]
	if n%2 == 0 {
		median = (vals[n/2-1] + vals[n/2]) / 2
	}
	if median <= 0 {
		return 0, 0, false
	}
	return median, int64(n), true
}

func groupBy(list []ratioSample) map[string][]ratioSample {
	out := map[string][]ratioSample{}
	for _, s := range list {
		out[s.key] = append(out[s.key], s)
	}
	return out
}

func unionKeys(a, b map[string][]ratioSample) map[string]struct{} {
	out := make(map[string]struct{}, len(a)+len(b))
	for k := range a {
		out[k] = struct{}{}
	}
	for k := range b {
		out[k] = struct{}{}
	}
	return out
}

func saveRatioState(db *store.DB, state tokens.State) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return fmt.Errorf("mã hoá bản đo tỷ lệ: %w", err)
	}
	if _, errExec := db.SQL().Exec(`
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		SettingTokenRatio, string(raw)); errExec != nil {
		return fmt.Errorf("lưu bản đo tỷ lệ: %w", errExec)
	}
	return nil
}
