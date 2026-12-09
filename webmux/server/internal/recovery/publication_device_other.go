//go:build !windows && !darwin

package recovery

import "os"

func syncPublicationDevice(_ *os.Root) error { return nil }

func syncPublicationFileDevice(_ *os.File) error { return nil }
