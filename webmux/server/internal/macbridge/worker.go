package macbridge

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"

	"github.com/jordanhubbard/webmux/server/internal/maccoord"
)

const WorkerConfigSchema = "webmux.mac.worker-connection.v1"

var errWorkerCustodyUnsupported = errors.New("worker credential custody unsupported")

// WorkerConnection reads only an explicitly selected service-owned config. No
// default MAC home, environment file, admin token or worker token is inspected.
// Reopening per poll supports atomic credential rotation and revocation.
func WorkerConnection(ctx context.Context, path, hostname string, roots *x509.CertPool) Status {
	fail := func(state, detail string) Status { s := Absent(detail); s.Connection = state; return s }
	data, err := readWorkerConfig(path)
	if errors.Is(err, errWorkerCustodyUnsupported) {
		return fail("unsupported_platform", "MAC worker credential custody is not supported on this platform")
	}
	var fields map[string]json.RawMessage
	if err != nil || len(data) > 16<<10 || json.Unmarshal(data, &fields) != nil || len(fields) != 5 {
		return fail("configuration_invalid", "MAC worker connection configuration is invalid")
	}
	// Decode exact keys; duplicate JSON keys are refused before using any value.
	decoder := json.NewDecoder(bytes.NewReader(data))
	_, err = decoder.Token()
	keys := map[string]bool{}
	for err == nil && decoder.More() {
		key, e := decoder.Token()
		if e != nil {
			err = e
			break
		}
		text, ok := key.(string)
		if !ok || keys[text] {
			return fail("configuration_invalid", "MAC worker connection configuration is invalid")
		}
		keys[text] = true
		var value json.RawMessage
		err = decoder.Decode(&value)
	}
	values := map[string]string{}
	for _, key := range []string{"schema", "origin", "worker_id", "machine_id", "token"} {
		var value string
		if err != nil || json.Unmarshal(fields[key], &value) != nil {
			return fail("configuration_invalid", "MAC worker connection configuration is invalid")
		}
		values[key] = value
	}
	if values["schema"] != WorkerConfigSchema {
		return fail("configuration_invalid", "MAC worker connection schema is unsupported")
	}
	reader, err := maccoord.NewWorkerReader(values["origin"], values["worker_id"], values["machine_id"], values["token"])
	if err != nil {
		return fail("configuration_invalid", "MAC worker connection requires HTTPS or a trusted loopback transport and explicit identities")
	}
	worker, err := reader.Observe(ctx, hostname, roots)
	if err != nil {
		switch {
		case errors.Is(err, maccoord.ErrReadAccess):
			return fail("authentication_failed", "MAC hub authentication failed; renew the dedicated WebMux read credential")
		case errors.Is(err, maccoord.ErrUnsupported):
			return fail("unregistered", "MAC worker registration or read route is unavailable")
		case errors.Is(err, maccoord.ErrWorkerMismatch), errors.Is(err, maccoord.ErrUnmapped):
			return fail("identity_mismatch", "MAC worker registration does not match this machine")
		case errors.Is(err, maccoord.ErrWorkerInactive):
			return fail("worker_inactive", "MAC worker is offline, stale or deleted")
		case errors.Is(err, maccoord.ErrInvalid):
			return fail("invalid_response", "MAC hub returned an invalid worker report")
		default:
			return fail("hub_unavailable", "MAC hub is unavailable")
		}
	}
	return Status{Contract: Contract, Discovered: true, Connection: "worker_connected", Worker: &worker,
		Detail: "MAC worker " + worker.Name + ": connected to hub; Hermes session attachment is not configured", Personalities: []Personality{}}
}
