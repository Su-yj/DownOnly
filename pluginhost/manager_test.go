package pluginhost

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func buildTestPlugin(t *testing.T, dir string) string {
	t.Helper()
	name := "testplugin"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	out := filepath.Join(dir, name)
	cmd := exec.Command("go", "build", "-o", out, "./testdata/testplugin")
	cmd.Dir = "."
	cmd.Env = os.Environ()
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build test plugin: %v\n%s", err, b)
	}
	return out
}

func TestConfigRedactAndMerge(t *testing.T) {
	dir := t.TempDir()
	s := NewConfigStore(dir)
	if err := s.Save("demo", map[string]any{"token": "secret-value", "note": "n"}); err != nil {
		t.Fatal(err)
	}
	pub, err := s.PublicView("demo")
	if err != nil {
		t.Fatal(err)
	}
	if pub["token"] != redactedSecret {
		t.Fatalf("token not redacted: %#v", pub["token"])
	}
	if err := s.Save("demo", map[string]any{"token": redactedSecret, "note": "n2"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("demo")
	if err != nil {
		t.Fatal(err)
	}
	if got["token"] != "secret-value" {
		t.Fatalf("secret overwritten: %#v", got["token"])
	}
	if got["note"] != "n2" {
		t.Fatalf("note = %#v", got["note"])
	}
}

func TestManagerHotPlugAndRPC(t *testing.T) {
	pluginDir := t.TempDir()
	cfgDir := t.TempDir()
	built := buildTestPlugin(t, t.TempDir())

	m := New(Options{Dir: pluginDir, ConfigDir: cfgDir, ScanInterval: 50 * time.Millisecond})
	if err := m.Start(); err != nil {
		t.Fatal(err)
	}
	defer m.Stop()

	if m.Resolve("https://plugin.test/repo") != "" {
		t.Fatal("should not resolve before plugin is dropped in")
	}

	dst := filepath.Join(pluginDir, filepath.Base(built))
	data, err := os.ReadFile(built)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0755); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m.Resolve("https://plugin.test/repo") == "testplugin" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := m.Resolve("https://plugin.test/repo"); got != "testplugin" {
		t.Fatalf("plugin not hot-loaded, resolve=%q list=%v", got, m.List())
	}
	if m.Resolve("https://example.com/file.bin") != "" {
		t.Fatal("direct url should not match test plugin")
	}

	listed, err := m.ListItems("testplugin", "https://plugin.test/repo")
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Items) != 2 || listed.Items[0].ID != "one.bin" {
		t.Fatalf("list = %+v", listed)
	}
	if err := m.SaveConfig("testplugin", map[string]any{"token": "abc"}); err != nil {
		t.Fatal(err)
	}
	prep, err := m.Prepare("testplugin", "https://plugin.test/repo", "one.bin")
	if err != nil {
		t.Fatal(err)
	}
	if prep.Headers["X-Token"] != "abc" {
		t.Fatalf("prepare headers = %#v", prep.Headers)
	}
	if _, implemented, err := m.Probe("testplugin", "https://plugin.test/repo", "one.bin"); err != nil || implemented {
		t.Fatalf("unimplemented probe should stay soft-fail, implemented=%v err=%v", implemented, err)
	}
	if m.Resolve("https://plugin.test/repo") != "testplugin" {
		t.Fatal("plugin should stay alive after unimplemented probe")
	}

	if err := os.Remove(dst); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if m.Resolve("https://plugin.test/repo") == "" && len(m.List()) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("plugin not unloaded: %v", m.List())
}
