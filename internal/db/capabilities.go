package db

import "strings"

type CapabilityPreset struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Category    string `json:"category,omitempty"` // "capability" | "language"
}

// CapabilityPresets returns the built-in classification tags for models,
// including task capabilities as well as multi-lingual and language-wise tags.
func CapabilityPresets() []CapabilityPreset {
	return []CapabilityPreset{
		{ID: "text", Label: "Text", Description: "General text generation, chat, and Q&A", Category: "capability"},
		{ID: "vision", Label: "Vision", Description: "Image understanding and multimodal visual input", Category: "capability"},
		{ID: "decision", Label: "Decision", Description: "Complex decision making, planning, and evaluation", Category: "capability"},
		{ID: "tool_calling", Label: "Tools Calling", Description: "Function calling, MCP tools, and agentic workflows", Category: "capability"},
		{ID: "audio", Label: "Audio", Description: "Audio input/output, speech, and transcription", Category: "capability"},
		{ID: "pdf", Label: "PDF / Docs", Description: "PDF documents, file attachments, and document extraction", Category: "capability"},
		{ID: "video", Label: "Video", Description: "Video input understanding and temporal visual analysis", Category: "capability"},
		{ID: "code", Label: "Code", Description: "Code generation, refactoring, and debugging", Category: "capability"},
		{ID: "reasoning", Label: "Reasoning", Description: "Deep step-by-step reasoning and analysis", Category: "capability"},
		{ID: "structured_output", Label: "Structured JSON", Description: "Reliable JSON schema and structured extraction", Category: "capability"},

		{ID: "multilingual", Label: "Multi-lingual", Description: "Supports multiple languages, cross-lingual understanding, and translation", Category: "language"},
		{ID: "english", Label: "English", Description: "English language comprehension and generation", Category: "language"},
		{ID: "spanish", Label: "Spanish", Description: "Spanish language comprehension and generation", Category: "language"},
		{ID: "french", Label: "French", Description: "French language comprehension and generation", Category: "language"},
		{ID: "german", Label: "German", Description: "German language comprehension and generation", Category: "language"},
		{ID: "chinese", Label: "Chinese", Description: "Chinese (Simplified/Traditional) comprehension and generation", Category: "language"},
		{ID: "japanese", Label: "Japanese", Description: "Japanese language comprehension and generation", Category: "language"},
		{ID: "korean", Label: "Korean", Description: "Korean language comprehension and generation", Category: "language"},
		{ID: "arabic", Label: "Arabic", Description: "Arabic language comprehension and generation", Category: "language"},
		{ID: "hindi", Label: "Hindi", Description: "Hindi language comprehension and generation", Category: "language"},
		{ID: "portuguese", Label: "Portuguese", Description: "Portuguese language comprehension and generation", Category: "language"},
		{ID: "russian", Label: "Russian", Description: "Russian language comprehension and generation", Category: "language"},
		{ID: "italian", Label: "Italian", Description: "Italian language comprehension and generation", Category: "language"},
		{ID: "dutch", Label: "Dutch", Description: "Dutch language comprehension and generation", Category: "language"},
		{ID: "turkish", Label: "Turkish", Description: "Turkish language comprehension and generation", Category: "language"},
		{ID: "vietnamese", Label: "Vietnamese", Description: "Vietnamese language comprehension and generation", Category: "language"},
		{ID: "thai", Label: "Thai", Description: "Thai language comprehension and generation", Category: "language"},
		{ID: "indonesian", Label: "Indonesian", Description: "Indonesian language comprehension and generation", Category: "language"},
		{ID: "urdu", Label: "Urdu", Description: "Urdu language comprehension and generation", Category: "language"},
		{ID: "bengali", Label: "Bengali", Description: "Bengali language comprehension and generation", Category: "language"},
		{ID: "polish", Label: "Polish", Description: "Polish language comprehension and generation", Category: "language"},
		{ID: "ukrainian", Label: "Ukrainian", Description: "Ukrainian language comprehension and generation", Category: "language"},
		{ID: "persian", Label: "Persian", Description: "Persian / Farsi language comprehension and generation", Category: "language"},
	}
}

var capabilityAliases = map[string]string{
	"tools":             "tool_calling",
	"tool":              "tool_calling",
	"tools_calling":     "tool_calling",
	"tool_call":         "tool_calling",
	"tools_call":        "tool_calling",
	"function":          "tool_calling",
	"functions":         "tool_calling",
	"function_calling":  "tool_calling",
	"decisions":         "decision",
	"image":             "vision",
	"images":            "vision",
	"input_image":       "vision",
	"image_url":         "vision",
	"multimodal_vision": "vision",
	"speech":            "audio",
	"voice":             "audio",
	"input_audio":       "audio",
	"audio_url":         "audio",
	"pdfs":              "pdf",
	"document":          "pdf",
	"documents":         "pdf",
	"doc":               "pdf",
	"docs":              "pdf",
	"file":              "pdf",
	"files":             "pdf",
	"input_file":        "pdf",
	"videos":            "video",
	"video_url":         "video",
	"input_video":       "video",
	"texts":             "text",
	"chat":              "text",
	"coding":            "code",
	"structured":        "structured_output",
	"json":              "structured_output",
	"json_mode":         "structured_output",

	// Multi-lingual aliases
	"multi_lingual":   "multilingual",
	"multilang":       "multilingual",
	"multi_lang":      "multilingual",
	"polyglot":        "multilingual",
	"all_languages":   "multilingual",
	"cross_lingual":   "multilingual",

	// Unambiguous language names & codes
	"en":             "english",
	"eng":            "english",
	"en_us":          "english",
	"en_gb":          "english",
	"en_au":          "english",
	"lang_en":        "english",
	"language_en":    "english",
	"es":             "spanish",
	"spa":            "spanish",
	"es_es":          "spanish",
	"es_mx":          "spanish",
	"es_419":         "spanish",
	"espanol":        "spanish",
	"castilian":      "spanish",
	"lang_es":        "spanish",
	"language_es":    "spanish",
	"fr":             "french",
	"fra":            "french",
	"fre":            "french",
	"fr_fr":          "french",
	"fr_ca":          "french",
	"francais":       "french",
	"lang_fr":        "french",
	"language_fr":    "french",
	"de":             "german",
	"deu":            "german",
	"ger":            "german",
	"de_de":          "german",
	"deutsch":        "german",
	"lang_de":        "german",
	"language_de":    "german",
	"zh":             "chinese",
	"zho":            "chinese",
	"chi":            "chinese",
	"zh_cn":          "chinese",
	"zh_tw":          "chinese",
	"zh_hk":          "chinese",
	"zh_hans":        "chinese",
	"zh_hant":        "chinese",
	"mandarin":       "chinese",
	"cantonese":      "chinese",
	"lang_zh":        "chinese",
	"language_zh":    "chinese",
	"ja":             "japanese",
	"jp":             "japanese",
	"jpn":            "japanese",
	"ja_jp":          "japanese",
	"lang_ja":        "japanese",
	"language_ja":    "japanese",
	"ko":             "korean",
	"kr":             "korean",
	"kor":            "korean",
	"ko_kr":          "korean",
	"lang_ko":        "korean",
	"language_ko":    "korean",
	"ar":             "arabic",
	"ara":            "arabic",
	"ar_sa":          "arabic",
	"ar_eg":          "arabic",
	"lang_ar":        "arabic",
	"language_ar":    "arabic",
	"hi":             "hindi",
	"hin":            "hindi",
	"hi_in":          "hindi",
	"lang_hi":        "hindi",
	"language_hi":    "hindi",
	"pt":             "portuguese",
	"por":            "portuguese",
	"pt_br":          "portuguese",
	"pt_pt":          "portuguese",
	"lang_pt":        "portuguese",
	"language_pt":    "portuguese",
	"ru":             "russian",
	"rus":            "russian",
	"ru_ru":          "russian",
	"lang_ru":        "russian",
	"language_ru":    "russian",
	"ita":            "italian",
	"it_it":          "italian",
	"italiano":       "italian",
	"lang_it":        "italian",
	"language_it":    "italian",
	"nl":             "dutch",
	"nld":            "dutch",
	"dut":            "dutch",
	"nl_nl":          "dutch",
	"nederlands":     "dutch",
	"lang_nl":        "dutch",
	"language_nl":    "dutch",
	"tr":             "turkish",
	"tur":            "turkish",
	"tr_tr":          "turkish",
	"turkce":         "turkish",
	"lang_tr":        "turkish",
	"language_tr":    "turkish",
	"vi":             "vietnamese",
	"vie":            "vietnamese",
	"vi_vn":          "vietnamese",
	"lang_vi":        "vietnamese",
	"language_vi":    "vietnamese",
	"th":             "thai",
	"tha":            "thai",
	"th_th":          "thai",
	"lang_th":        "thai",
	"language_th":    "thai",
	"ind":            "indonesian",
	"id_id":          "indonesian",
	"bahasa":         "indonesian",
	"bahasa_indonesia": "indonesian",
	"lang_id":        "indonesian",
	"language_id":    "indonesian",
	"ur":             "urdu",
	"urd":            "urdu",
	"ur_pk":          "urdu",
	"lang_ur":        "urdu",
	"language_ur":    "urdu",
	"bn":             "bengali",
	"ben":            "bengali",
	"bangla":         "bengali",
	"bn_bd":          "bengali",
	"bn_in":          "bengali",
	"lang_bn":        "bengali",
	"language_bn":    "bengali",
	"pl":             "polish",
	"pol":            "polish",
	"pl_pl":          "polish",
	"polski":         "polish",
	"lang_pl":        "polish",
	"language_pl":    "polish",
	"uk":             "ukrainian",
	"ukr":            "ukrainian",
	"uk_ua":          "ukrainian",
	"lang_uk":        "ukrainian",
	"language_uk":    "ukrainian",
	"fa":             "persian",
	"fas":            "persian",
	"per":            "persian",
	"farsi":          "persian",
	"fa_ir":          "persian",
	"lang_fa":        "persian",
	"language_fa":    "persian",
	"el":             "greek",
	"ell":            "greek",
	"gre":            "greek",
	"lang_el":        "greek",
	"heb":            "hebrew",
	"iw":             "hebrew",
	"lang_he":        "hebrew",
	"sv":             "swedish",
	"swe":            "swedish",
	"lang_sv":        "swedish",
	"nor":            "norwegian",
	"nb":             "norwegian",
	"nn":             "norwegian",
	"lang_no":        "norwegian",
	"da":             "danish",
	"dan":            "danish",
	"lang_da":        "danish",
	"fi":             "finnish",
	"fin":            "finnish",
	"lang_fi":        "finnish",
	"cs":             "czech",
	"ces":            "czech",
	"cze":            "czech",
	"lang_cs":        "czech",
	"ro":             "romanian",
	"ron":            "romanian",
	"rum":            "romanian",
	"lang_ro":        "romanian",
	"hu":             "hungarian",
	"hun":            "hungarian",
	"lang_hu":        "hungarian",
	"ms":             "malay",
	"msa":            "malay",
	"may":            "malay",
	"lang_ms":        "malay",
	"tl":             "tagalog",
	"tgl":            "tagalog",
	"fil":            "tagalog",
	"filipino":       "tagalog",
	"lang_tl":        "tagalog",
	"ta":             "tamil",
	"tam":            "tamil",
	"lang_ta":        "tamil",
	"te":             "telugu",
	"tel":            "telugu",
	"lang_te":        "telugu",
	"mr":             "marathi",
	"mar":            "marathi",
	"lang_mr":        "marathi",
	"gu":             "gujarati",
	"guj":            "gujarati",
	"lang_gu":        "gujarati",
	"pa":             "punjabi",
	"pan":            "punjabi",
	"lang_pa":        "punjabi",
	"sw":             "swahili",
	"swa":            "swahili",
	"lang_sw":        "swahili",
}

// languageOnlyAliases resolves short 2-letter ISO codes that might be ambiguous
// in general capability fields (e.g., "it", "id", "no", "is", "he"), so they
// normalize cleanly when passed explicitly via language / languages parameters.
var languageOnlyAliases = map[string]string{
	"it": "italian",
	"id": "indonesian",
	"no": "norwegian",
	"he": "hebrew",
	"is": "icelandic",
	"as": "assamese",
	"or": "odia",
	"so": "somali",
	"be": "belarusian",
	"my": "burmese",
	"ne": "nepali",
	"si": "sinhala",
	"km": "khmer",
	"lo": "lao",
	"ka": "georgian",
	"hy": "armenian",
	"az": "azerbaijani",
	"kk": "kazakh",
	"uz": "uzbek",
	"af": "afrikaans",
	"sq": "albanian",
	"am": "amharic",
	"eu": "basque",
	"bs": "bosnian",
	"bg": "bulgarian",
	"ca": "catalan",
	"hr": "croatian",
	"et": "estonian",
	"gl": "galician",
	"lv": "latvian",
	"lt": "lithuanian",
	"mk": "macedonian",
	"mn": "mongolian",
	"sr": "serbian",
	"sk": "slovak",
	"sl": "slovenian",
	"cy": "welsh",
	"yo": "yoruba",
	"zu": "zulu",
}

var knownLanguageTags = func() map[string]bool {
	m := make(map[string]bool)
	for _, p := range CapabilityPresets() {
		if p.Category == "language" && p.ID != "multilingual" {
			m[p.ID] = true
		}
	}
	for _, target := range capabilityAliases {
		if strings.HasPrefix(target, "lang_") {
			m[target] = true
		}
	}
	for k, target := range capabilityAliases {
		if strings.HasPrefix(k, "lang_") && target != "multilingual" {
			m[target] = true
		}
	}
	for _, target := range languageOnlyAliases {
		m[target] = true
	}
	return m
}()

func sanitizeTag(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return ""
	}
	replacer := strings.NewReplacer(" ", "_", "-", "_", "/", "_", ":", "_")
	s = replacer.Replace(s)
	for strings.Contains(s, "__") {
		s = strings.ReplaceAll(s, "__", "_")
	}
	return strings.Trim(s, "_")
}

// NormalizeCapability canonicalizes a single capability or classification tag.
func NormalizeCapability(raw string) string {
	s := sanitizeTag(raw)
	if s == "" {
		return ""
	}
	if mapped, ok := capabilityAliases[s]; ok {
		return mapped
	}
	if strings.HasPrefix(s, "lang_") {
		trimmed := strings.TrimPrefix(s, "lang_")
		if mapped, ok := capabilityAliases[trimmed]; ok {
			return mapped
		}
		if mapped, ok := languageOnlyAliases[trimmed]; ok {
			return mapped
		}
		if trimmed != "" {
			return trimmed
		}
	}
	if strings.HasPrefix(s, "language_") {
		trimmed := strings.TrimPrefix(s, "language_")
		if mapped, ok := capabilityAliases[trimmed]; ok {
			return mapped
		}
		if mapped, ok := languageOnlyAliases[trimmed]; ok {
			return mapped
		}
		if trimmed != "" {
			return trimmed
		}
	}
	return s
}

// NormalizeCapabilities splits comma-separated entries, normalizes each tag,
// and deduplicates while preserving order. Always returns a non-nil slice.
func NormalizeCapabilities(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			norm := NormalizeCapability(part)
			if norm == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

// NormalizeLanguage canonicalizes a language tag or BCP-47/ISO-639 code (e.g., "en-US" -> "english", "it" -> "italian").
func NormalizeLanguage(raw string) string {
	s := sanitizeTag(raw)
	if s == "" {
		return ""
	}
	if mapped, ok := languageOnlyAliases[s]; ok {
		return mapped
	}
	if mapped, ok := capabilityAliases[s]; ok {
		return mapped
	}
	if strings.HasPrefix(s, "lang_") {
		return NormalizeLanguage(strings.TrimPrefix(s, "lang_"))
	}
	if strings.HasPrefix(s, "language_") {
		return NormalizeLanguage(strings.TrimPrefix(s, "language_"))
	}
	// Strip BCP-47 region/script subtag (e.g., "fr_be" -> "fr" -> "french")
	if idx := strings.IndexByte(s, '_'); idx > 0 {
		prefix := s[:idx]
		if mapped, ok := languageOnlyAliases[prefix]; ok {
			return mapped
		}
		if mapped, ok := capabilityAliases[prefix]; ok {
			return mapped
		}
	}
	return NormalizeCapability(s)
}

// NormalizeLanguages splits comma-separated language entries, normalizes each,
// and deduplicates while preserving order. Always returns a non-nil slice.
func NormalizeLanguages(raw []string) []string {
	out := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		for _, part := range strings.Split(item, ",") {
			norm := NormalizeLanguage(part)
			if norm == "" || seen[norm] {
				continue
			}
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out
}

// IsLanguageCapability reports whether a canonical tag represents a specific
// natural language (for which a "multilingual" model also qualifies).
func IsLanguageCapability(tag string) bool {
	norm := NormalizeCapability(tag)
	if norm == "" || norm == "multilingual" {
		return false
	}
	return knownLanguageTags[norm]
}
