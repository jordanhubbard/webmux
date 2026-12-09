package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/resourcestats"
)

const statisticsPath = "/api/federation/statistics"

type statisticsNode struct {
	ID      string                 `json:"id"`
	Name    string                 `json:"name"`
	History *resourcestats.History `json:"history,omitempty"`
	Error   string                 `json:"error,omitempty"`
}

func (s *Server) registerStatistics(mux *router) {
	mux.Handle("GET /api/statistics", s.protected(false, s.getStatistics))
	mux.Handle("GET "+statisticsPath, s.federationInbound(s.exportStatistics))
}
func (s *Server) exportStatistics(w http.ResponseWriter, r *http.Request, _ string) {
	grant, ok := r.Context().Value(federationContextKey{}).(serverGrant)
	// Host telemetry uses existing fleet observation authority, never native
	// session-client credentials. It remains usable without coordinator mode.
	if !ok || !grant.Coordination || r.TLS == nil {
		writeError(w, 403, "Host statistics require an HTTPS fleet observation grant")
		return
	}
	window, ok := resourcestats.ParseWindow(r.URL.Query().Get("range"))
	if !ok {
		writeError(w, 400, "Resource range must be day, week or month")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, s.statistics.History(r.Context(), window))
}
func (s *Server) getStatistics(w http.ResponseWriter, r *http.Request, owner string) {
	if !s.federationAccess(w, owner) {
		return
	}
	directory, err := s.serverDirectory()
	if err != nil {
		writeError(w, 503, "Server directory unavailable")
		return
	}
	window, ok := resourcestats.ParseWindow(r.URL.Query().Get("range"))
	if !ok {
		writeError(w, 400, "Resource range must be day, week or month")
		return
	}
	local := s.statistics.History(r.Context(), window)
	nodes := make([]statisticsNode, len(directory.Servers)+1)
	nodes[0] = statisticsNode{ID: "local", Name: s.name, History: &local}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, p := range directory.Servers {
		nodes[i+1] = statisticsNode{ID: p.ID, Name: p.Name, Error: "Statistics access is not enrolled for this account"}
		if p.CoordinationOwner != owner || p.Identity == (nodeIdentity{}) {
			continue
		}
		wg.Add(1)
		go func(index int, peer serverPeer) {
			defer wg.Done()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				nodes[index].Error = "Statistics request timed out"
				return
			}
			token := serverCredential(peer.TokenEnv, peer.Credential)
			history, problem := s.peerStatistics(ctx, peer, token, window)
			if problem == "" {
				// Configuration withdrawal/replacement fences an in-flight response.
				current, currentToken, e := s.peer(peer.ID)
				if e != nil || current != peer || currentToken != token {
					problem = "Server access changed; refresh statistics"
					history = nil
				}
			}
			nodes[index].History = history
			nodes[index].Error = problem
		}(i+1, p)
	}
	wg.Wait()
	if !s.federationAccess(w, owner) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"nodes": nodes, "observed_at": time.Now().UTC()})
}
func (s *Server) peerStatistics(ctx context.Context, peer serverPeer, token string, window resourcestats.Window) (*resourcestats.History, string) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = false
	transport.DialTLSContext = s.nodePeerDialer(peer, token)
	defer transport.CloseIdleConnections()
	request, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(peer.URL, "/")+statisticsPath+"?range="+url.QueryEscape(window.Name), nil)
	if err != nil {
		return nil, "Invalid statistics endpoint"
	}
	request.Header = nodeScopeHeaders(peer, token)
	client := &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return nil, "Statistics unavailable: connection or node identity check failed"
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case 200:
	case 401, 403:
		return nil, "Statistics access denied: check the fleet observation grant"
	case 404:
		return nil, "Statistics API unavailable: update this server"
	default:
		return nil, "Statistics temporarily unavailable"
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 4*1024*1024+1))
	var history resourcestats.History
	if err != nil || len(raw) > 4*1024*1024 || json.Unmarshal(raw, &history) != nil || !history.Valid(time.Now()) || history.Range != window.Name {
		return nil, "Invalid statistics response"
	}
	return &history, ""
}
