// Package handoffpolicy stores owner-authorized migration policy separately
// from provider credentials and immutable per-migration execution evidence.
package handoffpolicy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"unicode"

	"github.com/jordanhubbard/webmux/server/internal/handoffresult"
	"github.com/jordanhubbard/webmux/server/internal/storage"
)

const File = "handoff.yaml"

var ErrChanged = errors.New("migration policy changed; reload before saving")
var ErrPolicy = errors.New("invalid migration policy")
var ErrDenied = errors.New("migration is not permitted by the owner's current policy")

// Source and Receive are separate permissions. Neither enables coordinator
// mode, grants peer access, adopts unmanaged work, or starts/stops a job.
type Policy struct {
	Worker     *Worker                `json:"worker,omitempty" yaml:"worker,omitempty"`
	Source     bool                   `json:"allow_source" yaml:"allow_source"`
	Receive    bool                   `json:"allow_receive" yaml:"allow_receive"`
	Automatic  bool                   `json:"automatic" yaml:"automatic"`
	Peers      []string               `json:"peers" yaml:"peers"`
	Validation []handoffresult.Policy `json:"validation_policies" yaml:"validation_policies"`
}
type View struct {
	Policy
	Revision string `json:"revision"`
}
type ownerRecord struct {
	Current    Policy                          `yaml:"current"`
	Validation map[string]handoffresult.Policy `yaml:"retained_validation"`
}
type document struct {
	Version int                    `yaml:"version"`
	Owners  map[string]ownerRecord `yaml:"owners"`
}

func empty() Policy { return Policy{Peers: []string{}, Validation: []handoffresult.Policy{}} }
func text(s string, n int) bool {
	return s != "" && len(s) <= n && strings.TrimSpace(s) == s && !strings.ContainsFunc(s, unicode.IsControl)
}
func revision(p Policy) string {
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
func (p Policy) valid() bool {
	if p.Worker != nil && !p.Worker.valid() {
		return false
	}
	if p.Automatic && !p.Source || len(p.Peers) > 64 || len(p.Validation) > 32 || (p.Source || p.Receive) && len(p.Peers) == 0 || p.Source && len(p.Validation) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, peer := range p.Peers {
		if !text(peer, 128) || seen[peer] {
			return false
		}
		seen[peer] = true
	}
	seen = map[string]bool{}
	for _, v := range p.Validation {
		if !v.Valid() || seen[v.Scope] {
			return false
		}
		seen[v.Scope] = true
	}
	raw, err := json.Marshal(p)
	return err == nil && len(raw) <= 128<<10
}
func (d document) valid() bool {
	if d.Version != 1 || len(d.Owners) > 256 {
		return false
	}
	for owner, r := range d.Owners {
		if !text(owner, 256) || !r.Current.valid() || len(r.Validation) > 4096 {
			return false
		}
		for digest, v := range r.Validation {
			if !v.Valid() || digest != v.Digest() {
				return false
			}
		}
		for _, v := range r.Current.Validation {
			retained, ok := r.Validation[v.Digest()]
			if !ok || retained.Digest() != v.Digest() {
				return false
			}
		}
	}
	return true
}
func load(s *storage.Store) (document, error) {
	var d document
	err := s.ReadConfig(File, &d)
	if errors.Is(err, fs.ErrNotExist) {
		return document{Version: 1, Owners: map[string]ownerRecord{}}, nil
	}
	if err != nil {
		return d, err
	}
	if !d.valid() {
		return d, ErrPolicy
	}
	return d, nil
}
func Load(s *storage.Store, owner string) (View, error) {
	if !text(owner, 256) {
		return View{}, ErrPolicy
	}
	d, err := load(s)
	if err != nil {
		return View{}, err
	}
	p := empty()
	if r, ok := d.Owners[owner]; ok {
		p = r.Current
	}
	return View{Policy: p, Revision: revision(p)}, nil
}

// Update retains old validation policies so changing current settings cannot
// silently replace or erase validation already fixed in an original task.
func Update(s *storage.Store, owner, expected string, p Policy) (View, error) {
	if !text(owner, 256) || !p.valid() || expected == "" {
		return View{}, ErrPolicy
	}
	if p.Peers == nil {
		p.Peers = []string{}
	}
	if p.Validation == nil {
		p.Validation = []handoffresult.Policy{}
	}
	var out View
	err := storage.UpdateConfigOrCreate(s, File, document{Version: 1, Owners: map[string]ownerRecord{}}, func(d *document) error {
		if !d.valid() {
			return ErrPolicy
		}
		if d.Owners == nil {
			d.Owners = map[string]ownerRecord{}
		}
		r, ok := d.Owners[owner]
		if !ok {
			r = ownerRecord{Current: empty(), Validation: map[string]handoffresult.Policy{}}
		}
		if expected != revision(r.Current) {
			return ErrChanged
		}
		if r.Validation == nil {
			r.Validation = map[string]handoffresult.Policy{}
		}
		for _, v := range p.Validation {
			r.Validation[v.Digest()] = v
		}
		r.Current = p
		d.Owners[owner] = r
		if !d.valid() {
			return ErrPolicy
		}
		out = View{Policy: p, Revision: revision(p)}
		return nil
	})
	return out, err
}
func Validation(s *storage.Store, owner, digest string) (handoffresult.Policy, error) {
	d, err := load(s)
	if err != nil {
		return handoffresult.Policy{}, err
	}
	if r, ok := d.Owners[owner]; ok {
		if p, ok := r.Validation[digest]; ok {
			return p, nil
		}
	}
	return handoffresult.Policy{}, ErrDenied
}
func (v View) Allows(peer string, receive bool) bool {
	if receive && !v.Receive || !receive && !v.Source {
		return false
	}
	for _, id := range v.Peers {
		if id == peer {
			return true
		}
	}
	return false
}
func (v View) ForScope(scope string) (handoffresult.Policy, error) {
	if !v.Source {
		return handoffresult.Policy{}, ErrDenied
	}
	for _, p := range v.Validation {
		if p.Scope == scope {
			return p, nil
		}
	}
	return handoffresult.Policy{}, ErrDenied
}
