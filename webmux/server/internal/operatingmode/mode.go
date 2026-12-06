// Package operatingmode defines the optional agent coordinator boundary. Terminal
// services never depend on provider configuration or the coordination database.
package operatingmode

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"

	"github.com/jordanhubbard/webmux/server/internal/storage"
)

type Mode string

const (
	Terminal    Mode = "terminal"
	Coordinator Mode = "coordinator"
	Filename         = "operation.yaml"
)

var ErrConflict = errors.New("operation mode changed; reload before saving")

type Config struct {
	Version  int    `json:"version" yaml:"version"`
	Mode     Mode   `json:"mode" yaml:"mode"`
	Revision string `json:"revision" yaml:"revision"`
}

func (c Config) Validate() error {
	if c.Version != 1 || (c.Mode != Terminal && c.Mode != Coordinator) {
		return errors.New("operation.yaml requires version 1 and mode terminal or coordinator")
	}
	return nil
}
func Load(store *storage.Store) (Config, error) {
	var c Config
	err := store.ReadConfig(Filename, &c)
	if errors.Is(err, fs.ErrNotExist) {
		return Config{Version: 1, Mode: Terminal, Revision: "default-terminal"}, nil
	}
	if err != nil {
		return c, err
	}
	if err = c.Validate(); err != nil {
		return c, err
	}
	if c.Revision == "" {
		c.Revision = "file-" + string(c.Mode)
	}
	return c, nil
}
func Save(store *storage.Store, mode Mode, expected *string) (Config, error) {
	var token [16]byte
	if _, err := rand.Read(token[:]); err != nil {
		return Config{}, err
	}
	next := Config{Version: 1, Mode: mode, Revision: hex.EncodeToString(token[:])}
	if err := next.Validate(); err != nil {
		return Config{}, err
	}
	err := storage.UpdateConfigOrCreate(store, Filename, Config{Version: 1, Mode: Terminal, Revision: "default-terminal"}, func(current *Config) error {
		if err := current.Validate(); err != nil {
			return err
		}
		revision := current.Revision
		if revision == "" {
			revision = "file-" + string(current.Mode)
		}
		if expected != nil && *expected != revision {
			return ErrConflict
		}
		*current = next
		return nil
	})
	return next, err
}
