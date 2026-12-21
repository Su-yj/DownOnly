// 插件子进程：启动后先读 hello，之后按行收发 JSON 请求。日志只从 stderr 转发。

package pluginhost

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"downonly/pluginapi"
)

const (
	helloTimeout = 5 * time.Second // 启动后等待 hello 的上限
	callTimeout  = 60 * time.Second
	listTimeout  = 5 * time.Minute // 仓库列表可能很大，单独放宽
)

// pluginProc 一个正在运行的插件进程。path 是投放路径，staged 是实际执行副本。
type pluginProc struct {
	path    string
	staged  string
	modTime time.Time
	size    int64

	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	hello  pluginapi.Hello

	mu     sync.Mutex
	nextID atomic.Int64
	dead   atomic.Bool
	logf   func(string)
}

// startPlugin 拉起插件进程并完成 hello 握手。协议版本不匹配则立即杀掉。
func startPlugin(path string, modTime time.Time, size int64, logf func(string)) (*pluginProc, error) {
	cmd := exec.Command(path)
	cmd.Env = os.Environ()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		stdin.Close()
		return nil, err
	}
	p := &pluginProc{
		path: path, modTime: modTime, size: size,
		cmd: cmd, stdin: stdin, stdout: bufio.NewReaderSize(stdout, 64*1024),
		logf: logf,
	}
	go p.drainStderr(stderr)
	hello, err := p.readHello()
	if err != nil {
		p.kill()
		return nil, err
	}
	if hello.Name == "" {
		p.kill()
		return nil, fmt.Errorf("plugin hello missing name")
	}
	if hello.Protocol != 0 && hello.Protocol != pluginapi.ProtocolVersion {
		p.kill()
		return nil, fmt.Errorf("plugin %s protocol %d unsupported", hello.Name, hello.Protocol)
	}
	p.hello = hello
	go p.waitExit()
	return p, nil
}

// label 日志用名称：hello 成功前退回文件名
func (p *pluginProc) label() string {
	if p.hello.Name != "" {
		return p.hello.Name
	}
	return filepath.Base(p.path)
}

// drainStderr 把插件 stderr 逐行转到宿主日志，避免管道堵死
func (p *pluginProc) drainStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if p.logf != nil {
			p.logf("plugin " + p.label() + ": " + sc.Text())
		}
	}
}

// waitExit 等待进程退出并标记死亡，供 Scan 发现崩溃后重启
func (p *pluginProc) waitExit() {
	_ = p.cmd.Wait()
	p.dead.Store(true)
}

// readHello 读取插件启动后的第一行握手，超时则失败
func (p *pluginProc) readHello() (pluginapi.Hello, error) {
	type result struct {
		h   pluginapi.Hello
		err error
	}
	ch := make(chan result, 1)
	go func() {
		line, err := p.stdout.ReadBytes('\n')
		if err != nil {
			ch <- result{err: err}
			return
		}
		var h pluginapi.Hello
		if err := json.Unmarshal(line, &h); err != nil {
			ch <- result{err: fmt.Errorf("invalid hello: %w", err)}
			return
		}
		if h.Type != "hello" {
			ch <- result{err: fmt.Errorf("expected hello, got %q", h.Type)}
			return
		}
		ch <- result{h: h}
	}()
	select {
	case r := <-ch:
		return r.h, r.err
	case <-time.After(helloTimeout):
		return pluginapi.Hello{}, fmt.Errorf("plugin hello timeout: %s", p.path)
	}
}

// alive 进程仍在运行且未被主动杀掉
func (p *pluginProc) alive() bool {
	return p != nil && !p.dead.Load()
}

// kill 结束插件进程，并延迟删除 .run 中的执行副本
func (p *pluginProc) kill() {
	p.dead.Store(true)
	if p.stdin != nil {
		_ = p.stdin.Close()
	}
	if p.cmd != nil && p.cmd.Process != nil {
		_ = p.cmd.Process.Kill()
	}
	if p.staged != "" && p.staged != p.path {
		go func(staged string) {
			time.Sleep(200 * time.Millisecond)
			_ = os.Remove(staged)
		}(p.staged)
	}
}

// call 串行发送一行请求并读取一行响应。超时或 IO 失败会把进程标为死亡。
func (p *pluginProc) call(method string, params pluginapi.CallParams, dest any) error {
	if !p.alive() {
		return fmt.Errorf("plugin %s not running", p.label())
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.alive() {
		return fmt.Errorf("plugin %s not running", p.label())
	}
	id := p.nextID.Add(1)
	rawParams, err := json.Marshal(params)
	if err != nil {
		return err
	}
	req := pluginapi.Request{ID: id, Method: method, Params: rawParams}
	line, err := json.Marshal(req)
	if err != nil {
		return err
	}
	line = append(line, '\n')

	done := make(chan error, 1)
	go func() {
		if _, err := p.stdin.Write(line); err != nil {
			done <- err
			return
		}
		respLine, err := p.stdout.ReadBytes('\n')
		if err != nil {
			done <- err
			return
		}
		var resp pluginapi.Response
		if err := json.Unmarshal(respLine, &resp); err != nil {
			done <- err
			return
		}
		if resp.Error != nil {
			done <- resp.Error
			return
		}
		if dest != nil && len(resp.Result) > 0 {
			done <- json.Unmarshal(resp.Result, dest)
			return
		}
		done <- nil
	}()
	select {
	case err := <-done:
		if err != nil {
			var rpcErr *pluginapi.RPCError
			if !errors.As(err, &rpcErr) {
				p.dead.Store(true)
			}
		}
		return err
	case <-time.After(timeoutFor(method)):
		p.kill()
		return fmt.Errorf("plugin %s %s timeout", p.label(), method)
	}
}

// timeoutFor 按方法选择调用超时
func timeoutFor(method string) time.Duration {
	if method == pluginapi.MethodList {
		return listTimeout
	}
	return callTimeout
}

// Match 询问插件是否处理该地址
func (p *pluginProc) Match(url string) (bool, error) {
	var r pluginapi.MatchResult
	if err := p.call(pluginapi.MethodMatch, pluginapi.CallParams{URL: url}, &r); err != nil {
		return false, err
	}
	return r.Matched, nil
}

// List 让插件列出稳定文件 id，不在这一步签发短时下载地址
func (p *pluginProc) List(url string, cfg map[string]any) (pluginapi.ListResult, error) {
	var r pluginapi.ListResult
	err := p.call(pluginapi.MethodList, pluginapi.CallParams{URL: url, Config: cfg}, &r)
	return r, err
}

// Prepare 在每次下载前向插件申请即时 URL 与请求头
func (p *pluginProc) Prepare(url, itemID string, cfg map[string]any) (pluginapi.PrepareResult, error) {
	var r pluginapi.PrepareResult
	err := p.call(pluginapi.MethodPrepare, pluginapi.CallParams{URL: url, ItemID: itemID, Config: cfg}, &r)
	return r, err
}

// Probe 调用可选探测。implemented=false 表示插件未实现，宿主应自行 Range 探测。
func (p *pluginProc) Probe(url, itemID string, cfg map[string]any) (ok bool, implemented bool, err error) {
	var r pluginapi.ProbeResult
	err = p.call(pluginapi.MethodProbe, pluginapi.CallParams{URL: url, ItemID: itemID, Config: cfg}, &r)
	if err != nil {
		if err.Error() == "probe not implemented" {
			return false, false, nil
		}
		return false, false, err
	}
	return r.OK, true, nil
}
