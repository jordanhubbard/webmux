// Controlled acquisition fixture for #944; never changes global Go or CA settings.
package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

func require(ok bool, message string) {
	if !ok {
		panic(message)
	}
}
func read(path string) []byte {
	data, err := os.ReadFile(path)
	if err != nil {
		panic(err)
	}
	return data
}
func write(path string, data []byte) {
	if err := os.WriteFile(path, data, 0600); err != nil {
		panic(err)
	}
}
func main() {
	outputBase := flag.String("output-base", "", "Existing directory for fresh owned fixture evidence")
	cacheRoot := flag.String("module-cache", "", "Read-only populated Go module cache")
	goCommand := flag.String("go", "go", "Selected Go toolchain executable")
	sumsPath := flag.String("go-sum", "webmux/server/internal/thirdparty/ultraviolet/go.sum", "Original pinned Ultraviolet checksum file")
	flag.Parse()
	require(runtime.GOOS == "linux", "TLS certificate fixture currently qualifies Linux only")
	require(*outputBase != "" && *cacheRoot != "", "output-base and module-cache are required")
	root, err := os.MkdirTemp(*outputBase, "actual-module-")
	if err != nil {
		panic(err)
	}
	cache := filepath.Join(*cacheRoot, "cache", "download", "golang.org", "x", "sys", "@v")
	goBin := *goCommand
	sumFile := *sumsPath
	var sums []string
	expectedSum := ""
	for _, line := range strings.Split(string(read(sumFile)), "\n") {
		if strings.HasPrefix(line, "golang.org/x/sys v0.47.0 ") || strings.HasPrefix(line, "golang.org/x/sys v0.47.0/go.mod ") {
			sums = append(sums, line)
			if strings.Fields(line)[1] == "v0.47.0" {
				expectedSum = strings.Fields(line)[2]
			}
		}
	}
	require(len(sums) == 2 && expectedSum != "", "missing trusted module checksums")
	zipBytes := read(filepath.Join(cache, "v0.47.0.zip"))
	zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
	if err != nil {
		panic(err)
	}
	var tampered bytes.Buffer
	zw := zip.NewWriter(&tampered)
	for i, f := range zr.File {
		r, e := f.Open()
		if e != nil {
			panic(e)
		}
		data, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			panic(e)
		}
		if i == 0 {
			data = append(data, []byte("\nowned checksum-negative control\n")...)
		}
		w, e := zw.Create(f.Name)
		if e != nil {
			panic(e)
		}
		if _, e = w.Write(data); e != nil {
			panic(e)
		}
	}
	if err := zw.Close(); err != nil {
		panic(err)
	}
	var mode atomic.Int32
	var h2reset, h1zip atomic.Int64
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode.Load() == 3 {
			http.Error(w, "owned authorization refusal", http.StatusUnauthorized)
			return
		}
		const prefix = "/golang.org/x/sys/@v/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, prefix)
		if name != "v0.47.0.mod" && name != "v0.47.0.info" && name != "v0.47.0.zip" {
			http.NotFound(w, r)
			return
		}
		if name == "v0.47.0.zip" {
			if mode.Load() == 0 && r.ProtoMajor == 2 {
				h2reset.Add(1)
				panic(http.ErrAbortHandler)
			}
			if r.ProtoMajor == 1 {
				h1zip.Add(1)
			}
			if mode.Load() == 2 {
				_, _ = w.Write(tampered.Bytes())
				return
			}
		}
		_, _ = w.Write(read(filepath.Join(cache, name)))
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	cert := filepath.Join(root, "proxy-ca.pem")
	write(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}))
	fixtureMod := []byte("module owned.example/acquisition\n\ngo 1.27.4\n\nrequire golang.org/x/sys v0.47.0\n")
	fixtureSum := []byte(strings.Join(sums, "\n") + "\n")
	run := func(name, debug string) ([]byte, []byte, error) {
		dir := filepath.Join(root, name)
		if e := os.MkdirAll(dir, 0700); e != nil {
			panic(e)
		}
		write(filepath.Join(dir, "go.mod"), fixtureMod)
		write(filepath.Join(dir, "go.sum"), fixtureSum)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, goBin, "mod", "download", "-json", "golang.org/x/sys@v0.47.0")
		cmd.Dir = dir
		skip := map[string]bool{"GOPROXY": true, "GOMODCACHE": true, "GOSUMDB": true, "GONOSUMDB": true, "GOPRIVATE": true, "GONOPROXY": true, "GOWORK": true, "GOFLAGS": true, "GODEBUG": true, "GOENV": true, "SSL_CERT_FILE": true, "GOTOOLCHAIN": true}
		for _, value := range os.Environ() {
			k, _, _ := strings.Cut(value, "=")
			if !skip[k] {
				cmd.Env = append(cmd.Env, value)
			}
		}
		cmd.Env = append(cmd.Env, "GOENV=off", "GOPROXY="+server.URL, "GOMODCACHE="+filepath.Join(dir, "module-cache"), "GOSUMDB=sum.golang.org", "GONOSUMDB=", "GOPRIVATE=", "GONOPROXY=", "GOWORK=off", "GOFLAGS=", "GOTOOLCHAIN=local", "GODEBUG="+debug, "SSL_CERT_FILE="+func() string {
			if name == "http1-untrusted" {
				return filepath.Join(root, "not-a-trusted-ca.pem")
			}
			return cert
		}())
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, e := cmd.Output()
		write(filepath.Join(dir, "stdout.json"), out)
		write(filepath.Join(dir, "stderr.log"), stderr.Bytes())
		require(bytes.Equal(read(filepath.Join(dir, "go.mod")), fixtureMod) && bytes.Equal(read(filepath.Join(dir, "go.sum")), fixtureSum), "download changed original module pins")
		return out, stderr.Bytes(), e
	}
	out, stderr, err := run("http2-reset", "http2client=1")
	text := string(out) + string(stderr)
	require(err != nil && h2reset.Load() > 0 && strings.Contains(text, "INTERNAL_ERROR") && strings.Contains(text, "received from peer"), "Go downloader did not reproduce original HTTP/2 transport error: "+text)
	mode.Store(1)
	out, stderr, err = run("http1-valid", "http2client=0")
	require(err == nil, "HTTP/1.1 Go acquisition failed: "+string(stderr)+string(out))
	var downloaded struct{ Path, Version, Sum, Error string }
	require(json.Unmarshal(out, &downloaded) == nil && downloaded.Path == "golang.org/x/sys" && downloaded.Version == "v0.47.0" && downloaded.Sum == expectedSum && downloaded.Error == "", "Go downloader changed module identity/checksum")
	mode.Store(2)
	out, stderr, err = run("http1-tampered", "http2client=0")
	text = string(out) + string(stderr)
	require(err != nil && strings.Contains(text, "checksum mismatch") && strings.Contains(text, "SECURITY ERROR"), "tampered archive did not fail Go checksum verification: "+text)
	require(h1zip.Load() == 2, "HTTP/1.1 controls did not acquire both archives")
	mode.Store(1)
	out, stderr, err = run("http1-untrusted", "http2client=0")
	text = string(out) + string(stderr)
	require(err != nil && strings.Contains(text, "certificate signed by unknown authority"), "HTTP/1.1 accepted an untrusted proxy certificate: "+text)
	mode.Store(3)
	out, stderr, err = run("http1-permanent-refusal", "http2client=0")
	text = string(out) + string(stderr)
	require(err != nil && strings.Contains(text, "401 Unauthorized"), "HTTP/1.1 ignored a permanent proxy refusal: "+text)
	digest := sha256.Sum256(zipBytes)
	report := map[string]any{"fixtureRoot": root, "originalHTTP2FailureReproduced": true, "actualGoModuleDownload": true, "module": downloaded.Path, "version": downloaded.Version, "goSum": downloaded.Sum, "originalArchiveSHA256": fmt.Sprintf("%x", digest), "http2Resets": h2reset.Load(), "http1Archives": h1zip.Load(), "http1AcquisitionPassed": true, "tamperedArchiveRejectedByGo": true, "untrustedCertificateRejectedByGo": true, "permanentProxyRefusalPreserved": true, "tlsVerificationEnabled": true, "pinsUnchanged": true, "globalGoConfigurationChanged": false, "originalUpstreamCauseEstablished": false}
	data, e := json.MarshalIndent(report, "", "  ")
	if e != nil {
		panic(e)
	}
	write(filepath.Join(root, "result.json"), data)
	fmt.Println(string(data))
}
