package profile

import (
	"os"
	"sync/atomic"
)

var (
	readCalls int64
	readBytes int64
)

// ReadFile 包装 os.ReadFile，累计读取次数与字节数（用于计算 IO 放大）。
func ReadFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		atomic.AddInt64(&readCalls, 1)
		atomic.AddInt64(&readBytes, int64(len(b)))
	}
	return b, err
}

// ResetIO 清零 IO 计数（每次运行开始时调用）。
func ResetIO() {
	atomic.StoreInt64(&readCalls, 0)
	atomic.StoreInt64(&readBytes, 0)
}

// ReadStats 返回累计的读取次数与字节数。
func ReadStats() (calls, bytes int64) {
	return atomic.LoadInt64(&readCalls), atomic.LoadInt64(&readBytes)
}
