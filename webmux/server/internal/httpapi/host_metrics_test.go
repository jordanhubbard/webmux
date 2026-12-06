package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jordanhubbard/webmux/server/internal/hostmetrics"
	"github.com/jordanhubbard/webmux/server/internal/operatingmode"
)

func TestHardwareIsAuthenticatedAndDormantInTerminalMode(t *testing.T) {
	s, h := terminalModeFixture(t, nil)
	admin := modeAdmin(t, h)
	requireStatus(t, request(h, "GET", "/api/coordinator/hardware", "", ""), 401)
	requireStatus(t, request(h, "GET", "/api/coordinator/hardware", "", admin), 409)
	if s.hardware.Latest() != nil {
		t.Fatal("terminal mode ran a hardware probe")
	}
	if _, e := s.applyOperatingMode(operatingmode.Coordinator, nil); e != nil {
		t.Fatal(e)
	}
	response := request(h, "GET", "/api/coordinator/hardware", "", admin)
	requireStatus(t, response, 200)
	var result struct {
		Node     string               `json:"node_id"`
		Hardware hostmetrics.Snapshot `json:"hardware"`
		Fresh    bool                 `json:"fresh"`
	}
	if e := json.Unmarshal(response.Body.Bytes(), &result); e != nil || result.Node == "" || !result.Fresh || !result.Hardware.Fresh(time.Now()) {
		t.Fatal("invalid live hardware evidence", e, response.Body.String())
	}
	if strings.Contains(response.Body.String(), s.store.Home) || strings.Contains(response.Body.String(), admin) {
		t.Fatal("private filesystem path or credential in hardware response")
	}
	if _, e := s.applyOperatingMode(operatingmode.Terminal, nil); e != nil {
		t.Fatal(e)
	}
	requireStatus(t, request(h, "GET", "/api/coordinator/hardware", "", admin), 409)
	if s.hardwareObservation() != nil {
		t.Fatal("terminal mode exposed cached coordinator hardware")
	}
}
