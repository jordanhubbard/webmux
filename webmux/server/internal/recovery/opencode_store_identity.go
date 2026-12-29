package recovery

import "os"

// Inode and creation time stay stable as SQLite updates the file, including
// across a host restart. A backup installed at the same path has its own identity.
type openCodeStoreIdentity struct {
	Inode     uint64
	BirthSec  int64
	BirthNsec uint32
}

func currentOpenCodeStoreIdentity(path string) openCodeStoreIdentity {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return openCodeStoreIdentity{}
	}
	return openCodeFileIdentity(path, info)
}

func bindOpenCodeStoreProof(key, startupProof string, catalog []byte, store openCodeStoreIdentity) string {
	if key == "" || startupProof == "" || store.Inode == 0 || store.BirthSec <= 0 {
		return ""
	}
	return workSourceMAC(key, struct {
		Domain string
		Proof  string
		Store  openCodeStoreIdentity
	}{"webmux-opencode-startup-store/v1", bindOpenCodeCatalogProof(key, startupProof, catalog), store})
}
