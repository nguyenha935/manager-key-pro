package plugin

// Handlers là mặt tiếp xúc mà phần lõi phải cung cấp. Cổng cgo không biết gì
// về nghiệp vụ; nó chỉ giải mã tên phương thức rồi chuyển tiếp.
type Handlers interface {
	Register(payload []byte) ([]byte, error)
	Reconfigure(payload []byte) ([]byte, error)
	Authenticate(payload []byte) ([]byte, error)
	InterceptBefore(payload []byte) ([]byte, error)
	InterceptAfter(payload []byte) ([]byte, error)
	StreamChunk(payload []byte) ([]byte, error)
	ResponseAfter(payload []byte) ([]byte, error)
	Complete(payload []byte) ([]byte, error)
	Usage(payload []byte) ([]byte, error)
	SchedulerPick(payload []byte) ([]byte, error)
	ModelRegister() ([]byte, error)
	ModelRoute(payload []byte) ([]byte, error)
	ExecutorExecute(payload []byte) ([]byte, error)
	ExecutorExecuteStream(payload []byte) ([]byte, error)
	ExecutorCountTokens() ([]byte, error)
	ManagementRegister() ([]byte, error)
	ManagementHandle(payload []byte) ([]byte, error)
	Quiesce() ([]byte, error)
	Shutdown() error
}

var handlers Handlers

// SetHandlers được phần lõi gọi một lần lúc khởi động.
func SetHandlers(h Handlers) { handlers = h }
