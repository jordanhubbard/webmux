//go:build !linux && !darwin

package macbridge

import "os"

// Native ACL custody must be qualified before reading a service credential.
// Ordinary local-hub mDNS discovery is unaffected.
func readWorkerConfig(path string) ([]byte, error) {
	if _, err := os.Lstat(path); err != nil {
		return nil, err
	}
	return nil, errWorkerCustodyUnsupported
}
