//go:build linux

package main

import "syscall"

// setLowPriority 把进程 nice 设为 19，避免后台下载抢占其他服务
func setLowPriority() {
	syscall.Setpriority(syscall.PRIO_PROCESS, 0, 19)
}
