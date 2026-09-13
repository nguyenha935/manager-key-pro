package money

import "github.com/nguyenha935/manager-key-pro/internal/tokens"

// shapeFor dựng một hình dạng token đơn giản cho các phép kiểm thuần.
func shapeFor(input, output int64) tokens.Shape {
	return tokens.Shape{
		UncachedInput: input,
		Output:        output,
		Total:         input + output,
		Quality:       tokens.QualityComplete,
		Convention:    tokens.ConventionIndependent,
	}
}
