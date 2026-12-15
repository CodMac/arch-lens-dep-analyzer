// Package output 提供分析结果的 JSONL 序列化导出。
package output

import (
	"bufio"
	"encoding/json"
	"io"
)

// jsonlWriterBufSize 是 JSONL 行缓冲大小。
// json.Encoder 每次 Encode 会产生多次小写入，直接写 *os.File 在数十万关系时
// 放大为海量系统调用；缓冲后按块落盘。
const jsonlWriterBufSize = 1 << 20

// JSONLWriter 逐行写 JSON 对象（每行一个）。
type JSONLWriter struct {
	buf     *bufio.Writer
	encoder *json.Encoder
}

// NewJSONLWriter 创建包装 w 的 JSONL 写入器。
// 调用方必须在结束时调用 Flush（Exporter 的导出方法会自动完成）。
func NewJSONLWriter(w io.Writer) *JSONLWriter {
	buf := bufio.NewWriterSize(w, jsonlWriterBufSize)
	return &JSONLWriter{buf: buf, encoder: json.NewEncoder(buf)}
}

// Write 将 v 编码为一行 JSON 写入。
func (w *JSONLWriter) Write(v interface{}) error { return w.encoder.Encode(v) }

// Flush 把缓冲区内容写入底层 writer。
func (w *JSONLWriter) Flush() error { return w.buf.Flush() }
