package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/SAP-samples/sap-devs-cli/internal/news"
	"github.com/SAP-samples/sap-devs-cli/internal/tutorials"
	"github.com/SAP-samples/sap-devs-cli/internal/youtube"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeJSONRPCToolResult(w http.ResponseWriter, payload any, sse bool) {
	b, _ := json.Marshal(payload)
	rpc := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"result": map[string]any{
			"content": []map[string]any{
				{"type": "text", "text": string(b)},
			},
		},
	}
	raw, _ := json.Marshal(rpc)
	if sse {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: message\ndata: %s\n\n", string(raw))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(raw)
}

func writeJSONRPCResourceResult(w http.ResponseWriter, uri string, payload any) {
	b, _ := json.Marshal(payload)
	rpc := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"result": map[string]any{
			"contents": []map[string]any{
				{"uri": uri, "mimeType": "application/json", "text": string(b)},
			},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(rpc)
}

func TestSearchTutorials_DelegatesToHostedMCP_AndHandlesSSE(t *testing.T) {
	var calledPath, calledTool string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calledPath = r.URL.Path
		var rpc jsonRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		calledTool, _ = rpc.Params["name"].(string)
		writeJSONRPCToolResult(w, []map[string]any{
			{
				"slug":    "cap-hana-deploy",
				"title":   "Deploy CAP to SAP HANA Cloud",
				"snippet": "Authoritative HANA deployment guide",
				"tags":    []string{"cap", "hana"},
			},
		}, true)
	}))
	defer srv.Close()

	deps := Deps{
		HostedClient: NewHostedClient(srv.URL, ""),
		TutorialIndex: []tutorials.TutorialMeta{
			{Slug: "cap-hana-deploy", Level: "intermediate", Time: 25},
		},
	}
	handler := searchTutorialsHandler(deps)
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"query": "HANA", "limit": float64(5)}
	result, err := handler(context.Background(), req)
	require.NoError(t, err)

	assert.Equal(t, "/mcp/search", calledPath)
	assert.Equal(t, "search_tutorials", calledTool)

	env := unmarshalEnvelope(t, result)
	items := env.resultSlice(t)
	require.Len(t, items, 1)
	assert.Equal(t, "cap-hana-deploy", items[0]["slug"])
	assert.Equal(t, "Authoritative HANA deployment guide", items[0]["description"])
	assert.Equal(t, "intermediate", items[0]["level"])
	assert.Equal(t, float64(25), items[0]["time"])
}

func TestSearchTutorials_FallsBackToLocalWhenHostedUnavailable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	deps := Deps{
		HostedClient: NewHostedClient(srv.URL, ""),
		TutorialIndex: []tutorials.TutorialMeta{
			{Slug: "cap-getting-started", Title: "Getting Started with CAP", Description: "Local fallback", URL: "https://developers.sap.com/tutorials/cap-getting-started.html", Tags: []string{"cap"}},
		},
	}
	handler := searchTutorialsHandler(deps)
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{"query": "CAP"}
	result, err := handler(context.Background(), req)
	require.NoError(t, err)

	env := unmarshalEnvelope(t, result)
	items := env.resultSlice(t)
	require.Len(t, items, 1)
	assert.Equal(t, "cap-getting-started", items[0]["slug"])
}

func TestGetTutorialStep_DelegatesToHostedStepAndResource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc jsonRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		switch rpc.Method {
		case "tools/call":
			name, _ := rpc.Params["name"].(string)
			switch name {
			case "get_tutorial_step":
				writeJSONRPCToolResult(w, map[string]any{
					"slug":          "cap-getting-started",
					"stepNumber":    1,
					"stepTitle":     "Install CAP tools",
					"content":       "Run:\n\n```bash\nnpm i -g @sap/cds-dk\n```\n",
					"contentFormat": "markdown",
					"textLength":    42,
					"totalSteps":    2,
					"timeMinutes":   15,
				}, false)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		case "resources/read":
			uri, _ := rpc.Params["uri"].(string)
			writeJSONRPCResourceResult(w, uri, map[string]any{
				"slug":       "cap-getting-started",
				"title":      "Getting Started with CAP (Hosted)",
				"totalSteps": 2,
				"steps": []map[string]any{
					{"n": 1, "title": "Install CAP tools"},
					{"n": 2, "title": "Create a service"},
				},
			})
		}
	}))
	defer srv.Close()

	deps := Deps{
		HostedClient: NewHostedClient(srv.URL, ""),
		DataDir:      t.TempDir(),
		CacheDir:     t.TempDir(),
	}
	handler := getTutorialStepHandler(deps)
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{
		"slug":           "cap-getting-started",
		"step":           float64(1),
		"include_images": false,
	}
	result, err := handler(context.Background(), req)
	require.NoError(t, err)
	require.False(t, result.IsError)

	var resp map[string]any
	require.NoError(t, json.Unmarshal([]byte(result.Content[0].(mcp.TextContent).Text), &resp))
	assert.Equal(t, "cap-getting-started", resp["slug"])
	assert.Equal(t, "Getting Started with CAP (Hosted)", resp["title"])
	assert.Equal(t, "Create a service", resp["next_step_title"])
	step := resp["step"].(map[string]any)
	assert.Equal(t, "Install CAP tools", step["title"])
}

func TestGetTutorialImage_ResolvesHostedRelativeURL(t *testing.T) {
	withMockTutorialImageTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host == "developers.sap.com" && r.URL.Path == "/tutorials/cap-getting-started/step1.png" {
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(testPNG)
			return
		}
		http.NotFound(w, r)
	}))

	deps := Deps{
		HostedClient: NewHostedClient("https://developers.sap.com", ""),
		CacheDir:     t.TempDir(),
	}
	handler := getTutorialImageHandler(deps)
	req := mcp.CallToolRequest{}
	req.Params.Arguments = map[string]any{
		"url":  "tutorial://cap-getting-started/step1.png",
		"slug": "cap-getting-started",
	}
	result, err := handler(context.Background(), req)
	require.NoError(t, err)
	require.False(t, result.IsError)
	require.GreaterOrEqual(t, len(result.Content), 2)
}

func TestTutorialProgressAndRecommend_DelegatesToHostedPAT(t *testing.T) {
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc jsonRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		name, _ := rpc.Params["name"].(string)
		if name == "complete_step" {
			gotAuth = r.Header.Get("Authorization")
		}
		switch name {
		case "complete_step":
			writeJSONRPCToolResult(w, map[string]any{
				"completedSteps": []int{1, 2},
				"points":         10,
			}, false)
		case "get_tutorial":
			writeJSONRPCToolResult(w, map[string]any{
				"slug":  "cap-getting-started",
				"title": "Getting Started with CAP",
				"steps": []map[string]any{{"number": 1, "title": "S1"}, {"number": 2, "title": "S2"}, {"number": 3, "title": "S3"}},
			}, false)
		case "get_my_completed_steps":
			writeJSONRPCToolResult(w, map[string]any{
				"slug":           "cap-getting-started",
				"completedSteps": []int{1, 2},
				"attemptNumber":  1,
				"lastActivityAt": "2026-12-08T10:00:00Z",
			}, false)
		case "get_my_tutorials":
			writeJSONRPCToolResult(w, []map[string]any{
				{
					"slug":           "cap-getting-started",
					"title":          "Getting Started with CAP",
					"status":         "in_progress",
					"completedSteps": []int{1, 2},
					"totalSteps":     3,
					"lastActivityAt": "2026-12-08T10:00:00Z",
				},
			}, false)
		case "get_my_recommended_tutorials":
			writeJSONRPCToolResult(w, []map[string]any{
				{
					"slug":        "cap-fiori-elements",
					"title":       "Build a Fiori Elements App with CAP",
					"description": "Persona-matched CAP frontend tutorial",
				},
			}, false)
		case "get_my_recommended_missions":
			writeJSONRPCToolResult(w, []map[string]any{
				{
					"slug":        "mission-cap-cloud",
					"title":       "Deploy Full-Stack CAP Application",
					"description": "Persona-matched CAP mission",
				},
			}, false)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	deps := Deps{
		HostedClient: NewHostedClient(srv.URL, "pat_deadbeef_secret123"),
		DataDir:      t.TempDir(),
	}

	// 1. update_tutorial_progress -> complete_step
	updHandler := updateTutorialProgressHandler(deps)
	updReq := mcp.CallToolRequest{}
	updReq.Params.Arguments = map[string]any{
		"slug":            "cap-getting-started",
		"completed_steps": []any{float64(1), float64(2)},
	}
	updRes, err := updHandler(context.Background(), updReq)
	require.NoError(t, err)
	require.False(t, updRes.IsError)
	assert.Equal(t, "Bearer pat_deadbeef_secret123", gotAuth)

	// 2. get_tutorial_progress (single slug) -> get_my_completed_steps
	getHandler := getTutorialProgressHandler(deps)
	getReq := mcp.CallToolRequest{}
	getReq.Params.Arguments = map[string]any{"slug": "cap-getting-started"}
	getRes, err := getHandler(context.Background(), getReq)
	require.NoError(t, err)
	var singleProg map[string]any
	require.NoError(t, json.Unmarshal([]byte(getRes.Content[0].(mcp.TextContent).Text), &singleProg))
	assert.Equal(t, "cap-getting-started", singleProg["slug"])

	// 3. list_active_tutorials -> get_my_tutorials(status=in_progress)
	activeHandler := listActiveTutorialsHandler(deps)
	activeRes, err := activeHandler(context.Background(), mcp.CallToolRequest{})
	require.NoError(t, err)
	activeEnv := unmarshalEnvelope(t, activeRes)
	assert.Equal(t, 1, activeEnv.Count)

	// 4. recommend_tutorials -> get_my_recommended_tutorials + get_my_recommended_missions
	recHandler := recommendTutorialsHandler(deps)
	recRes, err := recHandler(context.Background(), mcp.CallToolRequest{})
	require.NoError(t, err)
	var rec recommendResult
	require.NoError(t, json.Unmarshal([]byte(recRes.Content[0].(mcp.TextContent).Text), &rec))
	require.Len(t, rec.ActiveTutorials, 1)
	assert.Equal(t, "cap-getting-started", rec.ActiveTutorials[0].Slug)
	require.Len(t, rec.Recommended, 2)
	assert.Equal(t, "cap-fiori-elements", rec.Recommended[0].Slug)
	assert.Equal(t, "mission-cap-cloud", rec.Recommended[1].Slug)
}

func TestGetRecentNewsAndVideos_DelegatesToHostedHomepage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc jsonRPCRequest
		_ = json.NewDecoder(r.Body).Decode(&rpc)
		name, _ := rpc.Params["name"].(string)
		switch name {
		case "get_recent_news":
			writeJSONRPCToolResult(w, []map[string]any{
				{
					"title":       "SAP Developer News - Hosted",
					"link":        "https://news.sap.com/2026/12/dev-news/",
					"publishedAt": "2026-12-05T09:00:00Z",
					"description": "Weekly digest",
				},
			}, false)
		case "get_recent_videos":
			writeJSONRPCToolResult(w, []map[string]any{
				{
					"videoId":     "abc123xyz",
					"title":       "What is New in CAP 10",
					"thumbnail":   "https://i.ytimg.com/vi/abc123xyz/hqdefault.jpg",
					"publishedAt": "2026-12-01T12:00:00Z",
				},
			}, false)
		}
	}))
	defer srv.Close()

	hc := NewHostedClient(srv.URL, "")

	// News delegation
	fetcher := &newsFetcher{
		hostedClient: hc,
		cached: []news.NewsItem{
			{Episode: youtube.Episode{Title: "Fallback Episode", URL: "https://yt/fallback", Published: time.Now()}},
		},
		fetchedAt: time.Now(),
	}
	newsHandler := getRecentNewsHandler(fetcher)
	newsRes, err := newsHandler(context.Background(), mcp.CallToolRequest{})
	require.NoError(t, err)
	newsEnv := unmarshalEnvelope(t, newsRes)
	newsItems := newsEnv.resultSlice(t)
	require.Len(t, newsItems, 1)
	assert.Equal(t, "SAP Developer News - Hosted", newsItems[0]["title"])
	assert.Equal(t, "https://news.sap.com/2026/12/dev-news/", newsItems[0]["url"])

	// Videos delegation
	deps := Deps{HostedClient: hc}
	vidHandler := searchVideosHandler(deps)
	vidReq := mcp.CallToolRequest{}
	vidReq.Params.Arguments = map[string]any{"query": "CAP 10"}
	vidRes, err := vidHandler(context.Background(), vidReq)
	require.NoError(t, err)
	vidEnv := unmarshalEnvelope(t, vidRes)
	vids := vidEnv.resultSlice(t)
	require.Len(t, vids, 1)
	assert.Equal(t, "abc123xyz", vids[0]["id"])
	assert.Equal(t, "What is New in CAP 10", vids[0]["title"])
}
