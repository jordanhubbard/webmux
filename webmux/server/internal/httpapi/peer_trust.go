package httpapi

import (
	"bytes"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"os"

	"github.com/jordanhubbard/webmux/server/internal/storage"
)

// Public trust anchors are service configuration, not discovery input. They are
// scoped to peer clients; provider HTTP clients and OS trust are unchanged.
func loadPeerRoots(store *storage.Store) (*x509.CertPool, error) {
	name := store.ConfigPath("tls/peer-roots.pem")
	info, err := os.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil // Preserve the existing OS verifier when not configured.
	}
	if err != nil {
		return nil, errors.New("cannot inspect peer trust anchors")
	}
	if !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > 64<<10 {
		return nil, errors.New("peer trust anchors must be a regular bounded PEM file")
	}
	if err := storage.PrivatePath(name, 0600); err != nil {
		return nil, errors.New("peer trust anchors must be protected service-owned configuration")
	}
	root, err := os.OpenRoot(store.ConfigPath("tls"))
	if err != nil {
		return nil, errors.New("cannot open peer trust configuration")
	}
	defer root.Close()
	f, err := root.Open("peer-roots.pem")
	if err != nil {
		return nil, errors.New("cannot open peer trust anchors")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return nil, errors.New("peer trust anchors changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(f, (64<<10)+1))
	if err != nil || len(data) > 64<<10 {
		return nil, errors.New("cannot read bounded peer trust anchors")
	}
	current, err := root.Lstat("peer-roots.pem")
	if err != nil || !current.Mode().IsRegular() || !os.SameFile(opened, current) {
		return nil, errors.New("peer trust anchors changed while reading")
	}
	return parsePeerRoots(data)
}

func parsePeerRoots(data []byte) (*x509.CertPool, error) {
	if len(data) > 64<<10 {
		return nil, errors.New("peer trust anchor bundle exceeds limit")
	}
	certificates := []*x509.Certificate{}
	for rest := bytes.TrimSpace(data); len(rest) > 0; {
		if len(certificates) == 16 || !bytes.HasPrefix(rest, []byte("-----BEGIN CERTIFICATE-----")) {
			return nil, errors.New("peer trust bundle must contain only CA certificates")
		}
		block, tail := pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return nil, errors.New("invalid peer CA certificate PEM")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !certificate.BasicConstraintsValid || !certificate.IsCA || certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, errors.New("peer trust anchors must be CA certificates with signing usage")
		}
		certificates = append(certificates, certificate)
		rest = bytes.TrimSpace(tail)
	}
	if len(certificates) == 0 {
		return nil, errors.New("peer trust anchor bundle is empty")
	}
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		return nil, errors.New("cannot load existing OS peer trust")
	}
	for _, certificate := range certificates {
		roots.AddCert(certificate)
	}
	return roots, nil
}
