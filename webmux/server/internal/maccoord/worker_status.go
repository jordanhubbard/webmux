package maccoord

import (
	"context"
	"crypto/x509"
	"errors"
	"net/url"
	"strings"
	"time"
)

var (
	ErrWorkerMismatch = errors.New("MAC worker does not match this machine")
	ErrWorkerInactive = errors.New("MAC worker is offline, stale or deleted")
)

// WorkerStatus is a small read projection, not an authenticated WebMux principal,
// session enrollment, execution lease, or permission to attach a Hermes process.
type WorkerStatus struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	MachineID  string    `json:"machine_id"`
	Status     string    `json:"status"`
	Health     string    `json:"health"`
	LastSeen   time.Time `json:"last_seen"`
	ObservedAt time.Time `json:"observed_at"`
}

// WorkerReader is selected exclusively by the service operator. It never scans
// MAC credential stores, accepts browser targets or borrows a worker credential.
// The operator provisions a dedicated revocable read-only client credential.
type WorkerReader struct{ origin, worker, machine, token string }

func NewWorkerReader(origin, worker, machine, token string) (*WorkerReader, error) {
	if !validOrigin(origin) || !validReadID(worker) || !validReadID(machine) || !validReadToken(token) || !strings.HasPrefix(token, "mac_client_") {
		return nil, ErrInvalid
	}
	return &WorkerReader{strings.TrimSuffix(origin, "/"), worker, machine, token}, nil
}

// Observe repeats negative-auth controls and reads only the selected worker and
// its selected machine. All requests share a five-second budget. A second worker
// read fences changed machine association/deletion, not fleet execution leases.
func (r *WorkerReader) Observe(parent context.Context, hostname string, roots *x509.CertPool) (WorkerStatus, error) {
	if parent == nil || r == nil || !validText(hostname, 1024) {
		return WorkerStatus{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	read := func() (workerRecord, error) {
		body, err := authenticatedReadJSON(ctx, r.origin+"/agents/"+url.PathEscape(r.worker), r.token, roots)
		if err != nil {
			return workerRecord{}, err
		}
		return decodeWorker(body, r.worker)
	}
	worker, err := read()
	if err != nil {
		return WorkerStatus{}, err
	}
	if worker.machine != r.machine {
		return WorkerStatus{}, ErrWorkerMismatch
	}
	body, err := authenticatedReadJSON(ctx, r.origin+"/machines/"+url.PathEscape(r.machine), r.token, roots)
	if err != nil {
		return WorkerStatus{}, err
	}
	machine, err := decodeMachine(body, r.machine)
	if err != nil {
		return WorkerStatus{}, err
	}
	label := func(s string) string {
		return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(s), "."), ".local")
	}
	if !machine.trusted || label(machine.hostname) != label(hostname) {
		return WorkerStatus{}, ErrWorkerMismatch
	}
	after, err := read()
	if err != nil {
		return WorkerStatus{}, err
	}
	if after.machine != worker.machine || !sameTime(after.deleted, worker.deleted) {
		return WorkerStatus{}, ErrWorkerMismatch
	}
	now := time.Now().UTC()
	if after.deleted != nil || after.status == "offline" || now.Sub(after.seen) > 5*time.Minute || after.seen.After(now.Add(time.Minute)) {
		return WorkerStatus{}, ErrWorkerInactive
	}
	return WorkerStatus{r.worker, after.name, r.machine, after.status, after.health, after.seen, now}, nil
}
