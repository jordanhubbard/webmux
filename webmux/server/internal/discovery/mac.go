package discovery

import (
	"context"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/pion/mdns/v2"
)

// MacService is the DNS-SD type a mac process publishes so webmux can find it.
// Browsing queries this service record only. It does not register a hostname;
// avahi (or Bonjour) remains the hostname authority.
const MacService = "_mac._tcp"

const macCandidateLifetime = 90 * time.Second

// MacCandidate is an untrusted service observation. Host is the SRV target
// already published by the hostname authority. Address and Port say where to
// read mac. Nothing here is a Hermes personality.
type MacCandidate struct {
	Instance string    `json:"instance"`
	Host     string    `json:"host"`
	Address  string    `json:"address"`
	Port     uint16    `json:"port"`
	TLS      bool      `json:"tls"`
	LastSeen time.Time `json:"last_seen"`
	Expires  time.Time `json:"expires"`
}

// MacBrowser queries _mac._tcp. It never advertises a service and never claims
// a hostname.
type MacBrowser struct {
	mu         sync.Mutex
	candidates map[string]MacCandidate
	cancel     context.CancelFunc
	conn       *mdns.Conn
	err        error
	done       chan struct{}
	closeOnce  sync.Once
	closeErr   error
}

// StartMacBrowse opens a multicast browse for mac service records. A missing
// multicast network is the caller's problem to ignore; this function does not
// register names.
func StartMacBrowse(parent context.Context) (*MacBrowser, error) {
	v4, v6, err := multicastSockets()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	browser := &MacBrowser{candidates: map[string]MacCandidate{}, cancel: cancel, done: make(chan struct{})}
	// Cache refresh only. Do not register a hostname or publish a service;
	// avahi remains the hostname authority.
	conn, err := mdns.NewServer(packet4(v4), packet6(v6), mdns.WithCacheRefresh(false))
	if err != nil {
		cancel()
		closeSockets(v4, v6)
		return nil, err
	}
	browser.conn = conn
	conn.OnServiceDiscovered(func(event mdns.ServiceEvent) {
		if candidate, ok := acceptMacService(event, time.Now()); ok {
			browser.observe(candidate)
		}
	})
	go func() {
		defer close(browser.done)
		defer func() { browser.closeErr = conn.Close() }()
		for ctx.Err() == nil {
			round, finish := context.WithTimeout(ctx, 30*time.Second)
			if err := conn.Browse(round, MacService); err != nil {
				finish()
				if ctx.Err() == nil {
					browser.fail(err)
				}
				return
			}
			<-round.Done()
			finish()
		}
	}()
	return browser, nil
}

func (b *MacBrowser) fail(err error) {
	b.mu.Lock()
	if b.err == nil {
		b.err = err
	}
	b.mu.Unlock()
	b.cancel()
}

// Err reports a terminal browse failure. An empty result is not an error.
func (b *MacBrowser) Err() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.err
}

func (b *MacBrowser) Close() error {
	b.closeOnce.Do(func() {
		b.cancel()
		<-b.done
	})
	return b.closeErr
}

func (b *MacBrowser) observe(candidate MacCandidate) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := candidate.LastSeen
	for key, existing := range b.candidates {
		if !now.Before(existing.Expires) {
			delete(b.candidates, key)
		}
	}
	key := candidate.Instance + "\x00" + candidate.Address
	if _, exists := b.candidates[key]; !exists && len(b.candidates) >= maxCandidates {
		return
	}
	b.candidates[key] = candidate
}

// Snapshot returns current mac service records. It grants no authority.
func (b *MacBrowser) Snapshot(now time.Time) []MacCandidate {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]MacCandidate, 0, len(b.candidates))
	for key, candidate := range b.candidates {
		if !now.Before(candidate.Expires) {
			delete(b.candidates, key)
			continue
		}
		out = append(out, candidate)
	}
	return out
}

func acceptMacService(event mdns.ServiceEvent, now time.Time) (MacCandidate, bool) {
	service := event.Instance
	if service.Service != MacService || !strings.EqualFold(strings.TrimSuffix(service.Domain, "."), "local") || service.Port == 0 {
		return MacCandidate{}, false
	}
	if !event.Addr.IsValid() || event.Addr.IsUnspecified() || event.Addr.IsMulticast() {
		return MacCandidate{}, false
	}
	if event.Addr.IsLinkLocalUnicast() && event.Addr.Is6() && event.Addr.Zone() == "" {
		return MacCandidate{}, false
	}
	if !utf8.ValidString(service.Instance) || len(service.Instance) == 0 || len(service.Instance) > 63 || strings.ContainsFunc(service.Instance, unicode.IsControl) {
		return MacCandidate{}, false
	}
	host := strings.TrimSuffix(strings.ToLower(service.Host), ".")
	if len(service.Host) > 254 || !strings.HasSuffix(host, ".local") || strings.Contains(host, "..") {
		return MacCandidate{}, false
	}
	text := map[string]string{}
	for _, entry := range service.Text {
		key := strings.ToLower(entry.Key)
		if key == "" {
			return MacCandidate{}, false
		}
		if _, duplicate := text[key]; duplicate {
			return MacCandidate{}, false
		}
		text[key] = string(entry.Value)
	}
	if text["v"] != "1" {
		return MacCandidate{}, false
	}
	tls := text["tls"]
	if tls == "" {
		tls = "0"
	}
	if tls != "0" && tls != "1" {
		return MacCandidate{}, false
	}
	return MacCandidate{
		Instance: service.Instance,
		Host:     host,
		Address:  event.Addr.Unmap().String(),
		Port:     service.Port,
		TLS:      tls == "1",
		LastSeen: now,
		Expires:  now.Add(macCandidateLifetime),
	}, true
}
