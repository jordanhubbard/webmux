//go:build unix

package httpapi

import (
	"context"
	"os"

	native "github.com/jordanhubbard/webmux/server/internal/codexruntime"
)

type codexCatalogAdapter struct {
	client  *native.Client
	catalog *native.AuthorizedCatalog
}

func openCodexCatalog(ctx context.Context, p codexRuntimeProfile) (codexCatalog, error) {
	if p.NativeUID == nil || *p.NativeUID != uint32(os.Geteuid()) {
		return nil, errCodexUnavailable
	}
	sources := make([]native.ReservationSource, 0, len(p.Reservations))
	for _, source := range p.Reservations {
		sources = append(sources, native.ReservationSource{Path: source.Path, ApplicationID: source.ApplicationID})
	}
	client, err := native.Dial(ctx, p.SocketPath)
	if err != nil {
		return nil, err
	}
	catalog, err := native.NewAuthorizedCatalog(client, native.Enrollment{WebMuxOwner: p.WebMuxOwner, NativeUID: *p.NativeUID, Reservations: sources})
	if err != nil {
		client.Close()
		return nil, err
	}
	return &codexCatalogAdapter{client, catalog}, nil
}
func (c *codexCatalogAdapter) Current() error { return c.catalog.Current() }
func (c *codexCatalogAdapter) Close() error   { return c.client.Close() }
func (c *codexCatalogAdapter) Check(owner string, assert func() error) (string, error) {
	return c.catalog.Check(owner, assert)
}
func projectCodexThread(t native.Thread) codexNativeThread {
	name := ""
	if t.Name != nil {
		name = *t.Name
	}
	return codexNativeThread{ID: t.ID, Name: name, Cwd: t.Cwd, CreatedAt: t.CreatedAt}
}
func (c *codexCatalogAdapter) List(ctx context.Context, owner, cursor string, assert func() error) (codexNativePage, error) {
	page, err := c.catalog.List(ctx, owner, cursor, assert)
	if err != nil {
		return codexNativePage{}, err
	}
	rows := []codexNativeThread{}
	for _, thread := range page.Data {
		rows = append(rows, projectCodexThread(thread))
	}
	return codexNativePage{Threads: rows, NextCursor: page.NextCursor, ReservationRevision: page.ReservationRevision, ObservedAtMS: page.ObservedAtMS}, nil
}
func (c *codexCatalogAdapter) Read(ctx context.Context, owner, id string, assert func() error) (codexNativeThread, string, error) {
	thread, revision, err := c.catalog.ReadThread(ctx, owner, id, assert)
	if err != nil {
		return codexNativeThread{}, "", err
	}
	return projectCodexThread(thread), revision, nil
}
