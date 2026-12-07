package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"portfolio/internal/middleware"
	"portfolio/internal/service"
)

const testGeminiKey = "TEST_GEMINI_SECRET_KEY_NEVER_LEAK"

func TestAI_ChatSSEStreamingAndDone(t *testing.T) {
	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != testGeminiKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !strings.Contains(r.URL.Path, ":streamGenerateContent") || r.URL.Query().Get("alt") != "sse" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher := w.(http.Flusher)

		chunks := []string{
			`{"candidates":[{"content":{"parts":[{"text":"你好，"}]}}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"我是 Lyria♪"}]}}]}`,
		}
		for _, ch := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", ch)
			flusher.Flush()
		}
	}))
	defer mockGemini.Close()

	svc := service.NewAIService(service.AIServiceConfig{
		GeminiAPIKey:  testGeminiKey,
		GeminiBaseURL: mockGemini.URL,
		ChatTimeout:   5 * time.Second,
		HTTPClient:    mockGemini.Client(),
	})

	r := gin.New()
	NewAIHandler(svc, nil, nil).RegisterRoutes(r.Group("/api/v1"))

	// Test messages array format compatibility
	body := `{"messages":[{"role":"user","content":"介绍一下自己"}],"turnCount":1}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/chat", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", ct)
	}
	if got := w.Header().Get("X-Accel-Buffering"); got != "no" {
		t.Fatalf("expected X-Accel-Buffering=no, got %q", got)
	}

	out := w.Body.String()
	if !strings.Contains(out, `data: {"text":"你好，"}`) {
		t.Fatalf("missing first SSE chunk in: %s", out)
	}
	if !strings.Contains(out, `data: {"text":"我是 Lyria♪"}`) {
		t.Fatalf("missing second SSE chunk in: %s", out)
	}
	if !strings.Contains(out, "data: [DONE]\n\n") {
		t.Fatalf("missing [DONE] marker in: %s", out)
	}
}

func TestAI_ChatTimeoutCancelsUpstream(t *testing.T) {
	var upstreamCanceled atomic.Bool

	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
			upstreamCanceled.Store(true)
		case <-time.After(2 * time.Second):
		}
	}))
	defer mockGemini.Close()

	svc := service.NewAIService(service.AIServiceConfig{
		GeminiAPIKey:  testGeminiKey,
		GeminiBaseURL: mockGemini.URL,
		ChatTimeout:   80 * time.Millisecond,
		HTTPClient:    mockGemini.Client(),
	})

	r := gin.New()
	NewAIHandler(svc, nil, nil).RegisterRoutes(r.Group("/api/v1"))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/chat", strings.NewReader(`{"message":"hello"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	out := w.Body.String()
	if !strings.Contains(out, `"code":"TIMEOUT"`) {
		t.Fatalf("expected TIMEOUT SSE error, got: %s", out)
	}
	if strings.Contains(out, testGeminiKey) {
		t.Fatalf("SECURITY FAILURE: Gemini key leaked in SSE error: %s", out)
	}

	// Give mock server goroutine a brief moment to observe context cancellation
	deadline := time.Now().Add(300 * time.Millisecond)
	for time.Now().Before(deadline) {
		if upstreamCanceled.Load() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected upstream request context to be canceled on timeout")
}

func TestAI_ChatNotConfiguredReturns503(t *testing.T) {
	svc := service.NewAIService(service.AIServiceConfig{})
	r := gin.New()
	NewAIHandler(svc, nil, nil).RegisterRoutes(r.Group("/api/v1"))

	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/chat", strings.NewReader(`{"message":"hi"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d: %s", w.Code, w.Body.String())
	}
}

func TestAI_VisionPayloadTooLargeReturns413(t *testing.T) {
	svc := service.NewAIService(service.AIServiceConfig{GeminiAPIKey: testGeminiKey})
	r := gin.New()
	NewAIHandler(svc, nil, nil).RegisterRoutes(r.Group("/api/v1"))

	// Exceed 4MB body limit
	oversized := bytes.Repeat([]byte("A"), 4*1024*1024+1024)
	body := fmt.Sprintf(`{"image":"data:image/png;base64,%s","model":"gemini-vision"}`, string(oversized))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ai/vision", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", w.Code, w.Body.String())
	}
	var errResp middleware.ErrorResponse
	if err := json.Unmarshal(w.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal 413 error: %v", err)
	}
	if errResp.Error.Code != "PAYLOAD_TOO_LARGE" {
		t.Fatalf("expected PAYLOAD_TOO_LARGE, got %q", errResp.Error.Code)
	}
}

func TestAI_VisionModelRouting(t *testing.T) {
	mockGemini := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"candidates":[{"content":{"parts":[{"text":"这是一只抽象派猫猫"}]}}]}`))
	}))
	defer mockGemini.Close()

	mockDeepSeek := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"DeepSeek 觉得像一个 Bug"}}]}`))
	}))
	defer mockDeepSeek.Close()

	sampleImg := "data:image/png;base64,iVBORw0KGgo="

	// Case 1: Gemini configured, DeepSeek NOT configured
	svcNoDS := service.NewAIService(service.AIServiceConfig{
		GeminiAPIKey:    testGeminiKey,
		GeminiBaseURL:   mockGemini.URL,
		DeepSeekBaseURL: mockDeepSeek.URL,
		HTTPClient:      mockGemini.Client(),
	})
	r1 := gin.New()
	NewAIHandler(svcNoDS, nil, nil).RegisterRoutes(r1.Group("/api/v1"))

	// Default (empty model) routes to gemini-vision
	wGem := httptest.NewRecorder()
	r1.ServeHTTP(wGem, httptest.NewRequest(http.MethodPost, "/api/v1/ai/vision", strings.NewReader(`{"image":"`+sampleImg+`"}`)))
	if wGem.Code != http.StatusOK || !strings.Contains(wGem.Body.String(), "抽象派猫猫") {
		t.Fatalf("gemini-vision failed: status=%d body=%s", wGem.Code, wGem.Body.String())
	}

	// deepseek-v4-pro without key -> 503
	wDS503 := httptest.NewRecorder()
	r1.ServeHTTP(wDS503, httptest.NewRequest(http.MethodPost, "/api/v1/ai/vision", strings.NewReader(`{"image":"`+sampleImg+`","model":"deepseek-v4-pro"}`)))
	if wDS503.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when deepseek key missing, got %d: %s", wDS503.Code, wDS503.Body.String())
	}

	// Unknown model -> 400
	wBad := httptest.NewRecorder()
	r1.ServeHTTP(wBad, httptest.NewRequest(http.MethodPost, "/api/v1/ai/vision", strings.NewReader(`{"image":"`+sampleImg+`","model":"unknown-model"}`)))
	if wBad.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unknown model, got %d: %s", wBad.Code, wBad.Body.String())
	}

	// Case 2: DeepSeek configured -> routes to DeepSeek mock
	svcWithDS := service.NewAIService(service.AIServiceConfig{
		GeminiAPIKey:    testGeminiKey,
		DeepSeekAPIKey:  "TEST_DEEPSEEK_KEY",
		GeminiBaseURL:   mockGemini.URL,
		DeepSeekBaseURL: mockDeepSeek.URL,
		HTTPClient:      mockDeepSeek.Client(),
	})
	r2 := gin.New()
	NewAIHandler(svcWithDS, nil, nil).RegisterRoutes(r2.Group("/api/v1"))

	wDSOK := httptest.NewRecorder()
	r2.ServeHTTP(wDSOK, httptest.NewRequest(http.MethodPost, "/api/v1/ai/vision", strings.NewReader(`{"image":"`+sampleImg+`","model":"deepseek-v4-pro"}`)))
	if wDSOK.Code != http.StatusOK || !strings.Contains(wDSOK.Body.String(), "DeepSeek 觉得像一个 Bug") {
		t.Fatalf("deepseek-v4-pro routing failed: status=%d body=%s", wDSOK.Code, wDSOK.Body.String())
	}
}
