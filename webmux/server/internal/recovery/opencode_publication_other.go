//go:build !linux && !darwin

package recovery

import (
	"context"
	"os"
)

type openCodePublication struct{}

func openOpenCodePublication(string, os.FileInfo, bool) (*openCodePublication, error) {
	return nil, errOpenCodeStorePublication
}

func (*openCodePublication) close() {}

func (*openCodePublication) sync(context.Context) error { return errOpenCodeStorePublication }
