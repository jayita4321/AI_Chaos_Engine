# AI Chaos Engine

A local fault-injection proxy for LLM APIs. Point your app at it instead of OpenAI, flip a switch on the dashboard, and find out whether your app recovers or crashes when the AI API misbehaves.

```
 Your app ──▶ Chaos Engine (Go, :8080) ──▶ OpenAI / Anthropic (or built-in mock)
                  │  1 Redis GET per request
                  ▼
            Redis (rules, counters, events) ◀── Admin API (:8081) ◀── React dashboard (:5173)
```

## Quick start (about 2 minutes, no API key needed)

```bash
docker compose up --build        # Redis + proxy + dashboard, with a built-in mock LLM upstream
# open http://localhost:5173
```

Without Docker:

```bash
redis-server &
cd backend && go run .           # proxy :8080, admin :8081, mock upstream :9000
cd dashboard && npm install && npm run dev
```

To use the real API: `UPSTREAM_URL=https://api.openai.com go run .` and send your own `Authorization` header. The proxy forwards it untouched.

Your app only needs its base URL changed to `http://localhost:8080/v1`.

## The four features

| Feature | What it does | Where |
|---|---|---|
| Byte-stream sabotage | Streams the real response but strips a closing `}` or injects junk into each SSE event | `chaos.go` |
| Time-warp | Delivers N tokens instantly, then stalls (once, or before every token) | `chaos.go` |
| Rate-limit mimicry | Returns OpenAI-style `429` with `Retry-After` (optionally jittered) without calling upstream | `proxy.go` |
| Hot-reload rules | Dashboard writes rules to Redis; the very next request uses them, no restart, no dropped connections | `store.go`, `admin.go` |

Responses tell you what happened: `X-Chaos-Applied: byte_sabotage,time_warp` (or `rate_limit`).

## How it works

1. **Lookup**: every request does one Redis `GET chaos:rules` (hard 50 ms cap). The measured latency is shown live on the dashboard. Locally it is roughly 0.1 ms. If Redis is down the proxy **fails open** and forwards traffic untouched, so the tool can never become the outage.
2. **Decision**: if the rate-limit rule fires, the proxy answers `429` itself. Otherwise it reverse-proxies to the upstream.
3. **Stream tampering**: the upstream body is wrapped in an `io.Pipe`. A goroutine reads it one SSE line at a time, applies the stall and/or corruption, and writes to the pipe. `ReverseProxy` runs with `FlushInterval: -1`, so each event reaches the client immediately. Memory stays constant however long the answer is.
4. **Cancellation**: stalls use `select` on a timer and the request context, so if the client disconnects mid-stall the goroutine exits immediately.

## Admin API

| Method | Path | Purpose |
|---|---|---|
| GET / PUT | `/api/rules` | Read or replace the rule set (values are clamped to safe ranges) |
| GET | `/api/stats` | Counters plus rule-lookup latency (last, p50, p95, max in µs) |
| GET | `/api/events` | Last 30 chaos events |
| POST | `/api/reset` | Clear counters and events, restore defaults |

## Load testing

```bash
pip install -r loadtest/requirements.txt
locust -f loadtest/locustfile.py --host http://localhost:8080
```

Open http://localhost:8089 and run 100 users while toggling faults live. The failure table shows 429s, corrupted streams and read timeouts reaching the client.

## Demo script (3 minutes)

1. Open the dashboard and send a request in the test client. It streams cleanly. Point at the µs lookup time.
2. Turn on **Byte-stream sabotage** and send again. The parse-error counter goes up and the verdict turns red.
3. Turn it off, turn on **Time-warp** (stall 15 s) with a 5 s client timeout. Show the client giving up instead of freezing.
4. Turn on **Rate-limit mimicry**. Show the 429 and `Retry-After`.
5. Run `python examples/resilient_client.py` and show it backing off, skipping bad chunks and falling back gracefully.
6. Start a Locust run and flip toggles mid-test to show hot reload under load.

## Interview prep

**Why Redis instead of PostgreSQL/MySQL?** The rule check sits on the hot path of every request, so it has to cost almost nothing. Redis keeps rules in memory and one `GET` takes well under a millisecond locally, which the dashboard measures. A disk-backed SQL query adds more latency and more moving parts. I also store all rules as one JSON value so there is exactly one round trip.

**How do you tamper with streams without loading them into RAM?** I never buffer the response. A goroutine reads small chunks through a `bufio.Reader`, edits each SSE event, and writes into an `io.Pipe`, and the reverse proxy flushes every write. Memory is bounded by one line.

**What happens if Redis dies?** The lookup times out after 50 ms, the proxy logs it and forwards the request unchanged (fail open). A testing tool should never take your dev environment down.

**How does a stall avoid leaking goroutines?** The wait is a `select` over a timer and `ctx.Done()`. A client disconnect cancels the context and the goroutine returns.

**What did you learn?** The happy path is easy. Production failures live in slow, partial and malformed responses. Building this made me add timeouts, capped exponential backoff with jitter, tolerant parsing and fallbacks to my own clients (see `examples/resilient_client.py`).

**What would you add next?** Per-route and per-API-key rules, scenario scripts ("fail 20% for 60 s"), Prometheus metrics, auth on the admin API, and Redis pub/sub so many proxy instances share state.

## Resume bullets

- Built a Go reverse proxy that injects realistic LLM-API faults (HTTP 429 with `Retry-After`, mid-stream token stalls, corrupted SSE chunks) to test client resilience, with constant memory use via `io.Pipe` streaming.
- Implemented hot-reloadable chaos rules in Redis, applied to the next request in about 0.1 ms median lookup time with fail-open behavior, controlled from a React dashboard.
- Load-tested with Locust and shipped a reference client using capped exponential backoff with jitter, read timeouts and tolerant stream parsing.

## Notes and limits

- The admin API has no authentication. Run it on localhost only.
- In `garbage` mode some injected junk lands inside a JSON string and still parses. That is realistic, and `strip_brackets` breaks parsing every time.
- Verified locally: all four features end to end against live Redis (corrupted streams, a 2 s stall after the first token, 429s with jittered `Retry-After`, toggle applied on the next request). Docker files and Locust script were not run in the build environment.
