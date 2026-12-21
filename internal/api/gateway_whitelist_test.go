package api

import "testing"

func TestParseGatewayWhitelistIPs(t *testing.T) {
	valid, invalid := parseGatewayWhitelistIPs(" 1.2.3.4, 8.8.8.8\n1.2.3.4; 9.9.9.9 , nope, 127.0.0.1 ")
	if len(valid) != 3 || valid[0] != "1.2.3.4" || valid[1] != "8.8.8.8" || valid[2] != "9.9.9.9" {
		t.Fatalf("valid = %#v", valid)
	}
	if len(invalid) != 2 || invalid[0] != "nope" || invalid[1] != "127.0.0.1" {
		t.Fatalf("invalid = %#v", invalid)
	}
}

func TestGatewayWhitelistAllowsBeforeBlockedASNAndUA(t *testing.T) {
	policy := gatewayPolicy{WhitelistIPs: map[string]struct{}{"203.0.113.10": {}}}
	if !gatewayWhitelistAllows(policy, "203.0.113.10") {
		t.Fatal("whitelisted ip should pass")
	}
	if gatewayWhitelistAllows(policy, "198.51.100.7") {
		t.Fatal("other ip should stay subject to gateway rules")
	}
}
