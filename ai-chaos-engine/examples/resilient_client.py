"""A client that SURVIVES the Chaos Engine. Compare it with a naive client.

Handles: 429 + Retry-After (capped exponential backoff with jitter),
stalled streams (read timeout), and corrupted SSE chunks (skip, don't crash).
Run:  pip install requests && python resilient_client.py
"""
import json, random, time
import requests

URL = "http://localhost:8080/v1/chat/completions"
BODY = {"model": "gpt-4o-mini", "stream": True, "messages": [{"role": "user", "content": "Hi"}]}


def ask(max_attempts=5, read_timeout=5, max_wait=30):
    for attempt in range(max_attempts):
        try:
            r = requests.post(URL, json=BODY, stream=True, timeout=(3, read_timeout))
            if r.status_code == 429:
                hinted = float(r.headers.get("Retry-After", 1))
                backoff = min(max_wait, hinted, 2 ** attempt) + random.uniform(0, 1)
                print(f"429 on attempt {attempt + 1}, sleeping {backoff:.1f}s")
                time.sleep(backoff)
                continue
            r.raise_for_status()
            text, bad = [], 0
            for line in r.iter_lines():
                if not line.startswith(b"data:") or b"[DONE]" in line:
                    continue
                try:
                    text.append(json.loads(line[5:])["choices"][0]["delta"].get("content", ""))
                except (json.JSONDecodeError, KeyError):
                    bad += 1  # degrade gracefully instead of crashing
            print(f"got {len(text)} tokens, skipped {bad} corrupted chunks")
            return "".join(text)
        except (requests.ReadTimeout, requests.ConnectionError) as e:
            wait = min(max_wait, 2 ** attempt) + random.uniform(0, 1)
            print(f"{type(e).__name__} on attempt {attempt + 1}, retrying in {wait:.1f}s")
            time.sleep(wait)
    return "Sorry, the AI service is unavailable right now."  # fallback


if __name__ == "__main__":
    print(ask())
