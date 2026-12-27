package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/SAP-samples/sap-devs-cli/internal/credentials"
	"github.com/SAP-samples/sap-devs-cli/internal/tutorials"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func registerTutorialExecTools(s *server.MCPServer, deps Deps) {
	s.AddTool(
		mcp.NewTool("get_tutorial_step",
			mcp.WithDescription("Get a single step from an SAP tutorial with content, annotations (executable commands, file creates, verifications), and progress. Use to guide users through tutorials step-by-step. First call for an uncached tutorial triggers a GitHub fetch. When include_images is true (default), tutorial images are fetched and returned inline as MCP ImageContent blocks that you can see and describe to the user. IMPORTANT: When presenting tutorial steps, always include image URLs as clickable markdown links in your text (e.g. '[see screenshot](url)') so users can view them even when the client does not render ImageContent visually. The 'images' array in the response contains the URLs and alt text for this purpose."),
			mcp.WithString("slug", mcp.Required(), mcp.Description("Tutorial slug (e.g., 'cap-getting-started')")),
			mcp.WithNumber("step", mcp.Description("Step number, 1-indexed (default 1)")),
			mcp.WithBoolean("track", mcp.Description("If true (default), creates/updates progress. Set false to preview without starting.")),
			mcp.WithBoolean("include_images", mcp.Description("If true (default), fetch tutorial images and return them inline as ImageContent blocks. Set false for text-only mode with resolved image URLs.")),
		),
		getTutorialStepHandler(deps),
	)

	s.AddTool(
		mcp.NewTool("update_tutorial_progress",
			mcp.WithDescription("Record step completion for a tutorial. Called after guiding a user through a step."),
			mcp.WithString("slug", mcp.Required(), mcp.Description("Tutorial slug")),
			mcp.WithArray("completed_steps", mcp.Required(), mcp.Description("Step numbers to mark as completed (1-indexed)"), mcp.WithNumberItems()),
			mcp.WithNumber("current_step", mcp.Description("Where the user is now. If omitted, set to max(completed) + 1.")),
		),
		updateTutorialProgressHandler(deps),
	)

	s.AddTool(
		mcp.NewTool("get_tutorial_progress",
			mcp.WithDescription("Check progress on a specific tutorial or all tutorials with saved progress (including completed). For only incomplete tutorials, use list_active_tutorials."),
			mcp.WithString("slug", mcp.Description("Tutorial slug. If omitted, returns all tutorials with progress.")),
		),
		getTutorialProgressHandler(deps),
	)

	s.AddTool(
		mcp.NewTool("list_active_tutorials",
			mcp.WithDescription("List tutorials with in-progress state (not yet completed). Enables 'resume where you left off' flows."),
			mcp.WithNumber("limit", mcp.Description("Maximum number of results (default 10, max 50)")),
		),
		listActiveTutorialsHandler(deps),
	)

	s.AddTool(
		mcp.NewTool("get_tutorial_image",
			mcp.WithDescription("Fetch a single tutorial image by URL and return it inline as an ImageContent block. Use this when include_images was false in get_tutorial_step but you need to inspect a specific image. The image URLs are available in the 'images' field of get_tutorial_step responses."),
			mcp.WithString("url", mcp.Required(), mcp.Description("Full URL to the tutorial image (from the images field of get_tutorial_step)")),
			mcp.WithString("slug", mcp.Required(), mcp.Description("Tutorial slug (for caching)")),
		),
		getTutorialImageHandler(deps),
	)
}

type stepResult struct {
	Slug          string            `json:"slug"`
	Title         string            `json:"title"`
	Step          stepContent       `json:"step"`
	TotalSteps    int               `json:"total_steps"`
	YouWillLearn  []string          `json:"you_will_learn,omitempty"`
	Progress      *progressSnapshot `json:"progress,omitempty"`
	PrevStepTitle *string           `json:"prev_step_title"`
	NextStepTitle *string           `json:"next_step_title"`
	Level         string            `json:"level,omitempty"`
	Time          int               `json:"time,omitempty"`
	Images        []imageRef        `json:"images,omitempty"`
}

type imageRef struct {
	Alt string `json:"alt"`
	URL string `json:"url"`
}

type stepContent struct {
	Number      int                       `json:"number"`
	Title       string                    `json:"title"`
	Content     string                    `json:"content"`
	Annotations tutorials.StepAnnotations `json:"annotations"`
}

type progressSnapshot struct {
	CompletedSteps []int  `json:"completed_steps"`
	CurrentStep    int    `json:"current_step"`
	TotalSteps     int    `json:"total_steps"`
	StartedAt      string `json:"started_at"`
	LastAccessed   string `json:"last_accessed"`
}

func getTutorialStepHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		slug, err := req.RequireString("slug")
		if err != nil {
			return mcp.NewToolResultError("slug parameter is required"), nil
		}
		if err := tutorials.ValidateSlug(slug); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		stepNum := req.GetInt("step", 1)
		track := req.GetBool("track", true)
		includeImages := req.GetBool("include_images", true)

		if deps.HostedClient != nil {
			if res, ok := getTutorialStepHosted(ctx, deps, slug, stepNum, track, includeImages); ok {
				return res, nil
			}
		}

		meta := tutorials.FindBySlug(deps.TutorialIndex, slug)
		if meta == nil {
			return mcp.NewToolResultError(fmt.Sprintf("Tutorial %q not found. Use search_tutorials to find valid slugs.", slug)), nil
		}

		tut, err := loadOrFetchTutorial(deps, meta)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to load tutorial %q: %v", slug, err)), nil
		}

		if stepNum < 1 || stepNum > len(tut.Steps) {
			return mcp.NewToolResultError(fmt.Sprintf("Step %d out of range. Valid range: 1..%d", stepNum, len(tut.Steps))), nil
		}

		step := tut.Steps[stepNum-1]

		// Resolve branch for image URL construction
		branch := resolveBranch(deps, meta.Repo)

		// Always resolve image URLs in content (keep markdown image syntax)
		resolvedContent := tutorials.ResolveImageURLsKeepMarkdown(step.Content, meta.Repo, branch, slug)
		annotations := tutorials.AnnotateStep(step.Content)

		// Extract image refs for the images field
		imgRefs := tutorials.ExtractImageRefs(step.Content, meta.Repo, branch, slug)
		var imgRefList []imageRef
		for _, ref := range imgRefs {
			imgRefList = append(imgRefList, imageRef{Alt: ref.Alt, URL: ref.URL})
		}

		var prevTitle, nextTitle *string
		if stepNum > 1 {
			t := tut.Steps[stepNum-2].Title
			prevTitle = &t
		}
		if stepNum < len(tut.Steps) {
			t := tut.Steps[stepNum].Title
			nextTitle = &t
		}

		var ps *progressSnapshot
		if track {
			if err := tutorials.UpdateProgress(deps.DataDir, slug, stepNum, len(tut.Steps), false); err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("Failed to update progress: %v", err)), nil
			}
		}
		if p, _ := tutorials.GetProgress(deps.DataDir, slug); p != nil {
			ps = &progressSnapshot{
				CompletedSteps: p.CompletedSteps,
				CurrentStep:    p.CurrentStep,
				TotalSteps:     len(tut.Steps),
				StartedAt:      p.StartedAt.Format("2006-01-02T15:04:05Z"),
				LastAccessed:   p.LastAccessed.Format("2006-01-02T15:04:05Z"),
			}
		}

		result := stepResult{
			Slug:          slug,
			Title:         tut.Title,
			Step:          stepContent{Number: step.Number, Title: step.Title, Content: resolvedContent, Annotations: annotations},
			TotalSteps:    len(tut.Steps),
			YouWillLearn:  tut.YouWillLearn,
			Progress:      ps,
			PrevStepTitle: prevTitle,
			NextStepTitle: nextTitle,
			Level:         meta.Level,
			Time:          meta.Time,
			Images:        imgRefList,
		}

		b, _ := json.Marshal(result)
		textContent := mcp.TextContent{Type: "text", Text: string(b)}

		if !includeImages || len(imgRefs) == 0 {
			return &mcp.CallToolResult{Content: []mcp.Content{textContent}}, nil
		}

		// Fetch images and build mixed content response
		fetched := tutorials.FetchStepImages(ctx, imgRefs, deps.CacheDir, slug)
		content := []mcp.Content{textContent}
		for _, img := range fetched {
			content = append(content, mcp.ImageContent{
				Type:     "image",
				Data:     img.Data,
				MIMEType: img.MIMEType,
			})
		}
		return &mcp.CallToolResult{Content: content}, nil
	}
}

func getTutorialImageHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		url, err := req.RequireString("url")
		if err != nil {
			return mcp.NewToolResultError("url parameter is required"), nil
		}
		slug, err := req.RequireString("slug")
		if err != nil {
			return mcp.NewToolResultError("slug parameter is required"), nil
		}
		if err := tutorials.ValidateSlug(slug); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		if tutorials.FindBySlug(deps.TutorialIndex, slug) == nil {
			if deps.HostedClient == nil {
				return mcp.NewToolResultError(fmt.Sprintf("Tutorial %q not found. Use search_tutorials to find valid slugs.", slug)), nil
			}
			if len(deps.TutorialIndex) > 0 {
				if hostedMeta, merr := deps.HostedClient.GetTutorialMeta(ctx, slug); merr != nil || hostedMeta == nil {
					return mcp.NewToolResultError(fmt.Sprintf("Tutorial %q not found. Use search_tutorials to find valid slugs.", slug)), nil
				}
			}
		}

		resolvedURL, err := resolveTutorialImageURL(deps, slug, url)
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		img, err := tutorials.FetchImage(ctx, resolvedURL, deps.CacheDir, slug)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to fetch image: %v", err)), nil
		}

		return &mcp.CallToolResult{
			Content: []mcp.Content{
				mcp.TextContent{Type: "text", Text: fmt.Sprintf("Tutorial image from %s", resolvedURL)},
				mcp.ImageContent{Type: "image", Data: img.Data, MIMEType: img.MIMEType},
			},
		}, nil
	}
}

func getTutorialStepHosted(ctx context.Context, deps Deps, slug string, stepNum int, track, includeImages bool) (*mcp.CallToolResult, bool) {
	stepResp, err := deps.HostedClient.GetTutorialStep(ctx, slug, stepNum)
	if err != nil || stepResp == nil {
		return nil, false
	}

	localMeta := tutorials.FindBySlug(deps.TutorialIndex, slug)
	repo := ""
	level := ""
	estTime := stepResp.TimeMinutes
	title := slug
	if localMeta != nil {
		repo = localMeta.Repo
		level = localMeta.Level
		if localMeta.Time > 0 {
			estTime = localMeta.Time
		}
		if localMeta.Title != "" {
			title = localMeta.Title
		}
	}

	var prevTitle, nextTitle *string
	if hostedMeta, merr := deps.HostedClient.GetTutorialMeta(ctx, slug); merr == nil && hostedMeta != nil {
		if hostedMeta.Title != "" {
			title = hostedMeta.Title
		}
		for _, st := range hostedMeta.Steps {
			n := st.Number
			if n == 0 {
				n = st.N
			}
			if n == stepNum-1 && st.Title != "" {
				t := st.Title
				prevTitle = &t
			}
			if n == stepNum+1 && st.Title != "" {
				t := st.Title
				nextTitle = &t
			}
		}
	}

	branch := resolveBranch(deps, repo)
	resolvedContent := stepResp.Content
	var imgRefs []tutorials.ImageRef
	if repo != "" {
		resolvedContent = tutorials.ResolveImageURLsKeepMarkdown(stepResp.Content, repo, branch, slug)
		imgRefs = tutorials.ExtractImageRefs(stepResp.Content, repo, branch, slug)
	} else {
		imgRefs = tutorials.ExtractImageRefs(stepResp.Content, "Tutorials", "master", slug)
	}
	annotations := tutorials.AnnotateStep(stepResp.Content)

	var imgRefList []imageRef
	for _, ref := range imgRefs {
		imgRefList = append(imgRefList, imageRef{Alt: ref.Alt, URL: ref.URL})
	}

	totalSteps := stepResp.TotalSteps
	var ps *progressSnapshot
	if track && deps.DataDir != "" {
		_ = tutorials.UpdateProgress(deps.DataDir, slug, stepNum, totalSteps, false)
	}
	if deps.HostedClient.HasAuth() {
		if cs, cerr := deps.HostedClient.GetMyCompletedSteps(ctx, slug); cerr == nil && cs != nil {
			ps = &progressSnapshot{
				CompletedSteps: cs.CompletedSteps,
				CurrentStep:    stepNum,
				TotalSteps:     totalSteps,
				LastAccessed:   cs.LastActivityAt,
			}
		}
	}
	if ps == nil && deps.DataDir != "" {
		if p, _ := tutorials.GetProgress(deps.DataDir, slug); p != nil {
			ps = &progressSnapshot{
				CompletedSteps: p.CompletedSteps,
				CurrentStep:    p.CurrentStep,
				TotalSteps:     totalSteps,
				StartedAt:      p.StartedAt.Format("2006-01-02T15:04:05Z"),
				LastAccessed:   p.LastAccessed.Format("2006-01-02T15:04:05Z"),
			}
		}
	}

	result := stepResult{
		Slug:          stepResp.Slug,
		Title:         title,
		Step:          stepContent{Number: stepResp.StepNumber, Title: stepResp.StepTitle, Content: resolvedContent, Annotations: annotations},
		TotalSteps:    totalSteps,
		Progress:      ps,
		PrevStepTitle: prevTitle,
		NextStepTitle: nextTitle,
		Level:         level,
		Time:          estTime,
		Images:        imgRefList,
	}

	b, _ := json.Marshal(result)
	textContent := mcp.TextContent{Type: "text", Text: string(b)}
	if !includeImages || len(imgRefs) == 0 {
		return &mcp.CallToolResult{Content: []mcp.Content{textContent}}, true
	}

	fetched := tutorials.FetchStepImages(ctx, imgRefs, deps.CacheDir, slug)
	content := []mcp.Content{textContent}
	for _, img := range fetched {
		content = append(content, mcp.ImageContent{
			Type:     "image",
			Data:     img.Data,
			MIMEType: img.MIMEType,
		})
	}
	return &mcp.CallToolResult{Content: content}, true
}

func resolveTutorialImageURL(deps Deps, slug, rawURL string) (string, error) {
	if strings.HasPrefix(rawURL, "http://") || strings.HasPrefix(rawURL, "https://") {
		return rawURL, nil
	}
	if strings.Contains(rawURL, "..") || strings.Contains(rawURL, `\`) {
		return "", fmt.Errorf("invalid relative image URL %q", rawURL)
	}
	base := defaultHostedBaseURL
	if deps.HostedClient != nil {
		base = deps.HostedClient.BaseURL()
	}
	if strings.HasPrefix(rawURL, "tutorial://") {
		trimmed := strings.TrimPrefix(rawURL, "tutorial://")
		return base + "/tutorials/" + strings.TrimLeft(trimmed, "/"), nil
	}
	if strings.HasPrefix(rawURL, "/") {
		return base + rawURL, nil
	}
	return fmt.Sprintf("%s/tutorials/%s/%s", base, slug, rawURL), nil
}

func loadOrFetchTutorial(deps Deps, meta *tutorials.TutorialMeta) (*tutorials.Tutorial, error) {
	tut, err := tutorials.LoadContent(deps.CacheDir, meta.Slug)
	if err == nil {
		return tut, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}

	branch := resolveBranch(deps, meta.Repo)

	token := credentials.Resolve(deps.ConfigDir)
	client := tutorials.NewClient(tutorials.ClientConfig{Token: token})
	raw, err := client.FetchRawMarkdown(meta.Repo, branch, meta.Slug)
	if err != nil {
		return nil, fmt.Errorf("fetch tutorial: %w", err)
	}

	tut, err = tutorials.Parse(raw, meta.Slug, meta.Repo)
	if err != nil {
		return nil, fmt.Errorf("parse tutorial: %w", err)
	}

	_ = tutorials.SaveContent(deps.CacheDir, tut)
	return tut, nil
}

func resolveBranch(deps Deps, repo string) string {
	repos, _ := tutorials.LoadRepoInfo(deps.CacheDir)
	for _, r := range repos {
		if r.Name == repo {
			return r.DefaultBranch
		}
	}
	return "main"
}

type progressResult struct {
	Slug     string           `json:"slug"`
	Progress progressSnapshot `json:"progress"`
}

func updateTutorialProgressHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		slug, err := req.RequireString("slug")
		if err != nil {
			return mcp.NewToolResultError("slug parameter is required"), nil
		}
		if err := tutorials.ValidateSlug(slug); err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}

		args := req.GetArguments()
		stepsRaw, ok := args["completed_steps"]
		if !ok {
			return mcp.NewToolResultError("completed_steps parameter is required"), nil
		}
		stepsArr, ok := stepsRaw.([]any)
		if !ok {
			return mcp.NewToolResultError("completed_steps must be an array of integers"), nil
		}
		var completedSteps []int
		for _, v := range stepsArr {
			n, ok := v.(float64)
			if !ok {
				return mcp.NewToolResultError("completed_steps must be an array of integers"), nil
			}
			completedSteps = append(completedSteps, int(n))
		}

		currentStep := req.GetInt("current_step", 0)

		if deps.HostedClient != nil && deps.HostedClient.HasAuth() {
			if res, ok := updateTutorialProgressHosted(ctx, deps, slug, completedSteps, currentStep); ok {
				return res, nil
			}
		}

		meta := tutorials.FindBySlug(deps.TutorialIndex, slug)
		if meta == nil {
			return mcp.NewToolResultError(fmt.Sprintf("Tutorial %q not found.", slug)), nil
		}

		tut, err := loadOrFetchTutorial(deps, meta)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to load tutorial: %v", err)), nil
		}

		p, err := tutorials.MergeCompletedSteps(deps.DataDir, slug, completedSteps, currentStep, len(tut.Steps))
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to update progress: %v", err)), nil
		}

		result := progressResult{
			Slug: slug,
			Progress: progressSnapshot{
				CompletedSteps: p.CompletedSteps,
				CurrentStep:    p.CurrentStep,
				TotalSteps:     len(tut.Steps),
				StartedAt:      p.StartedAt.Format("2006-01-02T15:04:05Z"),
				LastAccessed:   p.LastAccessed.Format("2006-01-02T15:04:05Z"),
			},
		}
		b, _ := json.Marshal(result)
		return mcp.NewToolResultText(string(b)), nil
	}
}

type tutorialProgressResult struct {
	Slug     string           `json:"slug"`
	Title    string           `json:"title"`
	Progress progressSnapshot `json:"progress"`
}

func getTutorialProgressHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		slug := req.GetString("slug", "")
		if slug != "" {
			if err := tutorials.ValidateSlug(slug); err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
		}

		if deps.HostedClient != nil && deps.HostedClient.HasAuth() {
			if res, ok := getTutorialProgressHosted(ctx, deps, slug); ok {
				return res, nil
			}
		}

		if slug != "" {
			p, err := tutorials.GetProgress(deps.DataDir, slug)
			if err != nil {
				return mcp.NewToolResultError(fmt.Sprintf("Failed to load progress: %v", err)), nil
			}
			if p == nil {
				return mcp.NewToolResultError(fmt.Sprintf("No progress found for tutorial %q.", slug)), nil
			}
			title := slug
			if m := tutorials.FindBySlug(deps.TutorialIndex, slug); m != nil {
				title = m.Title
			}
			result := tutorialProgressResult{
				Slug:  slug,
				Title: title,
				Progress: progressSnapshot{
					CompletedSteps: p.CompletedSteps,
					CurrentStep:    p.CurrentStep,
					TotalSteps:     p.TotalSteps,
					StartedAt:      p.StartedAt.Format("2006-01-02T15:04:05Z"),
					LastAccessed:   p.LastAccessed.Format("2006-01-02T15:04:05Z"),
				},
			}
			b, _ := json.Marshal(result)
			return mcp.NewToolResultText(string(b)), nil
		}

		all, err := tutorials.LoadProgress(deps.DataDir)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to load progress: %v", err)), nil
		}

		var items []tutorialProgressResult
		for slug, p := range all {
			title := slug
			if m := tutorials.FindBySlug(deps.TutorialIndex, slug); m != nil {
				title = m.Title
			}
			items = append(items, tutorialProgressResult{
				Slug:  slug,
				Title: title,
				Progress: progressSnapshot{
					CompletedSteps: p.CompletedSteps,
					CurrentStep:    p.CurrentStep,
					TotalSteps:     p.TotalSteps,
					StartedAt:      p.StartedAt.Format("2006-01-02T15:04:05Z"),
					LastAccessed:   p.LastAccessed.Format("2006-01-02T15:04:05Z"),
				},
			})
		}

		sort.Slice(items, func(i, j int) bool {
			return items[i].Progress.LastAccessed > items[j].Progress.LastAccessed
		})

		return wrapResults(items, len(items), len(items), "tutorial progress entries", ""), nil
	}
}

type activeTutorialResult struct {
	Slug           string `json:"slug"`
	Title          string `json:"title"`
	CompletedSteps []int  `json:"completed_steps"`
	TotalSteps     int    `json:"total_steps"`
	LastAccessed   string `json:"last_accessed"`
}

func listActiveTutorialsHandler(deps Deps) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		limit := clampLimit(req.GetInt("limit", 10), 10, 50)

		if deps.HostedClient != nil && deps.HostedClient.HasAuth() {
			if hosted, err := deps.HostedClient.GetMyTutorials(ctx, "in_progress", limit); err == nil {
				items := make([]activeTutorialResult, 0, len(hosted))
				for _, h := range hosted {
					steps := h.CompletedSteps
					if steps == nil {
						steps = []int{}
					}
					title := h.Title
					if title == "" {
						title = h.Slug
					}
					items = append(items, activeTutorialResult{
						Slug:           h.Slug,
						Title:          title,
						CompletedSteps: steps,
						TotalSteps:     h.TotalSteps,
						LastAccessed:   h.LastActivityAt,
					})
				}
				return wrapResults(items, len(items), len(items), "active tutorials", ""), nil
			}
		}

		all, err := tutorials.LoadProgress(deps.DataDir)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("Failed to load progress: %v", err)), nil
		}

		var items []activeTutorialResult
		for slug, p := range all {
			if p.CompletedAt != nil {
				continue
			}
			title := slug
			if m := tutorials.FindBySlug(deps.TutorialIndex, slug); m != nil {
				title = m.Title
			}
			items = append(items, activeTutorialResult{
				Slug:           slug,
				Title:          title,
				CompletedSteps: p.CompletedSteps,
				TotalSteps:     p.TotalSteps,
				LastAccessed:   p.LastAccessed.Format("2006-01-02T15:04:05Z"),
			})
		}

		sort.Slice(items, func(i, j int) bool {
			return items[i].LastAccessed > items[j].LastAccessed
		})

		total := len(items)
		if limit < total {
			items = items[:limit]
		}
		return wrapResults(items, total, len(items), "active tutorials", ""), nil
	}
}

func updateTutorialProgressHosted(ctx context.Context, deps Deps, slug string, completedSteps []int, currentStep int) (*mcp.CallToolResult, bool) {
	if len(completedSteps) == 0 {
		if err := deps.HostedClient.ResetTutorialProgress(ctx, slug); err != nil {
			return nil, false
		}
		if currentStep <= 0 {
			currentStep = 1
		}
		res := progressResult{
			Slug: slug,
			Progress: progressSnapshot{
				CompletedSteps: []int{},
				CurrentStep:    currentStep,
			},
		}
		b, _ := json.Marshal(res)
		return mcp.NewToolResultText(string(b)), true
	}

	var latest []int
	maxStep := 0
	for _, s := range completedSteps {
		if s > maxStep {
			maxStep = s
		}
		r, err := deps.HostedClient.CompleteStep(ctx, slug, s)
		if err != nil {
			return nil, false
		}
		if r != nil {
			latest = r.CompletedSteps
		}
	}
	if latest == nil {
		latest = completedSteps
	}
	if currentStep <= 0 {
		currentStep = maxStep + 1
	}

	totalSteps := 0
	if meta, err := deps.HostedClient.GetTutorialMeta(ctx, slug); err == nil && meta != nil {
		if meta.TotalSteps > 0 {
			totalSteps = meta.TotalSteps
		} else if len(meta.Steps) > 0 {
			totalSteps = len(meta.Steps)
		}
	}
	if totalSteps > 0 && deps.DataDir != "" {
		_, _ = tutorials.MergeCompletedSteps(deps.DataDir, slug, latest, currentStep, totalSteps)
	}

	res := progressResult{
		Slug: slug,
		Progress: progressSnapshot{
			CompletedSteps: latest,
			CurrentStep:    currentStep,
			TotalSteps:     totalSteps,
		},
	}
	b, _ := json.Marshal(res)
	return mcp.NewToolResultText(string(b)), true
}

func getTutorialProgressHosted(ctx context.Context, deps Deps, slug string) (*mcp.CallToolResult, bool) {
	if slug != "" {
		cs, err := deps.HostedClient.GetMyCompletedSteps(ctx, slug)
		if err != nil || cs == nil {
			return nil, false
		}
		title := slug
		totalSteps := 0
		if m := tutorials.FindBySlug(deps.TutorialIndex, slug); m != nil && m.Title != "" {
			title = m.Title
		}
		if meta, merr := deps.HostedClient.GetTutorialMeta(ctx, slug); merr == nil && meta != nil {
			if meta.Title != "" {
				title = meta.Title
			}
			if meta.TotalSteps > 0 {
				totalSteps = meta.TotalSteps
			} else if len(meta.Steps) > 0 {
				totalSteps = len(meta.Steps)
			}
		}
		maxCompleted := 0
		for _, s := range cs.CompletedSteps {
			if s > maxCompleted {
				maxCompleted = s
			}
		}
		curr := maxCompleted + 1
		if totalSteps > 0 && curr > totalSteps {
			curr = totalSteps
		}
		steps := cs.CompletedSteps
		if steps == nil {
			steps = []int{}
		}
		result := tutorialProgressResult{
			Slug:  cs.Slug,
			Title: title,
			Progress: progressSnapshot{
				CompletedSteps: steps,
				CurrentStep:    curr,
				TotalSteps:     totalSteps,
				LastAccessed:   cs.LastActivityAt,
			},
		}
		b, _ := json.Marshal(result)
		return mcp.NewToolResultText(string(b)), true
	}

	all, err := deps.HostedClient.GetMyTutorials(ctx, "all", 50)
	if err != nil {
		return nil, false
	}
	items := make([]tutorialProgressResult, 0, len(all))
	for _, h := range all {
		steps := h.CompletedSteps
		if steps == nil {
			steps = []int{}
		}
		maxCompleted := 0
		for _, s := range steps {
			if s > maxCompleted {
				maxCompleted = s
			}
		}
		curr := maxCompleted + 1
		if h.TotalSteps > 0 && curr > h.TotalSteps {
			curr = h.TotalSteps
		}
		title := h.Title
		if title == "" {
			title = h.Slug
		}
		items = append(items, tutorialProgressResult{
			Slug:  h.Slug,
			Title: title,
			Progress: progressSnapshot{
				CompletedSteps: steps,
				CurrentStep:    curr,
				TotalSteps:     h.TotalSteps,
				LastAccessed:   h.LastActivityAt,
			},
		})
	}
	return wrapResults(items, len(items), len(items), "tutorial progress entries", ""), true
}
