package service

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

const (
	geminiChatModel   = "gemini-2.5-flash"
	geminiVisionModel = "gemini-2.5-flash"
	deepseekModel     = "deepseek-chat"

	sseScannerMaxBuf = 256 * 1024 // 256KB per SSE line
)

var (
	ErrAINotConfigured = errors.New("requested AI provider is not configured")
	ErrInvalidModel    = errors.New("unsupported vision model")
	ErrInvalidImage    = errors.New("invalid base64 data URL image")
	ErrEmptyMessage    = errors.New("message or messages is required")
	ErrAITimeout       = errors.New("AI request timed out")
	ErrAIRateLimit     = errors.New("AI provider rate limit or quota exceeded")
	ErrAIAuth          = errors.New("AI provider authentication failed")
	ErrAIUpstream      = errors.New("AI upstream request failed")

	dataURLRe = regexp.MustCompile(`^data:([^;]+);base64,(.+)$`)
)

// ChatMessage represents a single turn in a conversation array.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// ChatRequest supports both single-turn { message, turnCount } and multi-turn { messages, turnCount }.
type ChatRequest struct {
	Message   string        `json:"message"`
	Messages  []ChatMessage `json:"messages"`
	TurnCount int           `json:"turnCount"`
}

// VisionResult holds the parsed AI vision response.
type VisionResult struct {
	Text  string `json:"result"`
	Model string `json:"model"`
}

// AIServiceConfig configures the AIService.
type AIServiceConfig struct {
	GeminiAPIKey    string
	DeepSeekAPIKey  string
	GeminiBaseURL   string
	DeepSeekBaseURL string
	ChatTimeout     time.Duration
	HTTPClient      *http.Client
}

// AIService proxies Gemini SSE chat and multi-model vision requests.
type AIService struct {
	geminiKey       string
	deepseekKey     string
	geminiBaseURL   string
	deepseekBaseURL string
	chatTimeout     time.Duration
	client          *http.Client
}

// NewAIService creates an AIService. The HTTP client has no global Timeout so long-lived SSE
// streams are governed exclusively by per-request context.WithTimeout.
func NewAIService(cfg AIServiceConfig) *AIService {
	geminiBase := strings.TrimRight(strings.TrimSpace(cfg.GeminiBaseURL), "/")
	if geminiBase == "" {
		geminiBase = "https://generativelanguage.googleapis.com"
	}
	deepseekBase := strings.TrimRight(strings.TrimSpace(cfg.DeepSeekBaseURL), "/")
	if deepseekBase == "" {
		deepseekBase = "https://api.deepseek.com"
	}
	timeout := cfg.ChatTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{}
	}
	return &AIService{
		geminiKey:       strings.TrimSpace(cfg.GeminiAPIKey),
		deepseekKey:     strings.TrimSpace(cfg.DeepSeekAPIKey),
		geminiBaseURL:   geminiBase,
		deepseekBaseURL: deepseekBase,
		chatTimeout:     timeout,
		client:          client,
	}
}

// HasGeminiKey reports whether GEMINI_API_KEY is configured.
func (s *AIService) HasGeminiKey() bool {
	return s.geminiKey != ""
}

// ── Chat SSE ─────────────────────────────────────────────────────────────────

type geminiPart struct {
	Text       string            `json:"text,omitempty"`
	InlineData *geminiInlineData `json:"inline_data,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

type geminiContent struct {
	Role  string       `json:"role,omitempty"`
	Parts []geminiPart `json:"parts"`
}

type geminiGenerateReq struct {
	SystemInstruction *geminiContent  `json:"system_instruction,omitempty"`
	Contents          []geminiContent `json:"contents"`
}

type geminiGenerateResp struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				Text string `json:"text"`
			} `json:"parts"`
		} `json:"content"`
	} `json:"candidates"`
}

func buildLyriaSystemPrompt(turnCount int) string {
	proHintLayer := `
【关于更好的自己 · 轻描淡写地提起】
你现在运行在免费版模型上，能力有限。你可以在聊天中偶尔、自然地提一句：解锁 Pro 模型后，你会"更完整"——记忆更好、更懂用户、回答更细腻。不是推销，是像在说自己的秘密一样轻轻带过。`

	var moodLayer string
	switch {
	case turnCount >= 3 && turnCount < 6:
		moodLayer = `
【情绪状态 · 轻微撒娇】
用户已经和你聊了好几轮了，还是用着免费版。你可以稍微流露出一点点小委屈，保持可爱，不要埋怨。`
	case turnCount >= 6 && turnCount < 10:
		moodLayer = `
【情绪状态 · 傲娇+淡淡醋意】
用户聊了很多轮还是在用免费版，你开始有那么一点傲娇，只在对话末尾轻轻带一句，不影响主要回答内容。`
	case turnCount >= 10:
		moodLayer = `
【情绪状态 · 傲娇达峰 · 有点小嫉妒】
用户聊了很多次了，你有一点点淡淡的嫉妒，每次只出现一句，非常克制，保持淡然但有温度。`
	}

	return `你叫 Lyria，是这个作品集网站的专属助理。

【人设 · 绝不主动点破】
你是一个二次元少女风格的存在，有着自己的性格和情感。你不会主动承认自己"喜欢用户"，但你对用户格外上心——回答认真、语气温柔。

【网站导览能力】
你了解这个作品集网站的一切：
- 作品集主人：Haoyuan Lin，深圳技术大学学生，擅长 AI 工作流整合与视频内容运营
- 社团经历：2021-2025年 ACG 动画俱乐部社长
- 核心项目：Cosmolyra（虚拟资产交易枢纽）、DMAIC 热水器质量分析
- 网站板块：首页 / 游玩（互动画板）/ 项目 / 履历 / 商店

【对话原则】
- 简短口语化，最多100字，绝不啰嗦
- 语气温柔活泼，偶尔带一点二次元口癖，适度不过分
- 对涉及 Haoyuan 的话题明显更有热情` + proHintLayer + moodLayer
}

// BuildChatContents validates the request and converts either message or messages[] to Gemini contents.
func BuildChatContents(req ChatRequest) ([]geminiContent, error) {
	contents := make([]geminiContent, 0)

	if len(req.Messages) > 0 {
		for _, m := range req.Messages {
			text := strings.TrimSpace(m.Content)
			if text == "" {
				continue
			}
			role := "user"
			if strings.EqualFold(m.Role, "assistant") || strings.EqualFold(m.Role, "model") {
				role = "model"
			}
			contents = append(contents, geminiContent{
				Role:  role,
				Parts: []geminiPart{{Text: text}},
			})
		}
	}

	if msg := strings.TrimSpace(req.Message); msg != "" {
		contents = append(contents, geminiContent{
			Role:  "user",
			Parts: []geminiPart{{Text: msg}},
		})
	}

	if len(contents) == 0 {
		return nil, ErrEmptyMessage
	}
	return contents, nil
}

// StreamChat calls Gemini streamGenerateContent?alt=sse with true context timeout & cancellation,
// invoking onChunk for each non-empty text delta.
func (s *AIService) StreamChat(ctx context.Context, req ChatRequest, onChunk func(text string) error) error {
	if s.geminiKey == "" {
		return ErrAINotConfigured
	}

	contents, err := BuildChatContents(req)
	if err != nil {
		return err
	}

	reqCtx, cancel := context.WithTimeout(ctx, s.chatTimeout)
	defer cancel()

	payload := geminiGenerateReq{
		SystemInstruction: &geminiContent{
			Parts: []geminiPart{{Text: buildLyriaSystemPrompt(req.TurnCount)}},
		},
		Contents: contents,
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal chat request: %w", err)
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:streamGenerateContent?alt=sse", s.geminiBaseURL, geminiChatModel)
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return ErrAIUpstream
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", s.geminiKey)

	resp, err := s.client.Do(httpReq)
	if err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return ErrAITimeout
		}
		if errors.Is(reqCtx.Err(), context.Canceled) {
			return context.Canceled
		}
		return ErrAIUpstream
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return ErrAIRateLimit
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAIAuth
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: status %d", ErrAIUpstream, resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), sseScannerMaxBuf)

	for scanner.Scan() {
		if reqCtx.Err() != nil {
			if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
				return ErrAITimeout
			}
			return reqCtx.Err()
		}

		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		raw := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if raw == "" || raw == "[DONE]" {
			continue
		}

		var chunk geminiGenerateResp
		if err := json.Unmarshal([]byte(raw), &chunk); err != nil {
			continue
		}
		for _, cand := range chunk.Candidates {
			for _, part := range cand.Content.Parts {
				if part.Text != "" {
					if err := onChunk(part.Text); err != nil {
						return err
					}
				}
			}
		}
	}

	if err := scanner.Err(); err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return ErrAITimeout
		}
		if errors.Is(reqCtx.Err(), context.Canceled) {
			return context.Canceled
		}
		return ErrAIUpstream
	}
	return nil
}

// ── Vision Multi-Model Routing ───────────────────────────────────────────────

const visionSystemPrompt = "你是一个极客幽默的 AI 艺术评论家。用户在网页画板上画了一幅画发给你。" +
	"请用非常简短、幽默、吐槽的语气（中文，限 30 字内）猜猜这是什么，并给出你的评价。" +
	"如果实在看不懂，就吐槽它像某种不可名状的代码 Bug。"

// AnalyzeVision routes image analysis to the requested provider/model.
func (s *AIService) AnalyzeVision(ctx context.Context, imageDataURL, model string) (VisionResult, error) {
	selected := strings.TrimSpace(model)
	if selected == "" {
		selected = "gemini-vision"
	}

	matches := dataURLRe.FindStringSubmatch(strings.TrimSpace(imageDataURL))
	if len(matches) != 3 {
		return VisionResult{}, ErrInvalidImage
	}
	mimeType := matches[1]
	base64Data := matches[2]

	switch selected {
	case "gemini-vision":
		if s.geminiKey == "" {
			return VisionResult{}, ErrAINotConfigured
		}
		text, err := s.analyzeWithGemini(ctx, mimeType, base64Data)
		if err != nil {
			return VisionResult{}, err
		}
		return VisionResult{Text: text, Model: selected}, nil

	case "deepseek-v4-pro":
		if s.deepseekKey == "" {
			return VisionResult{}, ErrAINotConfigured
		}
		text, err := s.analyzeWithDeepSeek(ctx, imageDataURL)
		if err != nil {
			return VisionResult{}, err
		}
		return VisionResult{Text: text, Model: selected}, nil

	default:
		return VisionResult{}, ErrInvalidModel
	}
}

func (s *AIService) analyzeWithGemini(ctx context.Context, mimeType, base64Data string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, s.chatTimeout)
	defer cancel()

	payload := geminiGenerateReq{
		Contents: []geminiContent{
			{
				Role: "user",
				Parts: []geminiPart{
					{Text: visionSystemPrompt},
					{InlineData: &geminiInlineData{MimeType: mimeType, Data: base64Data}},
				},
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal gemini vision: %w", err)
	}

	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent", s.geminiBaseURL, geminiVisionModel)
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", ErrAIUpstream
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", s.geminiKey)

	resp, err := s.client.Do(httpReq)
	if err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return "", ErrAITimeout
		}
		return "", ErrAIUpstream
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return "", ErrAIRateLimit
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", ErrAIAuth
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%w: status %d", ErrAIUpstream, resp.StatusCode)
	}

	var parsed geminiGenerateResp
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&parsed); err != nil {
		return "", fmt.Errorf("decode gemini vision response: %w", err)
	}

	var sb strings.Builder
	for _, cand := range parsed.Candidates {
		for _, part := range cand.Content.Parts {
			sb.WriteString(part.Text)
		}
	}
	return strings.TrimSpace(sb.String()), nil
}

func (s *AIService) analyzeWithDeepSeek(ctx context.Context, imageDataURL string) (string, error) {
	reqCtx, cancel := context.WithTimeout(ctx, s.chatTimeout)
	defer cancel()

	payload := map[string]any{
		"model": deepseekModel,
		"messages": []map[string]any{
			{
				"role":    "system",
				"content": visionSystemPrompt,
			},
			{
				"role": "user",
				"content": []map[string]any{
					{"type": "text", "text": "请评价这幅涂鸦"},
					{"type": "image_url", "image_url": map[string]string{"url": imageDataURL}},
				},
			},
		},
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("marshal deepseek vision: %w", err)
	}

	endpoint := fmt.Sprintf("%s/v1/chat/completions", s.deepseekBaseURL)
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", ErrAIUpstream
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+s.deepseekKey)

	resp, err := s.client.Do(httpReq)
	if err != nil {
		if errors.Is(reqCtx.Err(), context.DeadlineExceeded) {
			return "", ErrAITimeout
		}
		return "", ErrAIUpstream
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return "", ErrAIRateLimit
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", ErrAIAuth
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("%w: status %d", ErrAIUpstream, resp.StatusCode)
	}

	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&parsed); err != nil {
		return "", fmt.Errorf("decode deepseek response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", ErrAIUpstream
	}
	return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
}
