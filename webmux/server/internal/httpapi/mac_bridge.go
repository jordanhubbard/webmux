package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/discovery"
	"github.com/jordanhubbard/webmux/server/internal/macbridge"
)

func normalizeMacStatus(status macbridge.Status) macbridge.Status {
	if status.Contract == "" {
		status.Contract = macbridge.Contract
	}
	if status.Personalities == nil {
		status.Personalities = []macbridge.Personality{}
	}
	return status
}

func (s *Server) replaceMacBridge(status macbridge.Status) {
	status = normalizeMacStatus(status)
	s.macMu.Lock()
	s.macStatus = status
	s.macMu.Unlock()
}

func (s *Server) macBridgeStatus() macbridge.Status {
	s.macMu.Lock()
	defer s.macMu.Unlock()
	return normalizeMacStatus(s.macStatus)
}

// StartMacBridge browses for a mac service record. Multicast failure leaves
// the bridge disabled and does not affect the HTTP server.
func (s *Server) StartMacBridge() {
	s.startMacBridge(discovery.StartMacBrowse)
}

func (s *Server) startMacBridge(browse func(context.Context) (*discovery.MacBrowser, error)) {
	if s.macCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.macCancel = cancel
	s.macDone = make(chan struct{})
	go func() {
		defer close(s.macDone)
		// A configured worker does not require a local hub or working multicast.
		if path := os.Getenv("WEBMUX_MAC_WORKER_CONFIG"); path != "" {
			hostname, _ := os.Hostname()
			refresh := func() { s.replaceMacBridge(macbridge.WorkerConnection(ctx, path, hostname, s.peerRoots)) }
			refresh()
			ticker := time.NewTicker(15 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					refresh()
				}
			}
		}
		browser, err := browse(ctx)
		if err != nil {
			s.logger.Warn("mac discovery unavailable", "error", err)
			s.replaceMacBridge(macbridge.Absent("mac discovery unavailable"))
			<-ctx.Done()
			return
		}
		defer browser.Close()
		s.refreshMac(ctx, browser)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.refreshMac(ctx, browser)
			}
		}
	}()
}

func (s *Server) refreshMac(ctx context.Context, browser *discovery.MacBrowser) {
	if browser.Err() != nil {
		s.replaceMacBridge(macbridge.Absent("mac discovery unavailable"))
		return
	}
	hostname, _ := os.Hostname()
	round, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	s.replaceMacBridge(macbridge.Evaluate(round, browser.Snapshot(time.Now()), hostname, macbridge.LocalAddresses(), s.macClient))
}

func (s *Server) stopMacBridge() {
	if s.macCancel == nil {
		return
	}
	s.macCancel()
	<-s.macDone
	s.macCancel = nil
}

func (s *Server) getMacBridge(w http.ResponseWriter, r *http.Request, owner string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.macBridgeStatus())
}

func (s *Server) getPeerMacBridge(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	id := r.PathValue("server")
	if id == "local" {
		s.getMacBridge(w, r, owner)
		return
	}
	peer, token, err := s.peer(id)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, peer.URL+"/api/federation/mac/bridge", nil)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Connected server is unavailable")
		return
	}
	request.Header = nodeScopeHeaders(peer, token)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	if peer.Identity != (nodeIdentity{}) {
		transport.ForceAttemptHTTP2 = false
		transport.DialTLSContext = s.nodePeerDialer(peer, token)
	}
	client := &http.Client{Timeout: 5 * time.Second, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return errors.New("redirect refused")
	}}
	response, err := client.Do(request)
	if err != nil {
		writeError(w, http.StatusBadGateway, "Connected server is unavailable")
		return
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<16+1))
	if err != nil || response.StatusCode != http.StatusOK || len(body) > 1<<16 {
		writeError(w, http.StatusBadGateway, "Connected server is unavailable")
		return
	}
	var status macbridge.Status
	if json.Unmarshal(body, &status) != nil || status.Contract != macbridge.Contract {
		writeError(w, http.StatusBadGateway, "Connected server is unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, normalizeMacStatus(status))
}

func (s *Server) registerMacBridge(mux *http.ServeMux) {
	mux.Handle("GET /api/mac/bridge", s.protected(false, s.getMacBridge))
	mux.Handle("GET /api/servers/{server}/mac/bridge", s.protected(false, s.getPeerMacBridge))
	mux.Handle("GET /api/federation/mac/bridge", s.federationInbound(s.getMacBridge))
}
