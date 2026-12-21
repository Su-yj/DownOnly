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
	helloTimeout = 5 * time.Second
	callTimeout  = 60 * time.Second
	listTimeout  = 5 * time.Minute
)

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

func (p *pluginProc) label() string {
	if p.hello.Name != "" {
		return p.hello.Name
	}
	return filepath.Base(p.path)
}

func (p *pluginProc) drainStderr(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		if p.logf != nil {
			p.logf("plugin " + p.label() + ": " + sc.Text())
		}
	}
}

func (p *pluginProc) waitExit() {
	_ = p.cmd.Wait()
	p.dead.Store(true)
}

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

func (p *pluginProc) alive() bool {
	return p != nil && !p.dead.Load()
}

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

func timeoutFor(method string) time.Duration {
	if method == pluginapi.MethodList {
		return listTimeout
	}
	return callTimeout
}

func (p *pluginProc) Match(url string) (bool, error) {
	var r pluginapi.MatchResult
	if err := p.call(pluginapi.MethodMatch, pluginapi.CallParams{URL: url}, &r); err != nil {
		return false, err
	}
	return r.Matched, nil
}

func (p *pluginProc) List(url string, cfg map[string]any) (pluginapi.ListResult, error) {
	var r pluginapi.ListResult
	err := p.call(pluginapi.MethodList, pluginapi.CallParams{URL: url, Config: cfg}, &r)
	return r, err
}

func (p *pluginProc) Prepare(url, itemID string, cfg map[string]any) (pluginapi.PrepareResult, error) {
	var r pluginapi.PrepareResult
	err := p.call(pluginapi.MethodPrepare, pluginapi.CallParams{URL: url, ItemID: itemID, Config: cfg}, &r)
	return r, err
}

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
