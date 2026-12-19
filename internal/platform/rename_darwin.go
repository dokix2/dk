package platform

import "golang.org/x/sys/unix"

func RenameExclusiveAt(src int, oldPath string, dst int, newPath string) error {
	return unix.RenameatxNp(src, oldPath, dst, newPath, unix.RENAME_EXCL)
}

func ExchangeAt(src int, oldPath string, dst int, newPath string) error {
	return unix.RenameatxNp(src, oldPath, dst, newPath, unix.RENAME_SWAP)
}
