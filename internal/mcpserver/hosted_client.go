package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

const (
	defaultHostedBaseURL = "https://developers.sap.com"
	hostedRequestTimeout = 10 * time.Second
)

// HostedClient delegates MCP tool and resource calls to the hosted developers.sap.com
// Streamable-HTTP MCP server (/mcp/search, /mcp/homepage, /mcp/graph, /mcp-pat/*, /mcp-auth/*).
type HostedClient struct {
	baseURL string
	token   string
	http    *http.Client
	nextID  atomic.Int64
}

// NewHostedClient constructs a client for the hosted developers.sap.com MCP server.
// baseURL defaults to "https://developers.sap.com" if empty.
// token is an optional Personal Access Token ("pat_...") or OAuth access token for authenticated endpoints.
func NewHostedClient(baseURL, token string) *HostedClient {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = defaultHostedBaseURL
	}
	return &HostedClient{
		baseURL: base,
		token:   strings.TrimSpace(token),
		http:    &http.Client{Timeout: hostedRequestTimeout},
	}
}

// BaseURL returns the normalized base URL of the hosted server.
func (c *HostedClient) BaseURL() string {
	if c == nil || c.baseURL == "" {
		return defaultHostedBaseURL
	}
	return c.baseURL
}

// HasAuth reports whether an authentication token (PAT or OAuth bearer) is configured.
func (c *HostedClient) HasAuth() bool {
	return c != nil && c.token != ""
}

func (c *HostedClient) authPrefix() string {
	if strings.HasPrefix(c.token, "pat_") {
		return "/mcp-pat"
	}
	return "/mcp-auth"
}

type jsonRPCRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int64          `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
}

type jsonRPCResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *jsonRPCError   `json:"error"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpToolCallResult struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	IsError bool `json:"isError"`
}

type mcpResourceReadResult struct {
	Contents []struct {
		URI      string `json:"uri"`
		MIMEType string `json:"mimeType"`
		Text     string `json:"text"`
	} `json:"contents"`
}

// CallTool invokes a tool on the given hosted MCP endpoint path (e.g. "/mcp/search")
// and unmarshals the JSON text payload into out (if non-nil).
func (c *HostedClient) CallTool(ctx context.Context, endpointPath, toolName string, args map[string]any, useAuth bool, out any) error {
	if c == nil {
		return fmt.Errorf("hosted MCP client not configured")
	}
	if args == nil {
		args = map[string]any{}
	}
	rawResult, err := c.doRPC(ctx, endpointPath, "tools/call", map[string]any{
		"name":      toolName,
		"arguments": args,
	}, useAuth)
	if err != nil {
		return err
	}

	var toolRes mcpToolCallResult
	if err := json.Unmarshal(rawResult, &toolRes); err != nil {
		return fmt.Errorf("decode tool result: %w", err)
	}
	if toolRes.IsError {
		msg := "remote tool returned error"
		if len(toolRes.Content) > 0 && toolRes.Content[0].Text != "" {
			msg = toolRes.Content[0].Text
		}
		return fmt.Errorf("%s", msg)
	}
	if out == nil {
		return nil
	}
	if len(toolRes.Content) == 0 {
		return fmt.Errorf("empty content from remote tool %s", toolName)
	}
	text := toolRes.Content[0].Text
	if err := json.Unmarshal([]byte(text), out); err != nil {
		return fmt.Errorf("unmarshal tool %s payload: %w", toolName, err)
	}
	return nil
}

// ReadResource reads an MCP resource URI (e.g. "tutorial://cap-getting-started")
// from the given endpoint path and unmarshals the JSON text payload into out.
func (c *HostedClient) ReadResource(ctx context.Context, endpointPath, uri string, useAuth bool, out any) error {
	if c == nil {
		return fmt.Errorf("hosted MCP client not configured")
	}
	rawResult, err := c.doRPC(ctx, endpointPath, "resources/read", map[string]any{
		"uri": uri,
	}, useAuth)
	if err != nil {
		return err
	}

	var res mcpResourceReadResult
	if err := json.Unmarshal(rawResult, &res); err != nil {
		return fmt.Errorf("decode resource result: %w", err)
	}
	if len(res.Contents) == 0 || res.Contents[0].Text == "" {
		return fmt.Errorf("empty resource contents for %s", uri)
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal([]byte(res.Contents[0].Text), out)
}

func (c *HostedClient) doRPC(ctx context.Context, endpointPath, method string, params map[string]any, useAuth bool) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	payload, err := json.Marshal(jsonRPCRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return nil, err
	}

	url := c.BaseURL() + endpointPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if useAuth && c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("hosted MCP %s returned HTTP %d", endpointPath, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 10*1024*1024))
	if err != nil {
		return nil, err
	}

	jsonBytes := extractJSONRPCBody(resp.Header.Get("Content-Type"), body)
	var rpcResp jsonRPCResponse
	if err := json.Unmarshal(jsonBytes, &rpcResp); err != nil {
		return nil, fmt.Errorf("parse JSON-RPC response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("JSON-RPC error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	return rpcResp.Result, nil
}

// extractJSONRPCBody handles both plain application/json responses and
// Streamable-HTTP text/event-stream responses ("data: {...}" lines).
func extractJSONRPCBody(contentType string, body []byte) []byte {
	trimmed := bytes.TrimSpace(body)
	if strings.Contains(strings.ToLower(contentType), "text/event-stream") || bytes.HasPrefix(trimmed, []byte("event:")) || bytes.HasPrefix(trimmed, []byte("data:")) {
		scanner := bufio.NewScanner(bytes.NewReader(trimmed))
		scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
		var lastData []byte
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if strings.HasPrefix(line, "data:") {
				d := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				if strings.HasPrefix(d, "{") {
					lastData = []byte(d)
				}
			}
		}
		if len(lastData) > 0 {
			return lastData
		}
	}
	return trimmed
}

// --- Hosted Tier 1 DTOs and helpers ---

type hostedTutorialSearchItem struct {
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Snippet     string   `json:"snippet"`
	Description string   `json:"description"`
	URL         string   `json:"url"`
	Tags        []string `json:"tags"`
}

func (c *HostedClient) SearchTutorials(ctx context.Context, query string, limit int) ([]hostedTutorialSearchItem, error) {
	var items []hostedTutorialSearchItem
	err := c.CallTool(ctx, "/mcp/search", "search_tutorials", map[string]any{
		"query": query,
		"limit": limit,
	}, false, &items)
	return items, err
}

type hostedTutorialStepResponse struct {
	Slug          string `json:"slug"`
	StepNumber    int    `json:"stepNumber"`
	StepTitle     string `json:"stepTitle"`
	Content       string `json:"content"`
	HTML          string `json:"html"`
	ContentFormat string `json:"contentFormat"`
	TextLength    int    `json:"textLength"`
	TotalSteps    int    `json:"totalSteps"`
	TimeMinutes   int    `json:"timeMinutes,omitempty"`
	Optional      bool   `json:"optional,omitempty"`
}

func (c *HostedClient) GetTutorialStep(ctx context.Context, slug string, stepNumber int) (*hostedTutorialStepResponse, error) {
	var res hostedTutorialStepResponse
	err := c.CallTool(ctx, "/mcp/search", "get_tutorial_step", map[string]any{
		"slug":       strings.ToLower(slug),
		"stepNumber": stepNumber,
		"format":     "markdown",
	}, false, &res)
	if err != nil {
		return nil, err
	}
	if res.Content == "" && res.HTML != "" {
		res.Content = res.HTML
	}
	return &res, nil
}

type hostedTutorialMeta struct {
	Slug        string   `json:"slug"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	TotalSteps  int      `json:"totalSteps"`
	Tags        []string `json:"tags"`
	Steps       []struct {
		Number int    `json:"number"`
		N      int    `json:"n"`
		Title  string `json:"title"`
	} `json:"steps"`
}

// GetTutorialMeta fetches tutorial title and step titles from the hosted server
// via the `get_tutorial` tool on /mcp/search or the `tutorial://<slug>` resource.
func (c *HostedClient) GetTutorialMeta(ctx context.Context, slug string) (*hostedTutorialMeta, error) {
	lcSlug := strings.ToLower(slug)
	var meta hostedTutorialMeta
	if err := c.CallTool(ctx, "/mcp/search", "get_tutorial", map[string]any{"slug": lcSlug}, false, &meta); err == nil && meta.Slug != "" {
		return &meta, nil
	}
	uri := "tutorial://" + lcSlug
	if err := c.ReadResource(ctx, "/mcp/search", uri, false, &meta); err == nil && meta.Slug != "" {
		return &meta, nil
	}
	if err := c.ReadResource(ctx, "/mcp/graph", uri, false, &meta); err != nil {
		return nil, err
	}
	return &meta, nil
}

type hostedCompleteStepResult struct {
	CompletedSteps []int `json:"completedSteps"`
	Points         int   `json:"points"`
}

func (c *HostedClient) CompleteStep(ctx context.Context, slug string, stepNumber int) (*hostedCompleteStepResult, error) {
	var res hostedCompleteStepResult
	err := c.CallTool(ctx, c.authPrefix()+"/api", "complete_step", map[string]any{
		"slug":       strings.ToLower(slug),
		"stepNumber": stepNumber,
	}, true, &res)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func (c *HostedClient) ResetTutorialProgress(ctx context.Context, slug string) error {
	return c.CallTool(ctx, c.authPrefix()+"/api", "reset_tutorial_progress", map[string]any{
		"slug": strings.ToLower(slug),
	}, true, nil)
}

type hostedMyTutorialItem struct {
	Slug           string `json:"slug"`
	Title          string `json:"title"`
	Status         string `json:"status"`
	CompletedSteps []int  `json:"completedSteps"`
	TotalSteps     int    `json:"totalSteps"`
	LastActivityAt string `json:"lastActivityAt"`
	AttemptNumber  int    `json:"attemptNumber"`
}

func (c *HostedClient) GetMyTutorials(ctx context.Context, status string, limit int) ([]hostedMyTutorialItem, error) {
	var items []hostedMyTutorialItem
	err := c.CallTool(ctx, c.authPrefix()+"/api", "get_my_tutorials", map[string]any{
		"status": status,
		"limit":  limit,
	}, true, &items)
	return items, err
}

type hostedCompletedStepsResult struct {
	Slug           string `json:"slug"`
	CompletedSteps []int  `json:"completedSteps"`
	AttemptNumber  int    `json:"attemptNumber"`
	LastActivityAt string `json:"lastActivityAt"`
}

func (c *HostedClient) GetMyCompletedSteps(ctx context.Context, slug string) (*hostedCompletedStepsResult, error) {
	var res hostedCompletedStepsResult
	err := c.CallTool(ctx, c.authPrefix()+"/api", "get_my_completed_steps", map[string]any{
		"slug": strings.ToLower(slug),
	}, true, &res)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

type hostedRecommendedItem struct {
	Slug        string `json:"slug"`
	Title       string `json:"title"`
	Description string `json:"description"`
}

func (c *HostedClient) GetMyRecommendedTutorials(ctx context.Context, limit int) ([]hostedRecommendedItem, error) {
	var items []hostedRecommendedItem
	err := c.CallTool(ctx, c.authPrefix()+"/homepage", "get_my_recommended_tutorials", map[string]any{
		"limit": limit,
	}, true, &items)
	return items, err
}

func (c *HostedClient) GetMyRecommendedMissions(ctx context.Context, limit int) ([]hostedRecommendedItem, error) {
	var items []hostedRecommendedItem
	err := c.CallTool(ctx, c.authPrefix()+"/homepage", "get_my_recommended_missions", map[string]any{
		"limit": limit,
	}, true, &items)
	return items, err
}

type hostedNewsItem struct {
	Title       string `json:"title"`
	Link        string `json:"link"`
	PublishedAt string `json:"publishedAt"`
	Description string `json:"description"`
}

func (c *HostedClient) GetRecentNews(ctx context.Context, limit int) ([]hostedNewsItem, error) {
	var items []hostedNewsItem
	err := c.CallTool(ctx, "/mcp/homepage", "get_recent_news", map[string]any{
		"limit": limit,
	}, false, &items)
	return items, err
}

type hostedVideoItem struct {
	VideoID     string `json:"videoId"`
	Title       string `json:"title"`
	Thumbnail   string `json:"thumbnail"`
	PublishedAt string `json:"publishedAt"`
}

func (c *HostedClient) GetRecentVideos(ctx context.Context, limit int) ([]hostedVideoItem, error) {
	var items []hostedVideoItem
	err := c.CallTool(ctx, "/mcp/homepage", "get_recent_videos", map[string]any{
		"limit": limit,
	}, false, &items)
	return items, err
}
