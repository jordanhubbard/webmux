//go:build !linux && !darwin

package recovery

import "os"

func openCodeFileIdentity(string, os.FileInfo) openCodeStoreIdentity { return openCodeStoreIdentity{} }
