package sessionprotocol

import (
	"encoding/json"
	"os"
	"testing"
)

func TestConnectionOpenSharedCorpus(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/protocol/cooperating-connection-open-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name      string          `json:"name"`
			Operation json.RawMessage `json:"operation"`
			Valid     bool            `json:"valid"`
		} `json:"cases"`
		Wire []struct {
			Name  string `json:"name"`
			Raw   string `json:"raw"`
			Valid bool   `json:"valid"`
		} `json:"wire_cases"`
	}
	if json.Unmarshal(raw, &corpus) != nil {
		t.Fatal("invalid opening corpus")
	}
	for _, entry := range corpus.Cases {
		t.Run(entry.Name, func(t *testing.T) {
			op, err := DecodeConnectionOpenOperation(entry.Operation)
			if (err == nil) != entry.Valid {
				t.Fatal("opening descriptor agreement failed", err)
			}
			if err == nil {
				context, _ := json.Marshal(op.ReceiptContext())
				decoded, err := DecodeConnectionOpenContext(context)
				if err != nil || decoded.Operation != "connection.open" {
					t.Fatal("safe original context failed", err)
				}
			}
		})
	}
	for _, entry := range corpus.Wire {
		t.Run("wire-"+entry.Name, func(t *testing.T) {
			_, err := DecodeConnectionOpenOperation([]byte(entry.Raw))
			if (err == nil) != entry.Valid {
				t.Fatal("opening wire agreement failed", err)
			}
		})
	}
}
