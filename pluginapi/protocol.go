// 宿主与插件约定的 JSON 行协议类型。

package pluginapi

import "encoding/json"

// ProtocolVersion 当前宿主与插件约定的协议版本
const ProtocolVersion = 1

const (
	MethodMatch   = "match"   // 判断是否处理该地址
	MethodList    = "list"    // 列出稳定文件 id
	MethodPrepare = "prepare" // 每次下载前签发即时 URL
	MethodProbe   = "probe"   // 可选：插件自行探测可达性
)

// Hello 插件启动后首先向 stdout 写出的握手消息
type Hello struct {
	Type     string   `json:"type"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Protocol int      `json:"protocol"`
	Match    []string `json:"match,omitempty"`
}

// Request 宿主发给插件的一行 JSON 请求
type Request struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params,omitempty"`
}

// Response 插件回给宿主的一行 JSON 响应
type Response struct {
	ID     int64           `json:"id"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *RPCError       `json:"error,omitempty"`
}

// RPCError 插件方法失败时的错误对象
type RPCError struct {
	Message string `json:"message"`
}

func (e *RPCError) Error() string {
	if e == nil {
		return ""
	}
	return e.Message
}

// CallParams 各方法共用的参数载体
type CallParams struct {
	URL    string         `json:"url"`
	ItemID string         `json:"item_id,omitempty"`
	Config map[string]any `json:"config,omitempty"`
}

// MatchResult match 方法结果
type MatchResult struct {
	Matched bool `json:"matched"`
}

// Item 逻辑文件条目。list 只返回稳定 id，不签发短时下载地址。
type Item struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
	Size int64  `json:"size,omitempty"`
}

// ListResult list 方法结果
type ListResult struct {
	Items  []Item `json:"items"`
	TTLSec int    `json:"ttl_sec,omitempty"`
}

// PrepareResult prepare 方法结果。每次下载前由插件即时生成。
type PrepareResult struct {
	URL       string            `json:"url"`
	Headers   map[string]string `json:"headers,omitempty"`
	ExpiresAt int64             `json:"expires_at,omitempty"` // Unix 秒，0 表示未知
}

// ProbeResult 可选 probe 方法结果
type ProbeResult struct {
	OK bool `json:"ok"`
}
