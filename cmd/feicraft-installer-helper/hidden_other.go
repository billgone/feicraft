//go:build !windows

package main

import "fmt"

func runHiddenProcess(string) ([]byte, int, error) {
	return nil, 1, fmt.Errorf("安装维护 helper 只能在 Windows 运行")
}
