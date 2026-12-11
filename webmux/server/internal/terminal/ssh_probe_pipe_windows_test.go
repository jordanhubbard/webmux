package terminal

import (
	"errors"
	"io"
	"os"
	"testing"
	"time"
)

func TestSSHProbePipeReadDeadlineWithWriterStillOpen(t *testing.T) {
	reader, writer, err := sshProbePipe()
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if _, err := writer.WriteString("1"); err != nil {
		t.Fatal(err)
	}
	if err := reader.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	reply, err := io.ReadAll(io.LimitReader(reader, 2))
	if string(reply) != "1" || !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("read %q, error %v", reply, err)
	}
}
