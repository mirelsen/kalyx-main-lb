package api

import "testing"

func TestNormalizeSourceProbeSettings(t *testing.T) {
	legacy := normalizeStreamMonitorSettingsState(streamMonitorSettingsState{})
	if !legacy.SourceProbeEnabled || legacy.SourceProbeEveryMin != 10 || legacy.SourceProbeTimeoutSec != 45 {
		t.Fatalf("legacy settings = %+v", legacy)
	}
	off := normalizeStreamMonitorSettingsState(streamMonitorSettingsState{
		SourceProbeEnabled:    false,
		SourceProbeEveryMin:   12,
		SourceProbeTimeoutSec: 20,
		ApplyNonce:            1,
	})
	if off.SourceProbeEnabled || off.SourceProbeEveryMin != 12 || off.SourceProbeTimeoutSec != 20 {
		t.Fatalf("disabled settings = %+v", off)
	}
}
