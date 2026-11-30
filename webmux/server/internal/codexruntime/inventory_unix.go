//go:build unix

package codexruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"time"
)

var ErrInventoryChanged = errors.New("codex_inventory_changed")

const maxInventoryRows = 20000
const maxInventoryBytes = 8 * 1024 * 1024
const maxInventoryPages = 1024

// InventorySnapshot is a complete bounded union of the daemon's ordinary and
// indexed catalogs. No native cursor is exposed as a common membership snapshot.
type InventorySnapshot struct {
	Partial             bool
	Pages               [][]Thread
	Membership          string
	ReservationRevision string
	ObservedAtMS        int64
}
type inventoryMember struct {
	ID        string
	Cwd       string
	Source    string
	CreatedAt int64
}

func inventoryMembership(pages [][]Thread) string {
	members := make([][]inventoryMember, 0, len(pages))
	for _, page := range pages {
		list := make([]inventoryMember, 0, len(page))
		for _, t := range page {
			list = append(list, inventoryMember{t.ID, t.Cwd, t.ThreadSource, t.CreatedAt})
		}
		members = append(members, list)
	}
	raw, _ := json.Marshal(members)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (c *AuthorizedCatalog) collectInventory(ctx context.Context, owner string, before reservationSnapshot, assert func() error) (InventorySnapshot, error) {
	records := map[string]Thread{}
	hidden := map[string]bool{}
	unverified := map[string][]inventoryMember{}
	conflicts := map[string]bool{}
	legacyParts := [][]string{}
	indexedOrder := []string{}
	rows, bytesUsed := 0, 0
	for _, indexed := range []bool{false, true} {
		cursor := ""
		cursors := map[string]bool{}
		seen := map[string]bool{}
		complete := false
		for n := 0; n < maxInventoryPages; n++ {
			if ctx.Err() != nil || c.authorize(owner, assert) != nil {
				return InventorySnapshot{}, ErrUnavailable
			}
			var page Page
			var err error
			if indexed {
				page, err = c.client.ListIndexed(ctx, cursor, assert)
			} else {
				page, err = c.client.List(ctx, cursor, assert)
			}
			if err != nil {
				return InventorySnapshot{}, err
			}
			part := []string{}
			for _, thread := range page.Data {
				if seen[thread.ID] {
					return InventorySnapshot{}, ErrInventoryChanged
				}
				seen[thread.ID] = true
				rows++
				raw, _ := json.Marshal(thread)
				bytesUsed += len(raw)
				if rows > maxInventoryRows || bytesUsed > maxInventoryBytes {
					return InventorySnapshot{}, ErrUnavailable
				}
				exclude, err := c.excluded(thread, before)
				if err != nil {
					unverified[thread.ID] = append(unverified[thread.ID], inventoryMember{thread.ID, thread.Cwd, thread.ThreadSource, thread.CreatedAt})
					continue
				}
				if exclude {
					hidden[thread.ID] = true
					continue
				}
				if previous, exists := records[thread.ID]; exists && !hidden[thread.ID] &&
					(previous.CreatedAt != thread.CreatedAt || previous.Cwd != thread.Cwd) {
					conflicts[thread.ID] = true
				}
				if !indexed || !hidden[thread.ID] {
					records[thread.ID] = thread
				}
				part = append(part, thread.ID)
				if indexed {
					indexedOrder = append(indexedOrder, thread.ID)
				}
			}
			if !indexed {
				legacyParts = append(legacyParts, part)
			}
			if page.NextCursor == nil {
				complete = true
				break
			}
			if cursors[*page.NextCursor] {
				return InventorySnapshot{}, ErrInventoryChanged
			}
			cursors[*page.NextCursor] = true
			cursor = *page.NextCursor
		}
		if !complete {
			return InventorySnapshot{}, ErrUnavailable
		}
	}
	for id := range conflicts {
		if hidden[id] {
			continue
		}
		current, err := c.client.ReadThread(ctx, id, assert)
		if err != nil {
			return InventorySnapshot{}, ErrInventoryChanged
		}
		exclude, err := c.excluded(current, before)
		if err != nil {
			unverified[id] = append(unverified[id], inventoryMember{current.ID, current.Cwd, current.ThreadSource, current.CreatedAt})
			continue
		}
		if exclude {
			hidden[id] = true
			continue
		}
		records[id] = current
	}
	pages := [][]Thread{}
	published := map[string]bool{}
	for _, part := range legacyParts {
		values := []Thread{}
		for _, id := range part {
			if hidden[id] || len(unverified[id]) > 0 || published[id] {
				continue
			}
			values = append(values, records[id])
			published[id] = true
		}
		if len(values) > 0 {
			pages = append(pages, values)
		}
	}
	tail := []Thread{}
	for _, id := range indexedOrder {
		if hidden[id] || len(unverified[id]) > 0 || published[id] {
			continue
		}
		published[id] = true
		tail = append(tail, records[id])
		if len(tail) == metadataPageSize {
			pages = append(pages, tail)
			tail = []Thread{}
		}
	}
	if len(tail) > 0 {
		pages = append(pages, tail)
	}
	if len(pages) == 0 {
		pages = append(pages, []Thread{})
	}
	membership := inventoryMembership(pages)
	identities := []string{}
	for id := range unverified {
		if !hidden[id] {
			identities = append(identities, id)
		}
	}
	sort.Strings(identities)
	unknown := [][]inventoryMember{}
	for _, id := range identities {
		unknown = append(unknown, unverified[id])
	}
	if len(unknown) > 0 {
		raw, _ := json.Marshal(struct {
			Visible    string
			Unverified [][]inventoryMember
		}{membership, unknown})
		sum := sha256.Sum256(raw)
		membership = hex.EncodeToString(sum[:])
	}
	return InventorySnapshot{Pages: pages, Membership: membership, Partial: len(unknown) > 0, ReservationRevision: before.fingerprint}, nil
}
func (c *AuthorizedCatalog) Inventory(ctx context.Context, owner string, assert func() error) (InventorySnapshot, error) {
	if err := c.authorize(owner, assert); err != nil {
		return InventorySnapshot{}, err
	}
	select {
	case c.inventoryGate <- struct{}{}:
		defer func() { <-c.inventoryGate }()
	case <-ctx.Done():
		return InventorySnapshot{}, ErrUnavailable
	}
	before, err := c.snapshot()
	if err != nil {
		return InventorySnapshot{}, err
	}
	first, err := c.collectInventory(ctx, owner, before, assert)
	if err != nil {
		return InventorySnapshot{}, err
	}
	second, err := c.collectInventory(ctx, owner, before, assert)
	if err != nil {
		return InventorySnapshot{}, err
	}
	if first.Membership != second.Membership {
		return InventorySnapshot{}, ErrInventoryChanged
	}
	if err = c.finish(owner, assert, before); err != nil {
		return InventorySnapshot{}, err
	}
	second.ObservedAtMS = time.Now().UnixMilli()
	return second, nil
}
