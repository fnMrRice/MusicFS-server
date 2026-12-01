//go:build unix

package local

import (
	"os"
	"syscall"
)

// 即使目录项恰好被替换为管道，打开也不等待另一端连接。
func openFileForRead(root *os.Root, name string) (*os.File, error) {
	return root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
