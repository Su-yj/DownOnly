//go:build !linux

package main

// setLowPriority 非 Linux 平台不做处理
func setLowPriority() {
	// Windows 等平台不调整优先级
}
