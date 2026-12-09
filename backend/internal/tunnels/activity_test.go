package tunnels

import (
	"testing"
	"time"
)

func activityRegistry(t *testing.T, threshold int64, start time.Time) (*Registry, *time.Time) {
	t.Helper()
	clock := start
	registry := NewRegistry()
	registry.now = func() time.Time { return clock }
	registry.Open(ActiveTunnel{ID: "tun_1", Subdomain: "one", UserID: "user_a", SessionID: "ses_1", ActiveThresholdBytes: threshold})
	return registry, &clock
}

func at(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

func TestActivityMinuteAboveThresholdCountsSixtySeconds(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:05Z"))
	registry.RecordTraffic("tun_1", 600, 401)
	*clock = at("2026-12-09T10:01:00Z")
	got := registry.DrainTunnelDeltas(false)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got != (DailyTraffic{RequestsTotal: 1, RequestBytes: 600, ResponseBytes: 401, ActiveSeconds: 60}) {
		t.Fatalf("delta=%#v", got)
	}
}

func TestActivityMinuteAtThresholdIsNotActive(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:05Z"))
	registry.RecordTraffic("tun_1", 500, 500)
	*clock = at("2026-12-09T10:01:00Z")
	got := registry.DrainTunnelDeltas(false)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got != (DailyTraffic{RequestsTotal: 1, RequestBytes: 500, ResponseBytes: 500, ActiveSeconds: 0}) {
		t.Fatalf("delta=%#v", got)
	}
}

func TestActivityBytesSumAcrossRequestsInSameMinute(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:01Z"))
	registry.RecordTraffic("tun_1", 0, 400)
	*clock = at("2026-12-09T10:00:20Z")
	registry.RecordTraffic("tun_1", 0, 400)
	*clock = at("2026-12-09T10:00:59Z")
	registry.RecordTraffic("tun_1", 0, 400)
	*clock = at("2026-12-09T10:01:00Z")
	got := registry.DrainTunnelDeltas(false)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got.ActiveSeconds != 60 || got.RequestsTotal != 3 || got.ResponseBytes != 1200 {
		t.Fatalf("delta=%#v", got)
	}
}

func TestActivityDrainDoesNotFinalizeCurrentMinute(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:10Z"))
	registry.RecordTraffic("tun_1", 2000, 0)
	*clock = at("2026-12-09T10:00:30Z")
	key := TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}
	first := registry.DrainTunnelDeltas(false)[key]
	if first.RequestBytes != 2000 || first.ActiveSeconds != 0 {
		t.Fatalf("first=%#v", first)
	}
	*clock = at("2026-12-09T10:01:00Z")
	second := registry.DrainTunnelDeltas(false)[key]
	if second != (DailyTraffic{ActiveSeconds: 60}) {
		t.Fatalf("second=%#v", second)
	}
}

func TestActivityShutdownDrainFinalizesCurrentMinute(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:10Z"))
	registry.RecordTraffic("tun_1", 2000, 0)
	*clock = at("2026-12-09T10:00:30Z")
	got := registry.DrainTunnelDeltas(true)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got.ActiveSeconds != 60 {
		t.Fatalf("delta=%#v", got)
	}
}

func TestActivityMinuteBeforeMidnightCreditedToPreviousDay(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T23:59:30Z"))
	registry.RecordTraffic("tun_1", 2000, 0)
	*clock = at("2026-12-10T00:00:10Z")
	deltas := registry.DrainTunnelDeltas(false)
	if got := deltas[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]; got.ActiveSeconds != 60 {
		t.Fatalf("previous day=%#v", got)
	}
	if got := deltas[TunnelDay{TunnelID: "tun_1", Day: "2026-12-10"}]; got.ActiveSeconds != 0 {
		t.Fatalf("next day=%#v", got)
	}
}

func TestActivityClosedTunnelStillDrains(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:10Z"))
	registry.RecordTraffic("tun_1", 2000, 0)
	registry.CloseSession("ses_1")
	*clock = at("2026-12-09T10:01:00Z")
	got := registry.DrainTunnelDeltas(false)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got.ActiveSeconds != 60 || got.RequestBytes != 2000 {
		t.Fatalf("delta=%#v", got)
	}
}

func TestActivityThresholdChangeAppliesToNextMinute(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:10Z"))
	registry.RecordTraffic("tun_1", 1500, 0)
	*clock = at("2026-12-09T10:00:20Z")
	registry.SetThreshold("tun_1", 2000)
	*clock = at("2026-12-09T10:01:00Z")
	got := registry.DrainTunnelDeltas(false)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got.ActiveSeconds != 0 || got.RequestBytes != 1500 {
		t.Fatalf("delta=%#v", got)
	}
	if tunnel, _ := registry.Get("one"); tunnel.ActiveThresholdBytes != 2000 {
		t.Fatalf("open tunnel threshold=%d", tunnel.ActiveThresholdBytes)
	}
}

func TestActivityZeroThresholdUsesDefault(t *testing.T) {
	registry, clock := activityRegistry(t, 0, at("2026-12-09T10:00:10Z"))
	registry.RecordTraffic("tun_1", DefaultActiveThresholdBytes, 0)
	*clock = at("2026-12-09T10:01:10Z")
	registry.RecordTraffic("tun_1", DefaultActiveThresholdBytes+1, 0)
	*clock = at("2026-12-09T10:02:00Z")
	got := registry.DrainTunnelDeltas(false)[TunnelDay{TunnelID: "tun_1", Day: "2026-12-09"}]
	if got.ActiveSeconds != 60 {
		t.Fatalf("delta=%#v", got)
	}
}

func TestActivityDrainRemovesIdleEntries(t *testing.T) {
	registry, clock := activityRegistry(t, 1000, at("2026-12-09T10:00:10Z"))
	registry.RecordTraffic("tun_1", 2000, 0)
	*clock = at("2026-12-09T10:01:00Z")
	if len(registry.DrainTunnelDeltas(false)) != 1 {
		t.Fatal("first drain returned nothing")
	}
	if got := registry.DrainTunnelDeltas(false); len(got) != 0 {
		t.Fatalf("second drain=%#v", got)
	}
	if len(registry.stats) != 0 {
		t.Fatalf("idle stats entries kept: %d", len(registry.stats))
	}
}
