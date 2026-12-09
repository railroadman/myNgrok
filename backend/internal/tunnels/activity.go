package tunnels

import "time"

const (
	DefaultActiveThresholdBytes int64 = 1 << 20
	MaxActiveThresholdBytes     int64 = 32 << 30
)

// DailyTraffic is one tunnel's traffic and active time for one UTC day.
type DailyTraffic struct {
	RequestsTotal, RequestBytes, ResponseBytes uint64
	ActiveSeconds                              int64
}

// TunnelDay keys daily deltas; Day is a UTC date formatted as 2006-01-02.
type TunnelDay struct{ TunnelID, Day string }

// tunnelActivity holds the bytes of the current wall-clock minute and the
// daily deltas not yet drained. It outlives the routing entry so a tunnel
// closed mid-minute is still finalized.
type tunnelActivity struct {
	minute      int64
	minuteBytes uint64
	threshold   int64
	pending     map[string]*DailyTraffic
}

func normalizeThreshold(bytes int64) int64 {
	if bytes <= 0 {
		return DefaultActiveThresholdBytes
	}
	return bytes
}

func dayOfMinute(minute int64) string {
	return time.Unix(minute*60, 0).UTC().Format("2006-01-02")
}

func (a *tunnelActivity) day(day string) *DailyTraffic {
	traffic := a.pending[day]
	if traffic == nil {
		traffic = &DailyTraffic{}
		a.pending[day] = traffic
	}
	return traffic
}

// finalize credits the stored minute as active when its bytes exceed the
// threshold in effect now.
func (a *tunnelActivity) finalize() {
	if a.minuteBytes > uint64(a.threshold) {
		a.day(dayOfMinute(a.minute)).ActiveSeconds += 60
	}
	a.minuteBytes = 0
}

// recordActivity must be called with r.mu held.
func (r *Registry) recordActivity(tunnelID string, threshold, requestBytes, responseBytes int64) {
	minute := r.now().Unix() / 60
	activity := r.stats[tunnelID]
	if activity == nil {
		activity = &tunnelActivity{minute: minute, threshold: normalizeThreshold(threshold), pending: make(map[string]*DailyTraffic)}
		r.stats[tunnelID] = activity
	}
	if activity.minute != minute {
		activity.finalize()
		activity.minute = minute
	}
	day := activity.day(dayOfMinute(minute))
	day.RequestsTotal++
	if requestBytes > 0 {
		day.RequestBytes += uint64(requestBytes)
		activity.minuteBytes += uint64(requestBytes)
	}
	if responseBytes > 0 {
		day.ResponseBytes += uint64(responseBytes)
		activity.minuteBytes += uint64(responseBytes)
	}
}

// DrainTunnelDeltas returns per-tunnel daily deltas accumulated since the last
// drain. Minutes that have ended are finalized first; the running minute is
// finalized only when finalizeCurrent is set (shutdown).
func (r *Registry) DrainTunnelDeltas(finalizeCurrent bool) map[TunnelDay]DailyTraffic {
	r.mu.Lock()
	defer r.mu.Unlock()
	minute := r.now().Unix() / 60
	drained := make(map[TunnelDay]DailyTraffic)
	for tunnelID, activity := range r.stats {
		if activity.minuteBytes > 0 && (activity.minute < minute || finalizeCurrent) {
			activity.finalize()
		}
		for day, traffic := range activity.pending {
			if *traffic != (DailyTraffic{}) {
				drained[TunnelDay{TunnelID: tunnelID, Day: day}] = *traffic
			}
		}
		activity.pending = make(map[string]*DailyTraffic)
		if activity.minuteBytes == 0 {
			delete(r.stats, tunnelID)
		}
	}
	return drained
}

// SetThreshold changes a tunnel's active threshold. Minutes finalized after the
// call use the new value.
func (r *Registry) SetThreshold(tunnelID string, bytes int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if activity := r.stats[tunnelID]; activity != nil {
		activity.threshold = normalizeThreshold(bytes)
	}
	if subdomain, ok := r.byID[tunnelID]; ok {
		tunnel := r.bySubdomain[subdomain]
		tunnel.ActiveThresholdBytes = bytes
		r.bySubdomain[subdomain] = tunnel
	}
}
