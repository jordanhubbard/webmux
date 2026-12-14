package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/session"
)

func prepareLocalRecovery(args []string) error {
	flags := flag.NewFlagSet("prepare-local-recovery", flag.ContinueOnError)
	home := flags.String("home", os.Getenv("WEBMUX_HOME"), "controller configuration and data directory")
	archive := flags.String("archive", "", "private original sessions.yaml archive")
	retired := flags.Bool("retired", false, "verify a retired local coordination record and read its recovery key from stdin")
	id := flags.String("session", "", "original session UUID")
	owner := flags.String("owner", "", "original WebMux account")
	output := flags.String("output", "", "new private candidate file")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("prepare-local-recovery accepts only named flags")
	}
	if *retired == (*archive != "") {
		return errors.New("prepare-local-recovery requires either -archive or -retired")
	}
	if *home == "" {
		userHome, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*home = filepath.Join(userHome, ".config", "webmux")
	}
	// Use the same OS account cache as the controller. A shell inside another
	// WebMux session can inherit that session's pinned execution cache.
	_ = os.Unsetenv("WEBMUX_RECOVERY_CACHE_HOME")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var receipt session.LocalRebindReceipt
	var err error
	if *retired {
		key, readErr := io.ReadAll(io.LimitReader(os.Stdin, 35))
		if readErr != nil || len(key) >= 35 {
			return errors.New("could not read one recovery key from stdin")
		}
		receipt, err = session.PrepareRetiredLocalRebind(ctx, *home, *id, *owner, strings.TrimSpace(string(key)), *output)
	} else {
		receipt, err = session.PrepareLocalRebind(ctx, *home, *archive, *id, *owner, *output)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(receipt)
}
