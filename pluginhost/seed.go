package pluginhost

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// SeedPlugins 把镜像内置插件复制到运行时目录。目标已存在同名文件时保留现有文件，便于覆盖或自行替换。
func SeedPlugins(srcDir, dstDir string) error {
	if srcDir == "" || dstDir == "" {
		return nil
	}
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		src := filepath.Join(srcDir, e.Name())
		if !isPluginFile(src, info) {
			continue
		}
		dst := filepath.Join(dstDir, e.Name())
		if _, err := os.Stat(dst); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := copyPluginFile(src, dst); err != nil {
			return fmt.Errorf("seed plugin %s: %w", e.Name(), err)
		}
	}
	return nil
}

// copyPluginFile 先写临时文件再替换，并补上可执行权限
func copyPluginFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		_ = os.Remove(tmp)
		return copyErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Chmod(dst, 0755)
}
