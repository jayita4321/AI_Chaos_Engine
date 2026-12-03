package main

import (
	"context"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

type ctxKey string

const rulesCtxKey ctxKey = "rules"

type Proxy struct {
	store *Store
	rp    *httputil.ReverseProxy
}

func NewProxy(store *Store, upstream *url.URL) *Proxy {
	p := &Proxy{store: store}
	p.rp = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(upstream)
			pr.Out.Host = upstream.Host
			pr.Out.Header.Del("Accept-Encoding") // keep bodies readable so we can tamper with them
		},
		FlushInterval:  -1, // flush every write: required for live SSE streams
		ModifyResponse: p.modifyResponse,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				return // client went away
			}
			log.Printf("upstream error: %v", err)
			http.Error(w, `{"error":{"message":"chaos engine could not reach upstream"}}`, http.StatusBadGateway)
		},
	}
	return p
}

func setCORS(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "*")
	h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	h.Set("Access-Control-Expose-Headers", "Retry-After, X-Chaos-Applied")
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setCORS(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Step 2 of the lifecycle: one Redis lookup. Fail open if Redis is down.
	rules, lookup, err := p.store.Get(r.Context())
	if err != nil {
		log.Printf("rule lookup failed (%v), forwarding untouched", err)
		rules = DefaultRules()
	}
	p.store.Count("total")

	if rules.RateLimit.Enabled && rand.Float64() < rules.RateLimit.Probability {
		p.rateLimit(w, r, rules.RateLimit)
		return
	}

	w.Header().Set("X-Chaos-Lookup-Us", fmt.Sprint(lookup.Microseconds()))
	ctx := context.WithValue(r.Context(), rulesCtxKey, rules)
	p.rp.ServeHTTP(w, r.WithContext(ctx))
}

// rateLimit spoofs an authentic OpenAI-style 429 without touching upstream.
func (p *Proxy) rateLimit(w http.ResponseWriter, r *http.Request, rl RateLimit) {
	retry := rl.RetryAfter
	if rl.Randomize {
		retry += rand.Intn(31) - 15
		if retry < 1 {
			retry = 1
		}
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Retry-After", fmt.Sprint(retry))
	h.Set("X-Chaos-Applied", "rate_limit")
	h.Set("x-ratelimit-limit-requests", "3")
	h.Set("x-ratelimit-remaining-requests", "0")
	h.Set("x-ratelimit-reset-requests", fmt.Sprintf("%ds", retry))
	w.WriteHeader(http.StatusTooManyRequests)
	fmt.Fprintf(w, `{"error":{"message":"Rate limit reached for requests. Please try again in %ds.","type":"requests","param":null,"code":"rate_limit_exceeded"}}`, retry)
	p.store.Record("rate_limited", r.URL.Path, fmt.Sprintf("429 Retry-After: %d", retry))
}

// modifyResponse decides, per response, whether to wrap the body.
func (p *Proxy) modifyResponse(resp *http.Response) error {
	rules, _ := resp.Request.Context().Value(rulesCtxKey).(Rules)
	path := resp.Request.URL.Path

	sab := rules.ByteSabotage.Enabled && rand.Float64() < rules.ByteSabotage.Probability
	warp := rules.TimeWarp.Enabled
	if !sab && !warp {
		p.store.Count("passed")
		return nil
	}

	var applied []string
	cfg := chaosCfg{}
	if sab {
		cfg.sabotage, cfg.mode = true, rules.ByteSabotage.Mode
		applied = append(applied, "byte_sabotage")
		p.store.Record("sabotaged", path, "mode="+rules.ByteSabotage.Mode)
	}
	if warp {
		cfg.warp = true
		cfg.delay = time.Duration(rules.TimeWarp.DelayMs) * time.Millisecond
		cfg.afterTokens = rules.TimeWarp.AfterTokens
		cfg.repeat = rules.TimeWarp.Repeat
		applied = append(applied, "time_warp")
		cfg.onStall = func() {
			p.store.Record("delayed", path, fmt.Sprintf("stalled %dms after %d tokens", rules.TimeWarp.DelayMs, rules.TimeWarp.AfterTokens))
		}
	}

	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
	resp.Header.Set("X-Chaos-Applied", strings.Join(applied, ","))
	sse := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")
	resp.Body = newChaosBody(resp.Request.Context(), resp.Body, sse, cfg)
	return nil
}
