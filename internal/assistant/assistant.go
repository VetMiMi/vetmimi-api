// Package assistant is the Gemini client and the publishing portal's AI
// helper: Suggest drafts a post's social versions, or translates its website
// version. Nothing is saved; the editor accepts it in the portal.
package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/VetMiMi/vetmimi-api/internal/apperr"
	"github.com/VetMiMi/vetmimi-api/internal/config"
)

type Client struct {
	APIKey string // empty: the assistant is off
	Model  string
	URL    string
	HTTP   *http.Client // nil: a client with a 90-second timeout
	Log    *slog.Logger
}

// Turn is one message of a conversation; Role is user or model.
type Turn struct {
	Role string
	Text string
}

// Question is one generateContent request. A nil Schema accepts any JSON.
type Question struct {
	System    string
	Turns     []Turn
	Schema    map[string]any
	MaxTokens int
}

type part struct {
	Text string `json:"text"`
}

type contentParts struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

// answer is the part of a generateContent answer the assistant reads.
type answer struct {
	Candidates []struct {
		Content      contentParts `json:"content"`
		FinishReason string       `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		PromptTokenCount     int `json:"promptTokenCount"`
		CandidatesTokenCount int `json:"candidatesTokenCount"`
	} `json:"usageMetadata"`
	Error struct {
		Status string `json:"status"`
	} `json:"error"`
}

var (
	errOff = apperr.New(apperr.FeatureUnavailable,
		"The AI assistant is off: GEMINI_API_KEY is empty on the server.")
	errFailed = apperr.New(apperr.AIFailed, "The AI assistant gave no usable answer; try again.")
	errQuota  = apperr.New(apperr.AIQuota, "The AI assistant has used its free allowance for now; try again later.")
)

func New(cfg config.Config, log *slog.Logger) *Client {
	return &Client{
		APIKey: cfg.GeminiAPIKey,
		Model:  cfg.GeminiModel,
		URL:    "https://generativelanguage.googleapis.com",
		Log:    log,
	}
}

func (client *Client) Enabled() bool {
	return client != nil && client.APIKey != ""
}

// Ask sends one generateContent request and returns the answer's text. The
// log never holds the question or the answer.
func (client *Client) Ask(ctx context.Context, question Question) (string, error) {
	req, err := client.request(ctx, question)
	if err != nil {
		return "", err
	}
	httpClient := client.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 90 * time.Second}
	}
	res, err := httpClient.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		client.Log.WarnContext(ctx, "assistant_unreachable", "err", err)
		return "", errFailed
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		client.Log.WarnContext(ctx, "assistant_unreachable", "err", err)
		return "", errFailed
	}
	var reply answer
	_ = json.Unmarshal(raw, &reply) // an answer that is not JSON reads as empty and fails below
	if res.StatusCode != http.StatusOK {
		client.Log.WarnContext(ctx, "assistant_refused", "status", res.StatusCode, "error", reply.Error.Status)
		if res.StatusCode == http.StatusTooManyRequests {
			return "", errQuota
		}
		return "", errFailed
	}
	if len(reply.Candidates) == 0 {
		client.Log.WarnContext(ctx, "assistant_blocked", "model", client.Model)
		return "", errFailed
	}
	first := reply.Candidates[0]
	client.Log.InfoContext(ctx, "assistant_answered", "model", client.Model, "finish_reason", first.FinishReason,
		"input_tokens", reply.UsageMetadata.PromptTokenCount, "output_tokens", reply.UsageMetadata.CandidatesTokenCount)
	if first.FinishReason != "STOP" {
		return "", errFailed
	}
	var text strings.Builder
	for _, textPart := range first.Content.Parts {
		text.WriteString(textPart.Text)
	}
	return text.String(), nil
}

func (client *Client) request(ctx context.Context, question Question) (*http.Request, error) {
	contents := make([]contentParts, len(question.Turns))
	for i, turn := range question.Turns {
		contents[i] = contentParts{Role: turn.Role, Parts: []part{{Text: turn.Text}}}
	}
	generation := map[string]any{
		"maxOutputTokens":  question.MaxTokens,
		"responseMimeType": "application/json",
	}
	if question.Schema != nil {
		generation["responseSchema"] = question.Schema
	}
	body, err := json.Marshal(map[string]any{
		"systemInstruction": contentParts{Parts: []part{{Text: question.System}}},
		"contents":          contents,
		"generationConfig":  generation,
	})
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimSuffix(client.URL, "/") + "/v1beta/models/" + url.PathEscape(client.Model) + ":generateContent"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-goog-api-key", client.APIKey)
	req.Header.Set("content-type", "application/json")
	return req, nil
}
