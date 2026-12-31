package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// ExitInfo is what we learn about the current egress IP from an IP-quality
// endpoint (by default IPPure's https://my.ippure.com/v1/info, fetched
// THROUGH the URnetwork device so it describes the provider exit, not the
// relay host).
//
// The exact IPPure response schema could not be verified from public docs,
// so parsing is deliberately tolerant: it looks for several plausible field
// names, at the top level or under a "data" envelope. If a field is absent
// it stays at its zero value and Known=false for that aspect; screening
// treats "unknown" as "not proven clean" rather than guessing.
type ExitInfo struct {
	IP               string
	IsResidential    bool
	ResidentialKnown bool
	FraudScore       float64 // 0-100, lower is cleaner (IPPure direction)
	FraudKnown       bool
	Blacklisted      bool
	BlacklistKnown   bool
	Raw              map[string]any `json:"-"`
}

// Clean reports whether the exit passes the screening bar:
// residential, fraud score at or below maxFraud, and no blacklist hit.
// Unknown fields fail the bar (fail-closed), except that a caller may relax
// via ScreenOptions.
type ScreenOptions struct {
	MaxFraudScore         float64 // default 20 (≈ purity >= 80; notes said ~95 purity is enough, do not chase 100)
	RequireResidential    bool
	AllowUnknownFraud     bool
	AllowUnknownResid     bool
	AllowUnknownBlacklist bool
}

func DefaultScreenOptions() ScreenOptions {
	return ScreenOptions{MaxFraudScore: 20, RequireResidential: true}
}

func (e ExitInfo) Clean(opts ScreenOptions) (bool, string) {
	if opts.RequireResidential {
		if !e.ResidentialKnown && !opts.AllowUnknownResid {
			return false, "residential status unknown"
		}
		if e.ResidentialKnown && !e.IsResidential {
			return false, "not residential"
		}
	}
	if !e.FraudKnown && !opts.AllowUnknownFraud {
		return false, "fraud score unknown"
	}
	if e.FraudKnown && e.FraudScore > opts.MaxFraudScore {
		return false, fmt.Sprintf("fraud score %.0f > %.0f", e.FraudScore, opts.MaxFraudScore)
	}
	if !e.BlacklistKnown && !opts.AllowUnknownBlacklist {
		return false, "blacklist status unknown"
	}
	if e.Blacklisted {
		return false, "blacklist hit"
	}
	return true, "ok"
}

// ParseExitInfo tolerantly extracts ExitInfo from an IP-quality JSON body.
func ParseExitInfo(body []byte) (ExitInfo, error) {
	var root map[string]any
	if err := json.Unmarshal(body, &root); err != nil {
		return ExitInfo{}, err
	}
	m := root
	if data, ok := root["data"].(map[string]any); ok {
		m = data
	}
	info := ExitInfo{Raw: root}

	for _, k := range []string{"ip", "query", "address", "exit_ip", "exitIp"} {
		if v, ok := m[k].(string); ok && v != "" {
			info.IP = v
			break
		}
	}
	for _, k := range []string{"isResidential", "is_residential", "residential"} {
		if v, ok := m[k].(bool); ok {
			info.IsResidential, info.ResidentialKnown = v, true
			break
		}
	}
	if !info.ResidentialKnown {
		for _, k := range []string{"usageType", "usage_type", "ipType", "ip_type", "type", "property", "asnType"} {
			if v, ok := m[k].(string); ok && v != "" {
				lv := strings.ToLower(v)
				info.ResidentialKnown = true
				info.IsResidential = strings.Contains(lv, "residential") || strings.Contains(lv, "住宅")
				break
			}
		}
	}
	for _, k := range []string{"fraudScore", "fraud_score", "riskScore", "risk_score", "score", "ippureScore"} {
		if v, ok := m[k].(float64); ok {
			info.FraudScore, info.FraudKnown = v, true
			break
		}
	}
	if !info.FraudKnown {
		// ipure.dev-style nested risk.purity (higher = cleaner): invert.
		if risk, ok := m["risk"].(map[string]any); ok {
			if v, ok := risk["purity"].(float64); ok {
				info.FraudScore, info.FraudKnown = 100-v, true
			}
		}
	}
	for _, k := range []string{"blacklisted", "isBlacklisted", "blacklist", "inBlacklist"} {
		if v, ok := m[k].(bool); ok {
			info.Blacklisted, info.BlacklistKnown = v, true
			break
		}
	}
	if !info.BlacklistKnown {
		if v, ok := m["blacklists"].([]any); ok {
			info.BlacklistKnown = true
			info.Blacklisted = len(v) > 0
		}
	}
	return info, nil
}
