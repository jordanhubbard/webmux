//go:build !unix

package handoffcheckpoint

import "os"

const platformSupported = false

func secureStore(string) bool { return false }

func openSource(*os.Root, string) (*os.File, error) { return nil, ErrUnsupported }
func supportedFile(os.FileInfo) bool                { return false }
