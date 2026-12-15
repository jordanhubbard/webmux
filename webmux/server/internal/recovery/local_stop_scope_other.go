//go:build !linux

package recovery

import (
	"context"
	"errors"
)

func localStopSelection(context.Context, string, string) (string, error) {
	return "", errors.New("this execution host has no verified Linux terminal scope")
}

func localStopWorkload(context.Context, RPCRequest) (RPCResponse, error) {
	return RPCResponse{}, errors.New("this execution host has no verified Linux terminal scope")
}
