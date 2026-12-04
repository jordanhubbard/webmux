//go:build !windows && !darwin

package recovery

import "os"

func syncPublicationDevice(_ *os.Root) error { return nil }
