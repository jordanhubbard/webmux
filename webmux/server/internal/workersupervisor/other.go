//go:build !linux

package workersupervisor

import (
	"context"
	"github.com/jordanhubbard/webmux/server/internal/executiondomain"
)

func Run(context.Context, []string) error { return executiondomain.ErrUnsupported }
