package main

import (
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

// A tiny OpenAI-compatible upstream so the demo works with no API key.
// Set UPSTREAM_URL=https://api.openai.com to use the real thing.

const mockAnswer = "Retries with exponential backoff and jitter keep clients healthy when an upstream API starts failing under load."

func runMock(addr string) {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", mockChat)
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"object": "list", "data": []map[string]string{{"id": "gpt-4o-mini", "object": "model"}}})
	})
	log.Printf("mock upstream listening on %s", addr)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatal(err)
	}
}

func mockChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Stream bool `json:"stream"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	words := strings.Fields(mockAnswer)

	if !req.Stream {
		writeJSON(w, 200, map[string]any{
			"id": "chatcmpl-mock", "object": "chat.completion", "created": time.Now().Unix(), "model": "gpt-4o-mini",
			"choices": []map[string]any{{"index": 0, "finish_reason": "stop",
				"message": map[string]string{"role": "assistant", "content": mockAnswer}}},
		})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	fl, _ := w.(http.Flusher)
	send := func(content string, finish any) {
		delta := map[string]string{}
		if content != "" {
			delta["content"] = content
		}
		b, _ := json.Marshal(map[string]any{
			"id": "chatcmpl-mock", "object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "gpt-4o-mini",
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}},
		})
		w.Write([]byte("data: " + string(b) + "\n\n"))
		if fl != nil {
			fl.Flush()
		}
	}
	for i, word := range words {
		if i > 0 {
			word = " " + word
		}
		send(word, nil)
		time.Sleep(90 * time.Millisecond)
	}
	send("", "stop")
	w.Write([]byte("data: [DONE]\n\n"))
	if fl != nil {
		fl.Flush()
	}
}
