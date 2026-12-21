package pluginhost

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestSeedPluginsCopiesMissingOnly(t *testing.T) {
	src := t.TempDir()
	dst := t.TempDir()
	name := "modelscope"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if err := os.WriteFile(filepath.Join(src, name), []byte("bundled"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("skip"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := SeedPlugins(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dst, name))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "bundled" {
		t.Fatalf("seeded content = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dst, "README.md")); !os.IsNotExist(err) {
		t.Fatal("non plugin file should not be seeded")
	}
	if err := os.WriteFile(filepath.Join(dst, name), []byte("custom"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := SeedPlugins(src, dst); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(filepath.Join(dst, name))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "custom" {
		t.Fatalf("existing plugin overwritten: %q", got)
	}
}

func TestSeedPluginsMissingSource(t *testing.T) {
	if err := SeedPlugins(filepath.Join(t.TempDir(), "nope"), t.TempDir()); err != nil {
		t.Fatal(err)
	}
}
