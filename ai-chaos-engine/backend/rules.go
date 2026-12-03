package main

// Rules is the full chaos configuration. It is stored as one JSON blob in
// Redis so the proxy can read every active rule with a single round trip.

type ByteSabotage struct {
	Enabled     bool    `json:"enabled"`
	Mode        string  `json:"mode"`        // strip_brackets | garbage | both
	Probability float64 `json:"probability"` // chance a response is sabotaged (0..1)
}

type TimeWarp struct {
	Enabled     bool `json:"enabled"`
	DelayMs     int  `json:"delay_ms"`     // how long each stall lasts
	AfterTokens int  `json:"after_tokens"` // tokens delivered instantly before the stall
	Repeat      bool `json:"repeat"`       // stall before every later token instead of once
}

type RateLimit struct {
	Enabled     bool    `json:"enabled"`
	Probability float64 `json:"probability"` // chance a request is rejected (0..1)
	RetryAfter  int     `json:"retry_after"` // base Retry-After seconds
	Randomize   bool    `json:"randomize"`   // jitter Retry-After by +/-15s
}

type Rules struct {
	ByteSabotage ByteSabotage `json:"byte_sabotage"`
	TimeWarp     TimeWarp     `json:"time_warp"`
	RateLimit    RateLimit    `json:"rate_limit"`
}

func DefaultRules() Rules {
	return Rules{
		ByteSabotage: ByteSabotage{Mode: "strip_brackets", Probability: 1},
		TimeWarp:     TimeWarp{DelayMs: 15000, AfterTokens: 1},
		RateLimit:    RateLimit{Probability: 1, RetryAfter: 45, Randomize: true},
	}
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// Sanitize keeps user-supplied values inside safe bounds.
func (r *Rules) Sanitize() {
	switch r.ByteSabotage.Mode {
	case "strip_brackets", "garbage", "both":
	default:
		r.ByteSabotage.Mode = "strip_brackets"
	}
	r.ByteSabotage.Probability = clamp(r.ByteSabotage.Probability, 0, 1)
	r.TimeWarp.DelayMs = int(clamp(float64(r.TimeWarp.DelayMs), 0, 120000))
	r.TimeWarp.AfterTokens = int(clamp(float64(r.TimeWarp.AfterTokens), 0, 1000))
	r.RateLimit.Probability = clamp(r.RateLimit.Probability, 0, 1)
	r.RateLimit.RetryAfter = int(clamp(float64(r.RateLimit.RetryAfter), 1, 3600))
}
