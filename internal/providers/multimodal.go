package providers

import (
	"fmt"
	"path"
	"strings"
)

const (
	MediaKindText  = "text"
	MediaKindImage = "image"
	MediaKindAudio = "audio"
	MediaKindPDF   = "pdf"
	MediaKindVideo = "video"
)

// MediaPart represents a normalized content part extracted from an OpenAI-compatible
// or multi-provider message content array.
type MediaPart struct {
	Kind        string
	Text        string
	MimeType    string
	Base64Data  string
	URL         string
	Filename    string
	Detail      string
	AudioFormat string
	FileID      string
}

func strField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ParseDataURI parses a data:<mime>[;...];base64,<data> URI into its MIME type and raw base64 payload.
func ParseDataURI(s string) (mimeType, base64Data string, ok bool) {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(strings.ToLower(trimmed), "data:") {
		return "", "", false
	}
	commaIdx := strings.IndexByte(trimmed, ',')
	if commaIdx < 0 {
		return "", "", false
	}
	meta := trimmed[5:commaIdx]
	payload := strings.TrimSpace(trimmed[commaIdx+1:])
	if payload == "" {
		return "", "", false
	}
	parts := strings.Split(meta, ";")
	mimeType = strings.ToLower(strings.TrimSpace(parts[0]))
	hasBase64 := false
	for _, p := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(p), "base64") {
			hasBase64 = true
		}
	}
	if !hasBase64 {
		return "", "", false
	}
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	return mimeType, payload, true
}

func AudioFormatToMime(format string) string {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "mp3", "mpeg":
		return "audio/mpeg"
	case "wav", "wave":
		return "audio/wav"
	case "ogg", "oga":
		return "audio/ogg"
	case "opus":
		return "audio/opus"
	case "flac":
		return "audio/flac"
	case "m4a", "mp4":
		return "audio/mp4"
	case "aac":
		return "audio/aac"
	case "webm":
		return "audio/webm"
	case "aiff":
		return "audio/aiff"
	case "":
		return "audio/mpeg"
	default:
		return "audio/" + strings.ToLower(strings.TrimSpace(format))
	}
}

func MimeToAudioFormat(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return "wav"
	case "audio/ogg":
		return "ogg"
	case "audio/opus":
		return "opus"
	case "audio/flac":
		return "flac"
	case "audio/mp4", "audio/m4a", "audio/x-m4a":
		return "m4a"
	case "audio/aac":
		return "aac"
	case "audio/webm":
		return "webm"
	default:
		if strings.HasPrefix(strings.ToLower(mime), "audio/") {
			return strings.TrimPrefix(strings.ToLower(mime), "audio/")
		}
		return "mp3"
	}
}

func InferMimeFromURLOrName(raw string, fallback string) string {
	clean := strings.ToLower(strings.TrimSpace(raw))
	if q := strings.IndexAny(clean, "?#"); q >= 0 {
		clean = clean[:q]
	}
	ext := strings.ToLower(path.Ext(clean))
	switch ext {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".gif":
		return "image/gif"
	case ".pdf":
		return "application/pdf"
	case ".mp3":
		return "audio/mpeg"
	case ".wav":
		return "audio/wav"
	case ".ogg", ".oga":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".flac":
		return "audio/flac"
	case ".aac":
		return "audio/aac"
	case ".mp4":
		return "video/mp4"
	case ".webm":
		return "video/webm"
	case ".mov":
		return "video/quicktime"
	case ".mkv":
		return "video/x-matroska"
	case ".avi":
		return "video/x-msvideo"
	default:
		return fallback
	}
}

func mediaKindFromMime(mime string, fallback string) string {
	m := strings.ToLower(strings.TrimSpace(mime))
	switch {
	case m == "application/pdf":
		return MediaKindPDF
	case strings.HasPrefix(m, "image/"):
		return MediaKindImage
	case strings.HasPrefix(m, "audio/"):
		return MediaKindAudio
	case strings.HasPrefix(m, "video/"):
		return MediaKindVideo
	default:
		return fallback
	}
}

func parseURLOrData(raw, defaultMime, defaultKind string) (kind, mime, b64, urlStr string) {
	if m, d, ok := ParseDataURI(raw); ok {
		return mediaKindFromMime(m, defaultKind), m, d, ""
	}
	inferred := InferMimeFromURLOrName(raw, defaultMime)
	return mediaKindFromMime(inferred, defaultKind), inferred, "", raw
}

// ParseContentParts normalizes ChatMessage.Content (string or []any multimodal parts)
// into a slice of MediaPart structs.
func ParseContentParts(content any) []MediaPart {
	switch v := content.(type) {
	case nil:
		return nil
	case string:
		if v == "" {
			return nil
		}
		return []MediaPart{{Kind: MediaKindText, Text: v}}
	case []any:
		out := make([]MediaPart, 0, len(v))
		for _, item := range v {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if part, ok := parseSinglePartMap(m); ok {
				out = append(out, part)
			}
		}
		return out
	case []map[string]any:
		out := make([]MediaPart, 0, len(v))
		for _, m := range v {
			if part, ok := parseSinglePartMap(m); ok {
				out = append(out, part)
			}
		}
		return out
	default:
		return nil
	}
}

func parseSinglePartMap(m map[string]any) (MediaPart, bool) {
	partType := strings.ToLower(strings.TrimSpace(strField(m, "type")))
	switch partType {
	case "text", "input_text":
		txt, _ := m["text"].(string)
		return MediaPart{Kind: MediaKindText, Text: txt}, true

	case "image_url", "input_image", "image":
		var rawURL, detail, mime, b64 string
		if imgObj, ok := m["image_url"].(map[string]any); ok {
			rawURL = strField(imgObj, "url")
			detail = strField(imgObj, "detail")
		} else if s, ok := m["image_url"].(string); ok {
			rawURL = strings.TrimSpace(s)
		}
		if rawURL == "" {
			if srcObj, ok := m["source"].(map[string]any); ok {
				srcType := strings.ToLower(strField(srcObj, "type"))
				mime = strField(srcObj, "media_type", "mime_type")
				b64 = strField(srcObj, "data")
				rawURL = strField(srcObj, "url")
				if srcType == "base64" && b64 != "" {
					if mime == "" {
						mime = "image/png"
					}
					return MediaPart{
						Kind:       mediaKindFromMime(mime, MediaKindImage),
						MimeType:   mime,
						Base64Data: b64,
						Detail:     detail,
					}, true
				}
			}
		}
		if rawURL == "" {
			rawURL = strField(m, "url", "image")
		}
		if rawURL == "" {
			b64 = strField(m, "data")
			mime = strField(m, "mime_type", "media_type")
			if b64 != "" {
				if parsedMime, parsedData, ok := ParseDataURI(b64); ok {
					mime, b64 = parsedMime, parsedData
				} else if mime == "" {
					mime = "image/png"
				}
				return MediaPart{
					Kind:       mediaKindFromMime(mime, MediaKindImage),
					MimeType:   mime,
					Base64Data: b64,
					Detail:     detail,
				}, true
			}
			return MediaPart{}, false
		}
		kind, inferredMime, parsedB64, urlStr := parseURLOrData(rawURL, "image/png", MediaKindImage)
		return MediaPart{
			Kind:       kind,
			MimeType:   inferredMime,
			Base64Data: parsedB64,
			URL:        urlStr,
			Detail:     detail,
		}, true

	case "input_audio", "audio", "audio_url":
		var dataStr, format, urlStr, mime string
		if audObj, ok := m["input_audio"].(map[string]any); ok {
			dataStr = strField(audObj, "data")
			format = strField(audObj, "format")
			urlStr = strField(audObj, "url")
		} else if audObj, ok := m["audio"].(map[string]any); ok {
			dataStr = strField(audObj, "data")
			format = strField(audObj, "format")
			urlStr = strField(audObj, "url")
		} else if audObj, ok := m["audio_url"].(map[string]any); ok {
			urlStr = strField(audObj, "url")
		} else if s, ok := m["audio_url"].(string); ok {
			urlStr = strings.TrimSpace(s)
		}
		if dataStr == "" {
			dataStr = strField(m, "data")
		}
		if format == "" {
			format = strField(m, "format")
		}
		if urlStr == "" {
			urlStr = strField(m, "url")
		}
		mime = strField(m, "mime_type", "media_type")
		if dataStr != "" {
			if parsedMime, parsedB64, ok := ParseDataURI(dataStr); ok {
				return MediaPart{
					Kind:        MediaKindAudio,
					MimeType:    parsedMime,
					Base64Data:  parsedB64,
					AudioFormat: MimeToAudioFormat(parsedMime),
				}, true
			}
			if mime == "" {
				mime = AudioFormatToMime(format)
			}
			if format == "" {
				format = MimeToAudioFormat(mime)
			}
			return MediaPart{
				Kind:        MediaKindAudio,
				MimeType:    mime,
				Base64Data:  dataStr,
				AudioFormat: format,
			}, true
		}
		if urlStr != "" {
			kind, inferredMime, parsedB64, cleanURL := parseURLOrData(urlStr, "audio/mpeg", MediaKindAudio)
			return MediaPart{
				Kind:        kind,
				MimeType:    inferredMime,
				Base64Data:  parsedB64,
				URL:         cleanURL,
				AudioFormat: MimeToAudioFormat(inferredMime),
			}, true
		}
		return MediaPart{}, false

	case "file", "input_file", "document", "pdf":
		var filename, fileData, fileURL, fileID, mime string
		if fObj, ok := m["file"].(map[string]any); ok {
			filename = strField(fObj, "filename", "name")
			fileData = strField(fObj, "file_data", "data")
			fileURL = strField(fObj, "file_url", "url")
			fileID = strField(fObj, "file_id")
			mime = strField(fObj, "mime_type", "media_type")
		} else if srcObj, ok := m["source"].(map[string]any); ok {
			mime = strField(srcObj, "media_type", "mime_type")
			fileData = strField(srcObj, "data")
			fileURL = strField(srcObj, "url")
		}
		if filename == "" {
			filename = strField(m, "filename", "name")
		}
		if fileData == "" {
			fileData = strField(m, "file_data", "data")
		}
		if fileURL == "" {
			fileURL = strField(m, "file_url", "url")
		}
		if fileID == "" {
			fileID = strField(m, "file_id")
		}
		if mime == "" {
			mime = strField(m, "mime_type", "media_type")
		}

		if fileData != "" {
			if parsedMime, parsedB64, ok := ParseDataURI(fileData); ok {
				mime = parsedMime
				fileData = parsedB64
			} else if mime == "" {
				mime = InferMimeFromURLOrName(filename, "application/pdf")
			}
			kind := mediaKindFromMime(mime, MediaKindPDF)
			return MediaPart{
				Kind:       kind,
				MimeType:   mime,
				Base64Data: fileData,
				Filename:   filename,
				FileID:     fileID,
			}, true
		}
		if fileURL != "" {
			fallbackMime := mime
			if fallbackMime == "" {
				fallbackMime = InferMimeFromURLOrName(filename, "application/pdf")
			}
			kind, inferredMime, parsedB64, cleanURL := parseURLOrData(fileURL, fallbackMime, MediaKindPDF)
			return MediaPart{
				Kind:       kind,
				MimeType:   inferredMime,
				Base64Data: parsedB64,
				URL:        cleanURL,
				Filename:   filename,
				FileID:     fileID,
			}, true
		}
		if fileID != "" {
			if mime == "" {
				mime = InferMimeFromURLOrName(filename, "application/pdf")
			}
			return MediaPart{
				Kind:     mediaKindFromMime(mime, MediaKindPDF),
				MimeType: mime,
				Filename: filename,
				FileID:   fileID,
			}, true
		}
		return MediaPart{}, false

	case "video_url", "input_video", "video":
		var rawURL, dataStr, mime string
		if vidObj, ok := m["video_url"].(map[string]any); ok {
			rawURL = strField(vidObj, "url")
		} else if s, ok := m["video_url"].(string); ok {
			rawURL = strings.TrimSpace(s)
		} else if vidObj, ok := m["input_video"].(map[string]any); ok {
			rawURL = strField(vidObj, "url")
			dataStr = strField(vidObj, "data")
			mime = strField(vidObj, "mime_type", "media_type")
			if mime == "" {
				if fmtStr := strField(vidObj, "format"); fmtStr != "" {
					mime = "video/" + strings.ToLower(fmtStr)
				}
			}
		} else if vidObj, ok := m["video"].(map[string]any); ok {
			rawURL = strField(vidObj, "url")
			dataStr = strField(vidObj, "data")
			mime = strField(vidObj, "mime_type", "media_type")
		}
		if rawURL == "" {
			rawURL = strField(m, "url")
		}
		if dataStr == "" {
			dataStr = strField(m, "data")
		}
		if mime == "" {
			mime = strField(m, "mime_type", "media_type")
		}
		if rawURL != "" {
			kind, inferredMime, parsedB64, cleanURL := parseURLOrData(rawURL, "video/mp4", MediaKindVideo)
			if mime != "" && parsedB64 == "" {
				inferredMime = mime
			}
			return MediaPart{
				Kind:       kind,
				MimeType:   inferredMime,
				Base64Data: parsedB64,
				URL:        cleanURL,
			}, true
		}
		if dataStr != "" {
			if parsedMime, parsedB64, ok := ParseDataURI(dataStr); ok {
				return MediaPart{
					Kind:       mediaKindFromMime(parsedMime, MediaKindVideo),
					MimeType:   parsedMime,
					Base64Data: parsedB64,
				}, true
			}
			if mime == "" {
				mime = "video/mp4"
			}
			return MediaPart{
				Kind:       MediaKindVideo,
				MimeType:   mime,
				Base64Data: dataStr,
			}, true
		}
		return MediaPart{}, false
	}
	return MediaPart{}, false
}

// DataURI formats a raw base64 payload and MIME type into a standard data: URI.
func (p MediaPart) DataURI() string {
	if p.Base64Data == "" {
		return p.URL
	}
	mime := p.MimeType
	if mime == "" {
		switch p.Kind {
		case MediaKindImage:
			mime = "image/png"
		case MediaKindAudio:
			mime = AudioFormatToMime(p.AudioFormat)
		case MediaKindPDF:
			mime = "application/pdf"
		case MediaKindVideo:
			mime = "video/mp4"
		default:
			mime = "application/octet-stream"
		}
	}
	return fmt.Sprintf("data:%s;base64,%s", mime, p.Base64Data)
}

// DetectContentMediaKinds inspects a message Content value and returns the
// media capability tags present ("vision", "audio", "pdf", "video").
func DetectContentMediaKinds(content any) []string {
	var out []string
	seen := map[string]bool{}
	add := func(c string) {
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}

	parts := ParseContentParts(content)
	for _, p := range parts {
		switch p.Kind {
		case MediaKindImage:
			add("vision")
		case MediaKindAudio:
			add("audio")
		case MediaKindPDF:
			add("pdf")
		case MediaKindVideo:
			add("video")
		}
	}

	// Fallback by explicit part type in case a client/test supplies an empty media payload
	if arr, ok := content.([]any); ok {
		for _, item := range arr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			if _, parsed := parseSinglePartMap(m); parsed {
				continue
			}
			switch strings.ToLower(strings.TrimSpace(strField(m, "type"))) {
			case "image_url", "image", "input_image":
				add("vision")
			case "input_audio", "audio", "audio_url":
				add("audio")
			case "file", "input_file", "document", "pdf":
				add("pdf")
			case "video_url", "video", "input_video":
				add("video")
			}
		}
	}
	return out
}

// NormalizeOpenAIContent converts non-standard multimodal part shapes (such as
// Anthropic `document`/`image` or Responses API `input_image`/`input_file`/`input_video`)
// into OpenAI Chat Completions multimodal content objects when needed, while
// leaving already-standard OpenAI payloads untouched.
func NormalizeOpenAIContent(content any) any {
	arr, ok := content.([]any)
	if !ok {
		return content
	}
	needsNorm := false
	for _, item := range arr {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		t := strings.ToLower(strings.TrimSpace(strField(m, "type")))
		switch t {
		case "text", "image_url", "input_audio", "file", "video_url":
			// Standard OpenAI-compatible types
		default:
			needsNorm = true
		}
	}
	if !needsNorm {
		return content
	}

	parts := ParseContentParts(arr)
	if len(parts) == 0 {
		return content
	}
	out := make([]any, 0, len(parts))
	for _, p := range parts {
		switch p.Kind {
		case MediaKindText:
			out = append(out, map[string]any{
				"type": "text",
				"text": p.Text,
			})
		case MediaKindImage:
			imgObj := map[string]any{"url": p.DataURI()}
			if p.Detail != "" {
				imgObj["detail"] = p.Detail
			}
			out = append(out, map[string]any{
				"type":      "image_url",
				"image_url": imgObj,
			})
		case MediaKindAudio:
			if p.Base64Data != "" {
				fmtName := p.AudioFormat
				if fmtName == "" {
					fmtName = MimeToAudioFormat(p.MimeType)
				}
				out = append(out, map[string]any{
					"type": "input_audio",
					"input_audio": map[string]any{
						"data":   p.Base64Data,
						"format": fmtName,
					},
				})
			} else if p.URL != "" {
				out = append(out, map[string]any{
					"type":      "audio_url",
					"audio_url": map[string]any{"url": p.URL},
				})
			}
		case MediaKindPDF:
			fileObj := map[string]any{}
			if p.Filename != "" {
				fileObj["filename"] = p.Filename
			}
			if p.Base64Data != "" {
				fileObj["file_data"] = p.DataURI()
			} else if p.URL != "" {
				fileObj["file_url"] = p.URL
			}
			if p.FileID != "" {
				fileObj["file_id"] = p.FileID
			}
			out = append(out, map[string]any{
				"type": "file",
				"file": fileObj,
			})
		case MediaKindVideo:
			out = append(out, map[string]any{
				"type":      "video_url",
				"video_url": map[string]any{"url": p.DataURI()},
			})
		}
	}
	return out
}
