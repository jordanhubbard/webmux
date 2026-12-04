//go:build !unix

package manualcontrol

import "os"

func owned(os.FileInfo, bool) bool { return false }
func readOwned(*os.Root, string) ([]byte, os.FileInfo, error) {
	return nil, nil, ErrOwner
}
func readPID(*os.Root) ([]byte, os.FileInfo, error) {
	return nil, nil, ErrOwner
}
