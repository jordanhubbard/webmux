//go:build windows

package recovery

import (
	"context"
	"errors"
)

// LocalProviderLive is unused on Windows, whose local owners use the native
// verified Stop contract.
func LocalProviderLive(context.Context, string) (bool, error) {
	return false, errors.New("Windows local terminals use the native Stop contract")
}
