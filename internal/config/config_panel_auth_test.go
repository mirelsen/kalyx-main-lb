package config

import "testing"

func TestPanelAllowBasicAuthRequiresExplicitValue(t *testing.T) {
	t.Setenv("PANEL_ALLOW_BASIC_AUTH", "")
	unset := Load()
	if unset.PanelAllowBasicAuth || unset.PanelBasicAuthExplicit {
		t.Fatalf("unset allowed=%v explicit=%v", unset.PanelAllowBasicAuth, unset.PanelBasicAuthExplicit)
	}

	t.Setenv("PANEL_ALLOW_BASIC_AUTH", "true")
	enabled := Load()
	if !enabled.PanelAllowBasicAuth || !enabled.PanelBasicAuthExplicit {
		t.Fatalf("true allowed=%v explicit=%v", enabled.PanelAllowBasicAuth, enabled.PanelBasicAuthExplicit)
	}

	t.Setenv("PANEL_ALLOW_BASIC_AUTH", "false")
	disabled := Load()
	if disabled.PanelAllowBasicAuth || !disabled.PanelBasicAuthExplicit {
		t.Fatalf("false allowed=%v explicit=%v", disabled.PanelAllowBasicAuth, disabled.PanelBasicAuthExplicit)
	}
}
