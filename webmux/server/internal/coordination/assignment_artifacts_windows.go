package coordination

import "os"

func openWorkInput(root *os.Root, name string) (*os.File, error) {
	return root.Open(name)
}
