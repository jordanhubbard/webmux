// Package macbridge is the local read bridge from a discovered mac.
// It does not require mac or Postgres to start, and it does not proxy
// terminal bytes. Personality names come from mac's persona-instance report.
package macbridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
)

const Contract = "webmux.mac.bridge.v1"

// SessionLabel is the visible kind of a Hermes window. The personality name
// is appended by the UI from the report, never from a host table.
const SessionLabel = "mac session"

var ErrReaderAuthorization = errors.New("mac scoped reader authorization is required")

// Personality is one Hermes persona instance mac reported.
type Personality struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host,omitempty"`
}

// Status is the browser-facing bridge. Origin is intentionally absent so the
// UI cannot be pointed at mac's API; windows attach to a webmux.
type Status struct {
	Connection    string        `json:"connection,omitempty"`
	Contract      string        `json:"contract"`
	Discovered    bool          `json:"discovered"`
	Enabled       bool          `json:"enabled"`
	Host          string        `json:"host,omitempty"`
	Detail        string        `json:"detail,omitempty"`
	Personalities []Personality `json:"personalities"`
}

// Absent is a webmux with no usable mac. Callers can serve it without dialing.
func Absent(detail string) Status {
	return Status{Contract: Contract, Personalities: []Personality{}, Detail: detail}
}

type personaInstance struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Status string `json:"status"`
}

// SelectLocal picks a service whose dial address belongs to this node. A host
// label alone cannot authorize a remote address or identify a personality.
func SelectLocal(candidates []discovery.MacCandidate, hostname string, locals []netip.Addr) (discovery.MacCandidate, bool) {
	selected, state := selectLocal(candidates, hostname, locals)
	return selected, state == ""
}

func selectLocal(candidates []discovery.MacCandidate, hostname string, locals []netip.Addr) (discovery.MacCandidate, string) {
	hostname = hostLabel(hostname)
	local := map[string]bool{}
	for _, addr := range locals {
		if addr.IsValid() {
			local[addr.Unmap().WithZone("").String()] = true
		}
	}
	var selected discovery.MacCandidate
	service := ""
	bestRank := 100
	for _, candidate := range candidates {
		addr, err := netip.ParseAddr(candidate.Address)
		addressMatch := err == nil && local[addr.Unmap().WithZone("").String()]
		nameMatch := hostname != "" && hostLabel(candidate.Host) == hostname
		// A peer's advertised loopback refers to that peer, not this host.
		if !addressMatch || addr.IsLoopback() && !nameMatch {
			continue
		}
		// A single DNS-SD service can have loopback, LAN and IPv6 records.
		// Distinct services, ports or TLS policies remain ambiguous.
		key := strings.ToLower(candidate.Instance) + "\x00" + hostLabel(candidate.Host) + "\x00" + strconv.Itoa(int(candidate.Port)) + "\x00" + strconv.FormatBool(candidate.TLS)
		if service != "" && key != service {
			return discovery.MacCandidate{}, "local_service_ambiguous"
		}
		service = key
		rank := 4
		if addressMatch {
			rank = 0
			if !addr.Is4() {
				rank++
			}
			if addr.IsLoopback() {
				rank += 2
			}
		}
		if rank < bestRank || rank == bestRank && candidate.Address < selected.Address {
			selected, bestRank = candidate, rank
		}
	}
	if service == "" {
		return discovery.MacCandidate{}, "local_service_missing"
	}
	return selected, ""
}

func hostLabel(host string) string {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return strings.TrimSuffix(host, ".local")
}

// Origin is the mac HTTP API implied by a service record. The hostname is not
// dialed; the observed address is.
func Origin(candidate discovery.MacCandidate) (string, error) {
	addr, err := netip.ParseAddr(candidate.Address)
	if err != nil || candidate.Port == 0 {
		return "", errors.New("invalid mac service address")
	}
	scheme := "http"
	if candidate.TLS {
		scheme = "https"
	}
	return (&url.URL{Scheme: scheme, Host: net.JoinHostPort(addr.String(), strconv.Itoa(int(candidate.Port)))}).String(), nil
}

// ParsePersonalities reads mac's GET /persona-instances list. The name field
// is the Hermes personality. A hostname in the same object is ignored.
func ParsePersonalities(body []byte) ([]Personality, error) {
	if len(body) == 0 || len(body) > 1<<20 || !utf8.Valid(body) {
		return nil, errors.New("invalid mac personality report")
	}
	var instances []personaInstance
	if err := json.Unmarshal(body, &instances); err != nil {
		return nil, errors.New("invalid mac personality report")
	}
	if len(instances) > 32 {
		return nil, errors.New("mac personality report is too large")
	}
	out := make([]Personality, 0, len(instances))
	seen := map[string]bool{}
	for _, instance := range instances {
		if instance.Status != "" && instance.Status != "active" {
			continue
		}
		if !validName(instance.Name) || (instance.ID != "" && !validName(instance.ID)) {
			return nil, errors.New("invalid mac personality report")
		}
		if seen[instance.Name] {
			continue
		}
		seen[instance.Name] = true
		out = append(out, Personality{ID: instance.ID, Name: instance.Name})
	}
	return out, nil
}

func validName(value string) bool {
	return value != "" && len(value) <= 128 && utf8.ValidString(value) &&
		strings.TrimSpace(value) == value && !strings.ContainsFunc(value, unicode.IsControl)
}

// ReadPersonalities GETs the persona instances mac reported. Redirects are refused.
func ReadPersonalities(ctx context.Context, origin string, client *http.Client) ([]Personality, error) {
	parsed, err := url.Parse(origin)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("invalid mac origin")
	}
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second, CheckRedirect: refuseRedirect}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.Scheme+"://"+parsed.Host+"/persona-instances", nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20+1))
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
			return nil, ErrReaderAuthorization
		}
		return nil, fmt.Errorf("mac personality read returned %d", response.StatusCode)
	}
	return ParsePersonalities(body)
}

func refuseRedirect(*http.Request, []*http.Request) error {
	return errors.New("redirect refused")
}

// Evaluate discovers whether the mac on this node can be read. A browse miss
// or a failed read disables the bridge and returns no error.
func Evaluate(ctx context.Context, candidates []discovery.MacCandidate, hostname string, locals []netip.Addr, client *http.Client) Status {
	selected, state := selectLocal(candidates, hostname, locals)
	if state != "" {
		detail := "No MAC service was discovered on this host"
		if state == "local_service_ambiguous" {
			detail = "Conflicting MAC services were discovered on this host"
		}
		status := Absent(detail)
		status.Connection = state
		return status
	}
	status := Absent("")
	status.Discovered = true
	status.Host = selected.Host
	origin, err := Origin(selected)
	if err != nil {
		status.Detail = "mac was discovered but its service address is unusable"
		return status
	}
	personalities, err := ReadPersonalities(ctx, origin, client)
	if err != nil {
		status.Detail = "mac was discovered but Hermes personalities could not be read"
		if errors.Is(err, ErrReaderAuthorization) {
			status.Detail = "mac discovered; a scoped reader connection is required"
		}
		return status
	}
	for i := range personalities {
		personalities[i].Host = selected.Host
	}
	status.Enabled = true
	status.Personalities = personalities
	return status
}

// LocalAddresses lists addresses that belong to this node, for service matching.
func LocalAddresses() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []netip.Addr
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			var ip net.IP
			switch value := addr.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			}
			parsed, ok := netip.AddrFromSlice(ip)
			if ok {
				out = append(out, parsed.Unmap())
			}
		}
	}
	return out
}
