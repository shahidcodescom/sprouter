package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"sprouter/internal/auth"
	"sprouter/internal/db"
	"sprouter/internal/providers"
	"sprouter/internal/router"
)

// --- models ---

func (c *CLI) cmdModels(args []string) int {
	fs := c.newFlagSet("models", "Usage: sprouter models [--capability <tag>] [--language <lang>] [--url <base-url>] [--api-key <key>]")
	var (
		urlStr string
		apiKey string
		caps   stringSliceFlag
		langs  stringSliceFlag
	)
	fs.StringVar(&urlStr, "url", os.Getenv("SPROUTER_URL"), "Remote Sprouter server base URL (e.g. http://localhost:9091)")
	fs.StringVar(&apiKey, "api-key", os.Getenv("SPROUTER_API_KEY"), "Sprouter router API key (sk-gr-*) for remote server")
	fs.StringVar(&apiKey, "router-api-key", os.Getenv("SPROUTER_API_KEY"), "Alias for --api-key")
	fs.Var(&caps, "capability", "Filter by required capability (repeatable or comma-separated)")
	fs.Var(&caps, "capabilities", "Alias for --capability")
	fs.Var(&langs, "language", "Filter by supported language (repeatable or comma-separated)")
	fs.Var(&langs, "languages", "Alias for --language")
	if _, err := parseFlagsInterspersed(fs, args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	reqCaps := db.NormalizeCapabilities(caps)
	reqLangs := db.NormalizeLanguages(langs)

	if strings.TrimSpace(urlStr) != "" {
		return c.cmdModelsRemote(urlStr, apiKey, reqCaps, reqLangs)
	}

	database, _, err := c.openDB()
	if err != nil {
		return c.errf("open database: %v", err)
	}
	defer database.Close()

	settings, _ := database.GetSettings()
	thresh := 60
	if settings != nil {
		thresh = settings.AlertThresholdSec
	}
	routes, err := database.ListRoutesMetadata(thresh)
	if err != nil {
		return c.errf("list routes: %v", err)
	}

	models := []map[string]any{}
	if len(reqCaps) == 0 && len(reqLangs) == 0 {
		models = append(models, map[string]any{
			"id":       "router-auto",
			"object":   "model",
			"created":  time.Now().Unix(),
			"owned_by": "sprouter",
		})
	}
	modelIndex := map[string]int{}
	for _, rt := range routes {
		if !rt.Enabled || !rt.ProviderEnabled {
			continue
		}
		if !router.RouteSupportsRequirements(rt, reqCaps, reqLangs) {
			continue
		}
		if idx, exists := modelIndex[rt.ModelName]; exists {
			existingCaps, _ := models[idx]["capabilities"].([]string)
			combined := append(append([]string{}, existingCaps...), rt.Capabilities...)
			models[idx]["capabilities"] = db.NormalizeCapabilities(combined)
			continue
		}
		modelIndex[rt.ModelName] = len(models)
		models = append(models, map[string]any{
			"id":           rt.ModelName,
			"object":       "model",
			"created":      rt.CreatedAt.Unix(),
			"owned_by":     rt.ProviderName,
			"capabilities": rt.Capabilities,
		})
	}

	if c.Global.JSON {
		_ = c.printJSON(map[string]any{"object": "list", "data": models})
		return 0
	}
	c.printOpenAIModelsTable(models)
	return 0
}

func (c *CLI) cmdModelsRemote(baseURL, apiKey string, reqCaps, reqLangs []string) int {
	u := strings.TrimRight(strings.TrimSpace(baseURL), "/") + "/v1/models"
	q := url.Values{}
	if len(reqCaps) > 0 {
		q.Set("capabilities", strings.Join(reqCaps, ","))
	}
	if len(reqLangs) > 0 {
		q.Set("languages", strings.Join(reqLangs, ","))
	}
	if encoded := q.Encode(); encoded != "" {
		u += "?" + encoded
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return c.errf("build request: %v", err)
	}
	if strings.TrimSpace(apiKey) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
	}
	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return c.errf("request failed: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return c.errf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed struct {
		Object string           `json:"object"`
		Data   []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return c.errf("parse response: %v", err)
	}
	if c.Global.JSON {
		_ = c.printJSON(parsed)
		return 0
	}
	c.printOpenAIModelsTable(parsed.Data)
	return 0
}

func (c *CLI) printOpenAIModelsTable(models []map[string]any) {
	if c.Global.Quiet {
		for _, m := range models {
			fmt.Fprintf(c.Stdout, "%v\n", m["id"])
		}
		return
	}
	rows := make([][]string, 0, len(models))
	for _, m := range models {
		id, _ := m["id"].(string)
		ownedBy, _ := m["owned_by"].(string)
		var capsStr string
		switch cv := m["capabilities"].(type) {
		case []string:
			capsStr = strings.Join(cv, ",")
		case []any:
			parts := make([]string, 0, len(cv))
			for _, x := range cv {
				if s, ok := x.(string); ok {
					parts = append(parts, s)
				}
			}
			capsStr = strings.Join(parts, ",")
		}
		if capsStr == "" {
			capsStr = "-"
		}
		rows = append(rows, []string{id, ownedBy, capsStr})
	}
	c.printTable([]string{"ID", "OWNED BY", "CAPABILITIES"}, rows)
}

// --- chat ---

func (c *CLI) cmdChat(args []string) int {
	fs := c.newFlagSet("chat", "Usage: sprouter chat [flags] [prompt...]")
	var (
		prompt             string
		systemPrompt       string
		model              string
		routeID            optInt64
		caps               stringSliceFlag
		langs              stringSliceFlag
		useCase            string
		stream             bool
		showReasoning      bool
		temperature        optFloat64
		topP               optFloat64
		maxTokens          optInt
		stops              stringSliceFlag
		presencePenalty    optFloat64
		frequencyPenalty   optFloat64
		jsonMode           bool
		responseFormatJSON string
		toolsJSON          string
		toolChoice         string
		images             stringSliceFlag
		audios             stringSliceFlag
		files              stringSliceFlag
		videos             stringSliceFlag
		messagesJSON       string
		userField          string
		interactive        bool
		verbose            bool
		urlStr             string
		apiKey             string
		cacheMode          string
		cacheTTL           optDurationSec
	)

	fs.StringVar(&prompt, "prompt", "", "User prompt text (or pass as positional args / stdin)")
	fs.StringVar(&prompt, "p", "", "Shorthand for --prompt")
	fs.StringVar(&systemPrompt, "system", "", "System prompt")
	fs.StringVar(&systemPrompt, "s", "", "Shorthand for --system")
	fs.StringVar(&model, "model", "router-auto", "Model name or 'router-auto'")
	fs.StringVar(&model, "m", "router-auto", "Shorthand for --model")
	fs.Var(optInt64Flag{&routeID}, "route-id", "Pin/override specific route ID (local mode)")
	fs.Var(&caps, "capability", "Required capability (or 'auto'; repeatable/comma-separated)")
	fs.Var(&caps, "capabilities", "Alias for --capability")
	fs.StringVar(&useCase, "use-case", "", "Alias for --capability")
	fs.Var(&langs, "language", "Required language (or 'auto'; repeatable/comma-separated)")
	fs.Var(&langs, "languages", "Alias for --language")
	fs.BoolVar(&stream, "stream", false, "Stream response tokens in real time")
	fs.BoolVar(&showReasoning, "show-reasoning", false, "Print reasoning/thought tokens when present")
	fs.Var(optFloat64Flag{&temperature}, "temperature", "Sampling temperature")
	fs.Var(optFloat64Flag{&topP}, "top-p", "Nucleus sampling top_p")
	fs.Var(optIntFlag{&maxTokens}, "max-tokens", "Maximum completion tokens")
	fs.Var(&stops, "stop", "Stop sequence (repeatable)")
	fs.Var(optFloat64Flag{&presencePenalty}, "presence-penalty", "Presence penalty")
	fs.Var(optFloat64Flag{&frequencyPenalty}, "frequency-penalty", "Frequency penalty")
	fs.BoolVar(&jsonMode, "json-mode", false, "Request JSON object response_format")
	fs.StringVar(&responseFormatJSON, "response-format-json", "", "Custom response_format JSON (or @path)")
	fs.StringVar(&toolsJSON, "tools-json", "", "Tools definition JSON array (or @path)")
	fs.StringVar(&toolChoice, "tool-choice", "", "Tool choice string or JSON")
	fs.Var(&images, "image", "Attach image file path or URL (repeatable)")
	fs.Var(&audios, "audio", "Attach audio file path or URL (repeatable)")
	fs.Var(&files, "file", "Attach PDF/document file path (repeatable)")
	fs.Var(&files, "pdf", "Alias for --file")
	fs.Var(&videos, "video", "Attach video file path or URL (repeatable)")
	fs.StringVar(&messagesJSON, "messages-json", "", "Full OpenAI messages JSON array (or @path)")
	fs.StringVar(&userField, "user", "", "Optional OpenAI user identifier")
	fs.BoolVar(&interactive, "interactive", false, "Start interactive multi-turn chat REPL")
	fs.BoolVar(&interactive, "i", false, "Shorthand for --interactive")
	fs.BoolVar(&verbose, "verbose", false, "Print routing metadata (provider, model, latency, tokens) to stderr")
	fs.BoolVar(&verbose, "v", false, "Shorthand for --verbose")
	fs.StringVar(&urlStr, "url", os.Getenv("SPROUTER_URL"), "Remote Sprouter server base URL (uses /v1/chat/completions)")
	fs.StringVar(&apiKey, "api-key", os.Getenv("SPROUTER_API_KEY"), "Sprouter router API key (sk-gr-*)")
	fs.StringVar(&apiKey, "router-api-key", os.Getenv("SPROUTER_API_KEY"), "Alias for --api-key")
	fs.StringVar(&cacheMode, "cache", "", "Response cache header in remote mode: true | bypass")
	fs.Var(optDurationSecFlag{&cacheTTL}, "cache-ttl", "Response cache TTL in remote mode (e.g. 300, 5m)")

	pos, err := parseFlagsInterspersed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if prompt == "" && len(pos) > 0 {
		prompt = strings.Join(pos, " ")
	}
	if !interactive && prompt == "" && messagesJSON == "" && len(images) == 0 && len(audios) == 0 && len(files) == 0 && len(videos) == 0 {
		if isStdinPiped(c.Stdin) {
			stdinText, sErr := c.readStdinAll()
			if sErr != nil {
				return c.errf("read stdin: %v", sErr)
			}
			prompt = stdinText
		}
	}

	if useCase != "" {
		caps = append(caps, useCase)
	}

	baseReq := providers.ChatCompletionRequest{
		Model:  strings.TrimSpace(model),
		Stream: stream,
		User:   strings.TrimSpace(userField),
	}
	if baseReq.Model == "" {
		baseReq.Model = "router-auto"
	}
	if temperature.Set {
		v := temperature.Val
		baseReq.Temperature = &v
	}
	if topP.Set {
		v := topP.Val
		baseReq.TopP = &v
	}
	if maxTokens.Set {
		v := maxTokens.Val
		baseReq.MaxTokens = &v
	}
	if len(stops) == 1 {
		baseReq.Stop = stops[0]
	} else if len(stops) > 1 {
		baseReq.Stop = []string(stops)
	}
	if presencePenalty.Set {
		v := presencePenalty.Val
		baseReq.PresencePenalty = &v
	}
	if frequencyPenalty.Set {
		v := frequencyPenalty.Val
		baseReq.FrequencyPenalty = &v
	}
	if jsonMode {
		baseReq.ResponseFormat = map[string]any{"type": "json_object"}
	} else if strings.TrimSpace(responseFormatJSON) != "" {
		var rf any
		if err := parseJSONOrAtFile(responseFormatJSON, &rf); err != nil {
			return c.errf("invalid --response-format-json: %v", err)
		}
		baseReq.ResponseFormat = rf
	}
	if strings.TrimSpace(toolsJSON) != "" {
		var tools any
		if err := parseJSONOrAtFile(toolsJSON, &tools); err != nil {
			return c.errf("invalid --tools-json: %v", err)
		}
		baseReq.Tools = tools
	}
	if strings.TrimSpace(toolChoice) != "" {
		tc := strings.TrimSpace(toolChoice)
		if strings.HasPrefix(tc, "{") || strings.HasPrefix(tc, "\"") {
			var parsed any
			if err := json.Unmarshal([]byte(tc), &parsed); err != nil {
				return c.errf("invalid --tool-choice JSON: %v", err)
			}
			baseReq.ToolChoice = parsed
		} else {
			baseReq.ToolChoice = tc
		}
	}

	var overrideRoutePtr *int64
	if routeID.Set && routeID.Val > 0 {
		v := routeID.Val
		overrideRoutePtr = &v
	}

	opts := chatExecOpts{
		URL:           strings.TrimSpace(urlStr),
		APIKey:        strings.TrimSpace(apiKey),
		RouteID:       overrideRoutePtr,
		RawCaps:       []string(caps),
		RawLangs:      []string(langs),
		ShowReasoning: showReasoning,
		Verbose:       verbose,
		CacheMode:     strings.TrimSpace(cacheMode),
		CacheTTLSec:   int(cacheTTL.Val),
	}

	if interactive {
		return c.runInteractiveChat(baseReq, systemPrompt, opts)
	}

	msgs, err := buildChatMessages(messagesJSON, systemPrompt, prompt, images, audios, files, videos)
	if err != nil {
		return c.errf("%v", err)
	}
	if len(msgs) == 0 {
		return c.errf("prompt or --messages-json is required (or pass --interactive)")
	}
	baseReq.Messages = msgs

	return c.executeSingleChat(baseReq, opts)
}

type chatExecOpts struct {
	URL           string
	APIKey        string
	RouteID       *int64
	RawCaps       []string
	RawLangs      []string
	ShowReasoning bool
	Verbose       bool
	CacheMode     string
	CacheTTLSec   int
}

func buildChatMessages(messagesJSON, systemPrompt, prompt string, images, audios, files, videos []string) ([]providers.ChatMessage, error) {
	if strings.TrimSpace(messagesJSON) != "" {
		var msgs []providers.ChatMessage
		if err := parseJSONOrAtFile(messagesJSON, &msgs); err != nil {
			return nil, fmt.Errorf("invalid --messages-json: %w", err)
		}
		return msgs, nil
	}

	var msgs []providers.ChatMessage
	if strings.TrimSpace(systemPrompt) != "" {
		msgs = append(msgs, providers.ChatMessage{Role: "system", Content: systemPrompt})
	}

	hasMedia := len(images) > 0 || len(audios) > 0 || len(files) > 0 || len(videos) > 0
	if !hasMedia {
		if strings.TrimSpace(prompt) == "" {
			return nil, nil
		}
		msgs = append(msgs, providers.ChatMessage{Role: "user", Content: prompt})
		return msgs, nil
	}

	parts := make([]map[string]any, 0, 1+len(images)+len(audios)+len(files)+len(videos))
	if strings.TrimSpace(prompt) != "" {
		parts = append(parts, map[string]any{"type": "text", "text": prompt})
	}
	for _, img := range images {
		u, err := loadMediaAsDataOrURL(img, "image/png")
		if err != nil {
			return nil, fmt.Errorf("image %q: %w", img, err)
		}
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": u},
		})
	}
	for _, aud := range audios {
		part, err := buildAudioPart(aud)
		if err != nil {
			return nil, fmt.Errorf("audio %q: %w", aud, err)
		}
		parts = append(parts, part)
	}
	for _, f := range files {
		part, err := buildFilePart(f)
		if err != nil {
			return nil, fmt.Errorf("file %q: %w", f, err)
		}
		parts = append(parts, part)
	}
	for _, vid := range videos {
		u, err := loadMediaAsDataOrURL(vid, "video/mp4")
		if err != nil {
			return nil, fmt.Errorf("video %q: %w", vid, err)
		}
		parts = append(parts, map[string]any{
			"type":      "video_url",
			"video_url": map[string]any{"url": u},
		})
	}

	msgs = append(msgs, providers.ChatMessage{Role: "user", Content: parts})
	return msgs, nil
}

func isRemoteOrDataURI(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:")
}

func loadMediaAsDataOrURL(src, fallbackMime string) (string, error) {
	src = strings.TrimSpace(src)
	if isRemoteOrDataURI(src) {
		return src, nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return "", err
	}
	mime := providers.InferMimeFromURLOrName(src, fallbackMime)
	return fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(b)), nil
}

func buildAudioPart(src string) (map[string]any, error) {
	src = strings.TrimSpace(src)
	if isRemoteOrDataURI(src) {
		if mime, b64, ok := providers.ParseDataURI(src); ok {
			return map[string]any{
				"type": "input_audio",
				"input_audio": map[string]any{
					"data":   b64,
					"format": providers.MimeToAudioFormat(mime),
				},
			}, nil
		}
		return map[string]any{
			"type":      "audio_url",
			"audio_url": map[string]any{"url": src},
		}, nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	mime := providers.InferMimeFromURLOrName(src, "audio/mp3")
	return map[string]any{
		"type": "input_audio",
		"input_audio": map[string]any{
			"data":   base64.StdEncoding.EncodeToString(b),
			"format": providers.MimeToAudioFormat(mime),
		},
	}, nil
}

func buildFilePart(src string) (map[string]any, error) {
	src = strings.TrimSpace(src)
	if isRemoteOrDataURI(src) {
		if _, _, ok := providers.ParseDataURI(src); ok {
			return map[string]any{
				"type": "file",
				"file": map[string]any{
					"filename":  "document.pdf",
					"file_data": src,
				},
			}, nil
		}
		return map[string]any{
			"type": "file",
			"file": map[string]any{
				"filename": filepath.Base(src),
				"file_url": src,
			},
		}, nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return nil, err
	}
	mime := providers.InferMimeFromURLOrName(src, "application/pdf")
	dataURI := fmt.Sprintf("data:%s;base64,%s", mime, base64.StdEncoding.EncodeToString(b))
	return map[string]any{
		"type": "file",
		"file": map[string]any{
			"filename":  filepath.Base(src),
			"file_data": dataURI,
		},
	}, nil
}

func (c *CLI) executeSingleChat(req providers.ChatCompletionRequest, opts chatExecOpts) int {
	_, exitCode := c.executeChatReturnAssistant(req, opts)
	return exitCode
}

func (c *CLI) executeChatReturnAssistant(req providers.ChatCompletionRequest, opts chatExecOpts) (string, int) {
	if opts.URL != "" {
		return c.executeChatRemote(req, opts)
	}
	return c.executeChatLocal(req, opts)
}

func (c *CLI) executeChatLocal(req providers.ChatCompletionRequest, opts chatExecOpts) (string, int) {
	database, cfg, err := c.openDB()
	if err != nil {
		return "", c.errf("open database: %v", err)
	}
	defer database.Close()

	var apiKeyID *int64
	if opts.APIKey != "" {
		k, kErr := database.LookupAPIKeyByHash(auth.HashToken(opts.APIKey))
		if kErr != nil {
			return "", c.errf("invalid --api-key: %v", kErr)
		}
		database.TouchAPIKey(k.ID)
		id := k.ID
		apiKeyID = &id
	}

	settings, _ := database.GetSettings()
	timeout := time.Duration(cfg.RequestTimeoutSec) * time.Second
	if settings != nil && settings.RequestTimeoutSec > 0 {
		timeout = time.Duration(settings.RequestTimeoutSec) * time.Second
	}

	reg := providers.NewRegistry(timeout)
	reg.SetSiteBaseURL(cfg.SiteBaseURL)
	eng := router.NewEngine(database, reg)

	reqCaps := router.ResolveCapabilities(req, opts.RawCaps)
	reqLangs := router.ResolveLanguages(req, opts.RawLangs)
	routeOpts := router.RouteOptions{
		PreferredRouteID: opts.RouteID,
		Capabilities:     reqCaps,
		Languages:        reqLangs,
	}

	streamingAllowed := settings == nil || settings.StreamingEnabled
	if req.Stream && streamingAllowed && !c.Global.JSON {
		sr, sErr := eng.ExecuteChatStreamWithOptions(context.Background(), apiKeyID, req, routeOpts)
		if sErr != nil {
			return "", c.errf("%v", sErr)
		}
		defer sr.Stream.Close()

		var contentBuf strings.Builder
		var promptTok, compTok int
		inReasoning := false
		handleChunk := func(ch *providers.ChatCompletionChunk) {
			if ch == nil {
				return
			}
			if ch.Usage != nil {
				promptTok = ch.Usage.PromptTokens
				compTok = ch.Usage.CompletionTokens
			}
			if len(ch.Choices) == 0 {
				return
			}
			d := ch.Choices[0].Delta
			reasoning := d.ReasoningContent
			if reasoning == "" {
				reasoning = d.Reasoning
			}
			if opts.ShowReasoning && reasoning != "" {
				if !inReasoning {
					fmt.Fprint(c.Stderr, "[reasoning] ")
					inReasoning = true
				}
				fmt.Fprint(c.Stderr, reasoning)
			}
			if d.Content != "" {
				if inReasoning {
					fmt.Fprintln(c.Stderr)
					inReasoning = false
				}
				fmt.Fprint(c.Stdout, d.Content)
				contentBuf.WriteString(d.Content)
			}
		}

		if sr.Stream.FirstChunk != nil {
			handleChunk(sr.Stream.FirstChunk)
		}
		var streamErr error
		for {
			ch, nErr := sr.Stream.Next()
			if nErr == io.EOF {
				break
			}
			if nErr != nil {
				streamErr = nErr
				break
			}
			handleChunk(ch)
		}
		if inReasoning {
			fmt.Fprintln(c.Stderr)
		}
		if contentBuf.Len() > 0 {
			fmt.Fprintln(c.Stdout)
		}

		latMs := time.Since(sr.StartTime).Milliseconds()
		rid := sr.Route.ID
		errMsg := ""
		succ := streamErr == nil
		if streamErr != nil {
			errMsg = streamErr.Error()
		}
		_ = database.InsertRequestLog(db.RequestLog{
			APIKeyID:              apiKeyID,
			RequestedModel:        req.Model,
			RequestedCapabilities: sr.RequestedCapabilities,
			RoutedRouteID:         &rid,
			ProviderName:          sr.Route.ProviderName,
			ActualModel:           sr.Route.ModelName,
			StatusCode:            200,
			Success:               succ,
			Attempts:              sr.Attempts,
			FallbackChain:         sr.FallbackChain,
			LatencyMs:             latMs,
			PromptTokens:          promptTok,
			CompletionTokens:      compTok,
			ErrorMessage:          errMsg,
		})
		if streamErr != nil {
			return contentBuf.String(), c.errf("stream error: %v", streamErr)
		}
		if opts.Verbose {
			fmt.Fprintf(c.Stderr, "[router] provider=%s model=%s attempts=%d latency=%dms tokens=%d/%d\n",
				sr.Route.ProviderName, sr.Route.ModelName, sr.Attempts, latMs, promptTok, compTok)
		}
		return contentBuf.String(), 0
	}

	req.Stream = false
	res, err := eng.ExecuteChatWithOptions(context.Background(), apiKeyID, req, routeOpts)
	if err != nil {
		return "", c.errf("%v", err)
	}
	if opts.Verbose {
		var pTok, cTok int
		if res.Response != nil && res.Response.Usage != nil {
			pTok = res.Response.Usage.PromptTokens
			cTok = res.Response.Usage.CompletionTokens
		}
		fmt.Fprintf(c.Stderr, "[router] provider=%s model=%s attempts=%d latency=%dms tokens=%d/%d\n",
			res.Route.ProviderName, res.Route.ModelName, res.Attempts, res.LatencyMs, pTok, cTok)
	}
	if c.Global.JSON {
		_ = c.printJSON(res.Response)
		if res.Response != nil && len(res.Response.Choices) > 0 {
			return providers.ExtractTextContent(res.Response.Choices[0].Message.Content), 0
		}
		return "", 0
	}

	outText := c.renderCompletionResponse(res.Response, opts.ShowReasoning)
	return outText, 0
}

func (c *CLI) executeChatRemote(req providers.ChatCompletionRequest, opts chatExecOpts) (string, int) {
	endpoint := strings.TrimRight(opts.URL, "/") + "/v1/chat/completions"

	payloadMap := map[string]any{}
	b, _ := json.Marshal(req)
	_ = json.Unmarshal(b, &payloadMap)
	if len(opts.RawCaps) > 0 {
		payloadMap["capabilities"] = opts.RawCaps
	}
	if len(opts.RawLangs) > 0 {
		payloadMap["languages"] = opts.RawLangs
	}

	bodyBytes, err := json.Marshal(payloadMap)
	if err != nil {
		return "", c.errf("marshal request: %v", err)
	}
	httpReq, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return "", c.errf("build request: %v", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if opts.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+opts.APIKey)
	}
	if opts.CacheMode != "" {
		httpReq.Header.Set("X-Router-Cache", opts.CacheMode)
	}
	if opts.CacheTTLSec > 0 {
		httpReq.Header.Set("X-Router-Cache-TTL", strconv.Itoa(opts.CacheTTLSec))
	}

	client := &http.Client{Timeout: 0}
	t0 := time.Now()
	resp, err := client.Do(httpReq)
	if err != nil {
		return "", c.errf("request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(resp.Body)
		return "", c.errf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "text/event-stream") && !c.Global.JSON {
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		var contentBuf strings.Builder
		inReasoning := false
		for scanner.Scan() {
			line := scanner.Text()
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if data == "" || data == "[DONE]" {
				continue
			}
			var ch providers.ChatCompletionChunk
			if json.Unmarshal([]byte(data), &ch) != nil || len(ch.Choices) == 0 {
				continue
			}
			d := ch.Choices[0].Delta
			reasoning := d.ReasoningContent
			if reasoning == "" {
				reasoning = d.Reasoning
			}
			if opts.ShowReasoning && reasoning != "" {
				if !inReasoning {
					fmt.Fprint(c.Stderr, "[reasoning] ")
					inReasoning = true
				}
				fmt.Fprint(c.Stderr, reasoning)
			}
			if d.Content != "" {
				if inReasoning {
					fmt.Fprintln(c.Stderr)
					inReasoning = false
				}
				fmt.Fprint(c.Stdout, d.Content)
				contentBuf.WriteString(d.Content)
			}
		}
		if inReasoning {
			fmt.Fprintln(c.Stderr)
		}
		if contentBuf.Len() > 0 {
			fmt.Fprintln(c.Stdout)
		}
		if err := scanner.Err(); err != nil {
			return contentBuf.String(), c.errf("stream read error: %v", err)
		}
		if opts.Verbose {
			c.printRemoteRouterHeaders(resp.Header, time.Since(t0).Milliseconds())
		}
		return contentBuf.String(), 0
	}

	respBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", c.errf("read response: %v", err)
	}
	var parsed providers.ChatCompletionResponse
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", c.errf("parse response: %v", err)
	}
	if opts.Verbose {
		c.printRemoteRouterHeaders(resp.Header, time.Since(t0).Milliseconds())
	}
	if c.Global.JSON {
		_ = c.printJSON(parsed)
		if len(parsed.Choices) > 0 {
			return providers.ExtractTextContent(parsed.Choices[0].Message.Content), 0
		}
		return "", 0
	}
	return c.renderCompletionResponse(&parsed, opts.ShowReasoning), 0
}

func (c *CLI) printRemoteRouterHeaders(h http.Header, latMs int64) {
	fmt.Fprintf(c.Stderr, "[router] provider=%s model=%s attempts=%s cache=%s latency=%dms\n",
		h.Get("X-Router-Provider"), h.Get("X-Router-Model"), h.Get("X-Router-Attempts"), h.Get("X-Router-Cache"), latMs)
}

func (c *CLI) renderCompletionResponse(resp *providers.ChatCompletionResponse, showReasoning bool) string {
	if resp == nil || len(resp.Choices) == 0 {
		return ""
	}
	msg := resp.Choices[0].Message
	text := providers.ExtractTextContent(msg.Content)
	if msg.ToolCalls != nil {
		tcBytes, _ := json.MarshalIndent(msg.ToolCalls, "", "  ")
		if text != "" {
			fmt.Fprintln(c.Stdout, text)
		}
		fmt.Fprintf(c.Stdout, "%s\n", tcBytes)
		return text
	}
	if showReasoning {
		// Check if Content itself holds reasoning or standard text
		if text != "" {
			fmt.Fprintln(c.Stdout, text)
		}
	} else if text != "" {
		fmt.Fprintln(c.Stdout, text)
	}
	return text
}

func (c *CLI) runInteractiveChat(baseReq providers.ChatCompletionRequest, systemPrompt string, opts chatExecOpts) int {
	fmt.Fprintf(c.Stderr, "Sprouter Interactive Chat (model=%s). Commands: /exit, /clear, /model <name>, /caps <tags>, /lang <tags>\n", baseReq.Model)
	var history []providers.ChatMessage
	if strings.TrimSpace(systemPrompt) != "" {
		history = append(history, providers.ChatMessage{Role: "system", Content: systemPrompt})
	}

	scanner := bufio.NewScanner(c.Stdin)
	for {
		fmt.Fprint(c.Stderr, "\n> ")
		if !scanner.Scan() {
			break
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		switch {
		case line == "/exit" || line == "/quit":
			return 0
		case line == "/clear":
			history = nil
			if strings.TrimSpace(systemPrompt) != "" {
				history = append(history, providers.ChatMessage{Role: "system", Content: systemPrompt})
			}
			fmt.Fprintln(c.Stderr, "Cleared conversation history.")
			continue
		case strings.HasPrefix(line, "/model "):
			baseReq.Model = strings.TrimSpace(strings.TrimPrefix(line, "/model "))
			fmt.Fprintf(c.Stderr, "Model set to %s\n", baseReq.Model)
			continue
		case strings.HasPrefix(line, "/caps "):
			raw := strings.TrimSpace(strings.TrimPrefix(line, "/caps "))
			if raw == "none" || raw == "-" {
				opts.RawCaps = nil
			} else {
				opts.RawCaps = []string{raw}
			}
			fmt.Fprintf(c.Stderr, "Capabilities set to %v\n", opts.RawCaps)
			continue
		case strings.HasPrefix(line, "/lang "):
			raw := strings.TrimSpace(strings.TrimPrefix(line, "/lang "))
			if raw == "none" || raw == "-" {
				opts.RawLangs = nil
			} else {
				opts.RawLangs = []string{raw}
			}
			fmt.Fprintf(c.Stderr, "Languages set to %v\n", opts.RawLangs)
			continue
		}

		history = append(history, providers.ChatMessage{Role: "user", Content: line})
		req := baseReq
		req.Messages = history
		reply, code := c.executeChatReturnAssistant(req, opts)
		if code != 0 {
			// Pop failed user turn so history stays clean
			history = history[:len(history)-1]
			continue
		}
		if reply != "" {
			history = append(history, providers.ChatMessage{Role: "assistant", Content: reply})
		}
	}
	return 0
}
