// Package pluginapi 提供 DownOnly 插件协议的 Go SDK。
// 插件通过 stdin/stdout 按行收发 JSON，日志必须写到 stderr。
package pluginapi

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Plugin Go 插件需要实现的接口。协议循环由 Serve 处理。
type Plugin interface {
	Hello() Hello
	Match(url string) (bool, error)
	List(url string, config map[string]any) (ListResult, error)
	Prepare(url, itemID string, config map[string]any) (PrepareResult, error)
}

// Prober 可选接口。未实现时宿主对 prepare 结果做 Range 探测。
type Prober interface {
	Probe(url, itemID string, config map[string]any) (bool, error)
}

// Serve 以 stdin/stdout 运行插件协议循环。日志请写到 stderr。
func Serve(p Plugin) error {
	return ServeIO(p, os.Stdin, os.Stdout)
}

// ServeIO 便于测试的协议循环入口
func ServeIO(p Plugin, in io.Reader, out io.Writer) error {
	hello := p.Hello()
	hello.Type = "hello"
	if hello.Protocol == 0 {
		hello.Protocol = ProtocolVersion
	}
	enc := json.NewEncoder(out)
	if err := enc.Encode(hello); err != nil {
		return err
	}

	sc := bufio.NewScanner(in)
	// 列表结果可能较大，放宽单行上限
	sc.Buffer(make([]byte, 64*1024), 32*1024*1024)
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(Response{Error: &RPCError{Message: "invalid request: " + err.Error()}})
			continue
		}
		resp := dispatch(p, req)
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

// dispatch 把一行请求分发给插件方法，并把结果或错误封装为响应
func dispatch(p Plugin, req Request) Response {
	resp := Response{ID: req.ID}
	var params CallParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &RPCError{Message: "invalid params: " + err.Error()}
			return resp
		}
	}
	var (
		result any
		err    error
	)
	switch req.Method {
	case MethodMatch:
		var matched bool
		matched, err = p.Match(params.URL)
		result = MatchResult{Matched: matched}
	case MethodList:
		result, err = p.List(params.URL, params.Config)
	case MethodPrepare:
		result, err = p.Prepare(params.URL, params.ItemID, params.Config)
	case MethodProbe:
		if pr, ok := p.(Prober); ok {
			var probeOK bool
			probeOK, err = pr.Probe(params.URL, params.ItemID, params.Config)
			result = ProbeResult{OK: probeOK}
		} else {
			resp.Error = &RPCError{Message: "probe not implemented"}
			return resp
		}
	default:
		resp.Error = &RPCError{Message: "unknown method: " + req.Method}
		return resp
	}
	if err != nil {
		resp.Error = &RPCError{Message: err.Error()}
		return resp
	}
	raw, mErr := json.Marshal(result)
	if mErr != nil {
		resp.Error = &RPCError{Message: mErr.Error()}
		return resp
	}
	resp.Result = raw
	return resp
}

// Main 插件入口辅助：失败时写 stderr 并以非 0 退出
func Main(p Plugin) {
	if err := Serve(p); err != nil {
		fmt.Fprintf(os.Stderr, "plugin serve: %v\n", err)
		os.Exit(1)
	}
}
