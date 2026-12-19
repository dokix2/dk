package platform

import "golang.org/x/sys/unix"

func RenameExclusiveAt(src int, oldPath string, dst int, newPath string) error {
	return unix.Renameat2(src, oldPath, dst, newPath, unix.RENAME_NOREPLACE)
}

func ExchangeAt(src int, oldPath string, dst int, newPath string) error {
	return unix.Renameat2(src, oldPath, dst, newPath, unix.RENAME_EXCHANGE)
}
