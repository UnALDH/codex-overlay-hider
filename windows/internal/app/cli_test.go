package app

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/version"
)

func TestCLIOnOffAliasesAndJSONOfflineContract(t *testing.T) {
	for _, flag := range []string{"--on", "--off", "--hide", "--show", "--toggle"} {
		t.Run(flag, func(t *testing.T) {
			var out, errBuf bytes.Buffer
			code := RunCLI([]string{flag, "--json"}, &out, &errBuf)
			if code != 1 {
				t.Fatalf("expected exit 1 when daemon offline for %s, got %d stderr=%q stdout=%q", flag, code, errBuf.String(), out.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("expected JSON v1 on stdout for %s --json, got %q err=%v", flag, out.String(), err)
			}
			if payload["ok"] != false || payload["running"] != false || payload["version"] != version.Version {
				t.Fatalf("unexpected offline JSON payload for %s: %+v", flag, payload)
			}
		})
	}
}

func TestCLIDiagnoseJSONHasOKAndRunning(t *testing.T) {
	var out, errBuf bytes.Buffer
	code := RunCLI([]string{"--diagnose", "--json"}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("expected exit 0 for --diagnose --json, got %d stderr=%q", code, errBuf.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
		t.Fatalf("invalid diagnose json: %v output=%q", err, out.String())
	}
	if payload["ok"] != true {
		t.Fatalf("expected ok=true in diagnose json, got %v", payload["ok"])
	}
	if _, exists := payload["running"]; !exists {
		t.Fatalf("missing running field in diagnose json: %+v", payload)
	}
}

func TestElevatedDeniedStatusContract(t *testing.T) {
	st := elevatedDeniedStatus()
	if st.OK || !st.Running || !st.ElevationRequired || st.Error != "ipc_access_denied_daemon_elevated" {
		t.Fatalf("unexpected elevatedDeniedStatus: %+v", st)
	}
	if st.DegradedReason != "elevation_required" || st.Message == "" {
		t.Fatalf("missing degraded_reason or message: %+v", st)
	}
}
