"""Load test through the Chaos Engine.

Run:  locust -f locustfile.py --host http://localhost:8080
Then open http://localhost:8089, try 100 users, and flip faults on the dashboard
while the test is running. Failures in the table ARE the chaos reaching the client.
"""
import json
from locust import HttpUser, task, between

BODY = {"model": "gpt-4o-mini", "stream": True,
        "messages": [{"role": "user", "content": "Explain exponential backoff in one line."}]}
HEADERS = {"Authorization": "Bearer demo"}


class LLMClient(HttpUser):
    wait_time = between(0.5, 1.5)

    @task(4)
    def stream_chat(self):
        with self.client.post("/v1/chat/completions", json=BODY, headers=HEADERS,
                              stream=True, timeout=10, catch_response=True,
                              name="chat (streaming)") as r:
            if r.status_code == 429:
                r.failure(f"429 rate limited (Retry-After {r.headers.get('Retry-After')})")
                return
            try:
                for line in r.iter_lines():
                    if line.startswith(b"data:") and b"[DONE]" not in line:
                        json.loads(line[5:])  # raises on corrupted chunks
                r.success()
            except json.JSONDecodeError:
                r.failure("malformed JSON in stream")
            except Exception as e:  # read timeouts from time-warp land here
                r.failure(f"stream error: {type(e).__name__}")

    @task(1)
    def list_models(self):
        self.client.get("/v1/models", headers=HEADERS, name="models")
