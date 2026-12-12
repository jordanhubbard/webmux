//go:build linux || darwin

package recovery

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"time"
)

// The authenticated cache locates the listener but the kernel identifies its
// process. A moved pane or a different process at the path cannot grant restart.
func waitingSocketOwnsPane(ctx context.Context, endpoint, target string) bool {
	panePID, err := strconv.Atoi(strings.Split(target, "|")[5])
	if err != nil {
		return false
	}
	probe := net.Dialer{Timeout: 500 * time.Millisecond}
	connection, err := probe.DialContext(ctx, "unix", endpoint)
	if err != nil {
		return false
	}
	defer connection.Close()
	// Darwin drops peer credentials when the worker closes its reply socket.
	// Sample them before sending the request that prompts that close.
	peer, err := unixSocketPeerPID(connection.(*net.UnixConn))
	if err != nil || !nativeProcessDescendant(peer, panePID) {
		return false
	}
	deadline := time.Now().Add(500 * time.Millisecond)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	if err := connection.SetDeadline(deadline); err != nil {
		return false
	}
	// Older waiting workers reject this operation before taking the state
	// lock. Read that reply to prove the listener has accepted the connection.
	if err := json.NewEncoder(connection).Encode(RPCRequest{Protocol: 1}); err != nil {
		return false
	}
	var response RPCResponse
	if err := readWorkerRPC(connection, &response); err != nil || response.Protocol != 1 || response.Outcome != "rejected" {
		return false
	}
	return true
}
