package terminalbridge

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func load(path string) (access, error) {
	var a access
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || !protectedDirectory(filepath.Dir(path)) {
		return a, ErrUnavailable
	}
	before, err := os.Lstat(path)
	if err != nil || !before.Mode().IsRegular() || before.Size() > 8192 || before.Mode().Perm()&0077 != 0 || !owned(before) {
		return a, ErrUnavailable
	}
	f, err := os.Open(path)
	if err != nil {
		return a, ErrUnavailable
	}
	defer f.Close()
	current, err := f.Stat()
	if err != nil || !os.SameFile(before, current) {
		return a, ErrUnavailable
	}
	raw, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(raw) > 8192 || decodeStrings(raw, &a, "contract", "endpoint", "token", "certificate_pem") != nil {
		return a, ErrUnavailable
	}
	endpoint, err := url.Parse(a.Endpoint)
	token, e := hex.DecodeString(a.Token)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() != "127.0.0.1" || endpoint.Port() == "" || endpoint.Path != "/browser-open" || endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.User != nil || a.Contract != contract || e != nil || len(token) != 16 || strings.ToLower(a.Token) != a.Token {
		return access{}, ErrUnavailable
	}
	return a, nil
}

func Open(ctx context.Context, path string, input Request) (Receipt, error) {
	if !validRequest(input) {
		return Receipt{}, ErrUnavailable
	}
	a, err := load(path)
	if err != nil {
		return Receipt{}, ErrUnavailable
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM([]byte(a.Certificate)) {
		return Receipt{}, ErrUnavailable
	}
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots}, DisableKeepAlives: true, MaxResponseHeaderBytes: 4096}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	raw, err := json.Marshal(input)
	if err != nil {
		return Receipt{}, ErrUnavailable
	}
	request, err := http.NewRequestWithContext(ctx, "POST", a.Endpoint, bytes.NewReader(raw))
	if err != nil {
		return Receipt{}, ErrUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+a.Token)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return Receipt{}, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return Receipt{}, ErrUnavailable
	}
	var receipt Receipt
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&receipt) != nil || decoder.Decode(new(any)) != io.EOF || receipt.ID != input.ID || (receipt.Outcome != "queued" && receipt.Outcome != "uncertain") {
		return Receipt{}, ErrUnavailable
	}
	return receipt, nil
}
