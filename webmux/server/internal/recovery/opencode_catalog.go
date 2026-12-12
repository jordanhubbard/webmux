package recovery

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
)

const (
	openCodeDefaultCatalogSource = "https://models.opencode.ai"
	maxOpenCodeCatalogBytes      = 16 << 20
	// OpenCode declines a null local catalog and skips its SQLite cache when
	// a local path is supplied. It then reads the bundled catalog.
	openCodeBundledCatalog = "null"
)

func openCodeCatalogSource() string {
	if source := os.Getenv("OPENCODE_MODELS_URL"); source != "" {
		return source
	}
	return openCodeDefaultCatalogSource
}

func openCodeCatalogCacheKey(source string) string {
	const key = "models-dev:v3:catalog"
	if source == openCodeDefaultCatalogSource {
		return key
	}
	// This is OpenCode's cache lookup key. It does not authenticate the body.
	sum := sha1.Sum([]byte(source))
	return key + ":" + hex.EncodeToString(sum[:])
}

func readOpenCodeStartupCatalog(ctx context.Context, activity Activity) ([]byte, error) {
	if (runtime.GOOS != "linux" && runtime.GOOS != "darwin") || os.Getenv("OPENCODE_MODELS_PATH") != "" {
		return nil, nil
	}
	key := openCodeCatalogCacheKey(openCodeCatalogSource())
	var catalog []byte
	err := readOpenCodeV2Store(ctx, activity, false, func(ctx context.Context, tx *sql.Tx) error {
		var raw sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT CASE WHEN length(CAST(value AS BLOB)) <= ? THEN value END
			FROM kv WHERE key = ?`, maxOpenCodeCatalogBytes*2, key).Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			catalog = []byte(openCodeBundledCatalog)
			return nil
		}
		if err != nil || !raw.Valid {
			return errOpenCodeStoreUnavailable
		}
		var entry map[string]json.RawMessage
		var updatedAt *float64
		var rawBody string
		if err := json.Unmarshal([]byte(raw.String), &entry); err != nil ||
			json.Unmarshal(entry["updatedAt"], &updatedAt) != nil || updatedAt == nil ||
			json.Unmarshal(entry["body"], &rawBody) != nil || len(rawBody) > maxOpenCodeCatalogBytes {
			return errOpenCodeStoreUnavailable
		}
		if digest, ok := entry["digest"]; ok && digest[0] != '"' {
			return errOpenCodeStoreUnavailable
		}
		body := bytes.TrimLeft([]byte(rawBody), " \t\r\n")
		if len(body) == 0 || body[0] != '{' || !json.Valid([]byte(rawBody)) {
			return errOpenCodeStoreUnavailable
		}
		catalog = []byte(rawBody)
		return nil
	})
	return catalog, err
}

func bindOpenCodeCatalogProof(key, startupProof string, catalog []byte) string {
	if len(catalog) == 0 || startupProof == "" {
		return startupProof
	}
	proof := hmac.New(sha256.New, []byte(key))
	_, _ = io.WriteString(proof, "webmux-opencode-startup-catalog/v1\n")
	_, _ = io.WriteString(proof, startupProof+"\n")
	_, _ = proof.Write(catalog)
	return hex.EncodeToString(proof.Sum(nil))
}
