//go:build integration

package isolation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

const agentCardPath = "/.well-known/agent-card.json"

// newExternalServices starts what the server talks to outside, and returns its
// address: an OpenAI-compatible provider and the card of an agent. The provider
// finds every text equally similar, so only tenancy decides what a semantic
// search returns, and answers a prompt with the prompt, so a document that gets
// into a summary is in the answer.
//
// received gets every request that carries something of B: its secret, its text
// or its address.
func newExternalServices(t *testing.T, received *externalRequests) string {
	t.Helper()
	mux := http.NewServeMux()
	answer := func(w http.ResponseWriter, body any) {
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(body); err != nil {
			t.Errorf("external services: %v", err)
		}
	}
	mux.HandleFunc("GET /models", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, object{"data": []object{{"id": "isolation-model"}}})
	})
	mux.HandleFunc("POST /embeddings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data := make([]object, len(req.Input))
		for i := range data {
			data[i] = object{"index": i, "embedding": constantVector()}
		}
		answer(w, object{"data": data})
	})
	mux.HandleFunc("POST /chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var content string
		for _, message := range req.Messages {
			content += message.Content
		}
		answer(w, object{"choices": []object{{
			"message": object{"role": "assistant", "content": content}, "finish_reason": "stop",
		}}})
	})
	mux.HandleFunc("GET "+agentCardPath, func(w http.ResponseWriter, r *http.Request) {
		answer(w, agentCard("http://"+r.Host, "isolation"))
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("external services: %v", err)
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		received.add(fmt.Sprintf("%s %s %v %s", r.Method, r.URL, r.Header, body))
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// agentCard returns the card of an agent of the external services. Its address
// names the agent.
func agentCard(externalURL, agent string) object {
	return object{
		"name": agent, "description": "An agent", "version": "1.0.0",
		"supportedInterfaces": []object{{
			"url": externalURL + "/" + agent, "protocolBinding": "JSONRPC", "protocolVersion": "0.3",
		}},
		"capabilities": object{}, "defaultInputModes": []string{"text"}, "defaultOutputModes": []string{"text"},
		"skills": []object{{"id": "echo", "name": "Echo", "description": "Echo", "tags": []string{"echo"}}},
	}
}

// vectorNear returns a vector close to constantVector, and the closer the lower n.
func vectorNear(n int) []float32 {
	v := constantVector()
	v[0] += float32(n+1) * 0.01
	return v
}

func constantVector() []float32 {
	v := make([]float32, 1024)
	for i := range v {
		v[i] = 0.03125 // unit length
	}
	return v
}

// externalRequests are the requests of the server that carry something of B.
type externalRequests struct {
	mu    sync.Mutex
	fromB []string
}

func (e *externalRequests) add(r string) {
	if isFromB(r) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.fromB = append(e.fromB, r)
	}
}

// take returns the requests since the last call.
func (e *externalRequests) take() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	taken := e.fromB
	e.fromB = nil
	return taken
}
