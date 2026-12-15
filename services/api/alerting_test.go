package main

import (
	"math"
	"testing"
)

func TestAlertPolicyValidation(t *testing.T) {
	p := alertPolicy{Kind: "source_unavailable", Enabled: true, Threshold: 3, CooldownSeconds: 60, Channels: []string{"webhook:ops", "email:team"}}
	if !validAlertPolicy(p) {
		t.Fatal("valid policy rejected")
	}
	for _, mutate := range []func(*alertPolicy){
		func(p *alertPolicy) { p.Kind = "unknown" },
		func(p *alertPolicy) { p.Threshold = 1.5 },
		func(p *alertPolicy) { p.Threshold = math.NaN() },
		func(p *alertPolicy) { p.CooldownSeconds = 1 },
		func(p *alertPolicy) { p.Channels = []string{"webhook:https://example.org"} },
		func(p *alertPolicy) { p.Channels = []string{"email:ops", "email:ops"} },
	} {
		q := p
		mutate(&q)
		if validAlertPolicy(q) {
			t.Fatalf("invalid policy accepted: %+v", q)
		}
	}
}
