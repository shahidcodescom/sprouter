package router

import (
	"strings"
	"unicode"

	"sprouter/internal/db"
	"sprouter/internal/providers"
)

// ResolveLanguages normalizes explicit language parameters and expands
// "auto" / "auto_detect" into languages inferred from the request messages.
func ResolveLanguages(req providers.ChatCompletionRequest, explicit []string) []string {
	normalized := db.NormalizeLanguages(explicit)
	if len(normalized) == 0 {
		return []string{}
	}
	var out []string
	for _, lang := range normalized {
		if lang == "auto" || lang == "auto_detect" {
			out = append(out, InferRequestLanguages(req)...)
			continue
		}
		out = append(out, lang)
	}
	return db.NormalizeLanguages(out)
}

// InferRequestLanguages inspects request messages (prioritizing user messages
// over system prompts) to detect the natural language(s) used. If 3 or more
// languages are detected, it collapses them to ["multilingual"].
func InferRequestLanguages(req providers.ChatCompletionRequest) []string {
	var userTexts []string
	var otherTexts []string
	var systemTexts []string

	for _, msg := range req.Messages {
		txt := strings.TrimSpace(providers.ExtractTextContent(msg.Content))
		if txt == "" {
			continue
		}
		switch strings.ToLower(strings.TrimSpace(msg.Role)) {
		case "user":
			userTexts = append(userTexts, txt)
		case "system", "developer":
			systemTexts = append(systemTexts, txt)
		default:
			otherTexts = append(otherTexts, txt)
		}
	}

	texts := userTexts
	if len(texts) == 0 {
		texts = otherTexts
	}
	if len(texts) == 0 {
		texts = systemTexts
	}
	if len(texts) == 0 {
		return []string{}
	}

	detected := detectLanguagesInTexts(texts)
	if len(detected) >= 3 {
		return []string{"multilingual"}
	}
	return detected
}

func detectLanguagesInTexts(texts []string) []string {
	var found []string
	seen := map[string]bool{}
	add := func(lang string) {
		if lang != "" && !seen[lang] {
			seen[lang] = true
			found = append(found, lang)
		}
	}

	combined := strings.Join(texts, "\n")

	// 1. Script-based detection per message (so Japanese Kana + Kanji in one message
	// doesn't falsely also trigger Chinese).
	for _, txt := range texts {
		var (
			hasKana, hasHan, hasHangul bool
			hasArabic, hasPersianChar, hasUrduChar bool
			hasDevanagari, hasBengali, hasThai bool
			hasCyrillic, hasUkrainianChar bool
			hasHebrew, hasGreek bool
			hasTamil, hasTelugu, hasGujarati, hasGurmukhi bool
		)

		for _, r := range txt {
			switch {
			case (r >= 0x3040 && r <= 0x309F) || (r >= 0x30A0 && r <= 0x30FF) || (r >= 0x31F0 && r <= 0x31FF):
				hasKana = true
			case (r >= 0xAC00 && r <= 0xD7AF) || (r >= 0x1100 && r <= 0x11FF) || (r >= 0x3130 && r <= 0x318F):
				hasHangul = true
			case (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF):
				hasHan = true
			case (r >= 0x0600 && r <= 0x06FF) || (r >= 0x0750 && r <= 0x077F) || (r >= 0x08A0 && r <= 0x08FF):
				hasArabic = true
				switch r {
				case 'ٹ', 'ڈ', 'ڑ', 'ے', 'ں', 'ہ', 'ھ':
					hasUrduChar = true
				case 'پ', 'چ', 'ژ', 'گ', 'ک', 'ی':
					hasPersianChar = true
				}
			case r >= 0x0900 && r <= 0x097F:
				hasDevanagari = true
			case r >= 0x0980 && r <= 0x09FF:
				hasBengali = true
			case r >= 0x0E00 && r <= 0x0E7F:
				hasThai = true
			case r >= 0x0400 && r <= 0x04FF:
				hasCyrillic = true
				switch r {
				case 'є', 'і', 'ї', 'ґ', 'Є', 'І', 'Ї', 'Ґ':
					hasUkrainianChar = true
				}
			case r >= 0x0590 && r <= 0x05FF:
				hasHebrew = true
			case r >= 0x0370 && r <= 0x03FF:
				hasGreek = true
			case r >= 0x0B80 && r <= 0x0BFF:
				hasTamil = true
			case r >= 0x0C00 && r <= 0x0C7F:
				hasTelugu = true
			case r >= 0x0A80 && r <= 0x0AFF:
				hasGujarati = true
			case r >= 0x0A00 && r <= 0x0A7F:
				hasGurmukhi = true
			}
		}

		if hasKana {
			add("japanese")
		} else if hasHan && !hasHangul {
			add("chinese")
		}
		if hasHangul {
			add("korean")
		}
		if hasArabic {
			if hasUrduChar {
				add("urdu")
			} else if hasPersianChar {
				add("persian")
			} else {
				add("arabic")
			}
		}
		if hasDevanagari {
			add("hindi")
		}
		if hasBengali {
			add("bengali")
		}
		if hasThai {
			add("thai")
		}
		if hasCyrillic {
			if hasUkrainianChar {
				add("ukrainian")
			} else {
				add("russian")
			}
		}
		if hasHebrew {
			add("hebrew")
		}
		if hasGreek {
			add("greek")
		}
		if hasTamil {
			add("tamil")
		}
		if hasTelugu {
			add("telugu")
		}
		if hasGujarati {
			add("gujarati")
		}
		if hasGurmukhi {
			add("punjabi")
		}
	}

	// 2. Latin-script language detection across combined text
	latinLangs := detectLatinLanguages(combined)
	for _, l := range latinLangs {
		add(l)
	}

	return found
}

type latinProfile struct {
	lang        string
	uniqueChars string
	greetings   map[string]bool
	stopwords   map[string]bool
}

var latinProfiles = []latinProfile{
	{
		lang:        "vietnamese",
		uniqueChars: "ăâđêôơưĂÂĐÊÔƠƯảãạấầẩẫậắằẳẵặẻẽẹếềểễệỉĩịỏõọốồổỗộớờởỡợủũụứừửữựỷỹỵ",
		greetings:   map[string]bool{"xin": true, "chào": true, "cảm": true, "ơn": true},
		stopwords:   map[string]bool{"không": true, "tôi": true, "bạn": true, "của": true, "và": true, "là": true, "này": true, "với": true, "cho": true},
	},
	{
		lang:        "turkish",
		uniqueChars: "ğĞşŞıİ",
		greetings:   map[string]bool{"merhaba": true, "teşekkürler": true, "günaydın": true},
		stopwords:   map[string]bool{"nasıl": true, "nasılsın": true, "için": true, "ile": true, "bir": true, "değil": true, "evet": true, "hayır": true, "nedir": true},
	},
	{
		lang:        "polish",
		uniqueChars: "łŁńŃśŚźŹżŻąĄęĘ",
		greetings:   map[string]bool{"cześć": true, "dziękuję": true, "proszę": true},
		stopwords:   map[string]bool{"jest": true, "nie": true, "tak": true, "jak": true, "czy": true, "dla": true, "się": true, "co": true},
	},
	{
		lang:        "german",
		uniqueChars: "ß",
		greetings:   map[string]bool{"hallo": true, "danke": true, "bitte": true, "tschüss": true, "guten": true},
		stopwords:   map[string]bool{"der": true, "die": true, "das": true, "und": true, "ist": true, "nicht": true, "ich": true, "ein": true, "eine": true, "wie": true, "für": true, "mit": true, "warum": true, "sind": true, "sie": true, "haben": true},
	},
	{
		lang:        "spanish",
		uniqueChars: "¿¡ñÑ",
		greetings:   map[string]bool{"hola": true, "gracias": true, "buenos": true, "buenas": true},
		stopwords:   map[string]bool{"como": true, "cómo": true, "está": true, "estás": true, "qué": true, "para": true, "por": true, "con": true, "una": true, "los": true, "las": true, "del": true, "pero": true, "necesito": true, "ayuda": true, "dónde": true, "cuál": true},
	},
	{
		lang:        "french",
		uniqueChars: "œŒùÙ",
		greetings:   map[string]bool{"bonjour": true, "merci": true, "bonsoir": true, "salut": true},
		stopwords:   map[string]bool{"pour": true, "avec": true, "dans": true, "les": true, "des": true, "une": true, "est": true, "vous": true, "nous": true, "je": true, "suis": true, "pas": true, "comment": true, "allez": true, "quel": true, "quelle": true, "s'il": true, "voudrais": true},
	},
	{
		lang:        "portuguese",
		uniqueChars: "ãÃõÕ",
		greetings:   map[string]bool{"olá": true, "obrigado": true, "obrigada": true},
		stopwords:   map[string]bool{"não": true, "você": true, "para": true, "com": true, "uma": true, "como": true, "está": true, "mais": true, "isso": true, "tudo": true, "bem": true, "bom": true, "dia": true},
	},
	{
		lang:      "italian",
		greetings: map[string]bool{"ciao": true, "grazie": true, "buongiorno": true, "arrivederci": true},
		stopwords: map[string]bool{"come": true, "stai": true, "sono": true, "per": true, "con": true, "una": true, "che": true, "non": true, "questo": true, "molto": true, "dove": true, "perché": true, "ciao": true},
	},
	{
		lang:      "dutch",
		greetings: map[string]bool{"dank": true, "goedemorgen": true, "alsjeblieft": true},
		stopwords: map[string]bool{"voor": true, "met": true, "een": true, "het": true, "zijn": true, "niet": true, "hoe": true, "gaat": true, "wat": true, "hallo": true, "jij": true, "wij": true},
	},
	{
		lang:      "indonesian",
		greetings: map[string]bool{"terima": true, "kasih": true, "selamat": true},
		stopwords: map[string]bool{"apa": true, "kabar": true, "untuk": true, "dengan": true, "yang": true, "dan": true, "tidak": true, "bisa": true, "saya": true, "ini": true, "itu": true},
	},
	{
		lang:      "english",
		greetings: map[string]bool{"hello": true, "hi": true, "hey": true, "thanks": true, "please": true},
		stopwords: map[string]bool{"the": true, "is": true, "are": true, "was": true, "were": true, "have": true, "has": true, "what": true, "how": true, "why": true, "where": true, "when": true, "who": true, "can": true, "could": true, "would": true, "should": true, "explain": true, "write": true, "with": true, "from": true, "that": true, "this": true, "for": true, "you": true, "and": true, "not": true, "translate": true, "into": true},
	},
}

func tokenizeLatinWords(s string) ([]string, bool) {
	var words []string
	var cur strings.Builder
	hasLatinLetter := false

	flush := func() {
		if cur.Len() > 0 {
			words = append(words, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}

	for _, r := range s {
		if unicode.IsLetter(r) && r <= 0x024F {
			hasLatinLetter = true
			cur.WriteRune(r)
		} else if r == '\'' && cur.Len() > 0 {
			cur.WriteRune(r)
		} else {
			flush()
		}
	}
	flush()
	return words, hasLatinLetter
}

func detectLatinLanguages(text string) []string {
	words, hasLatin := tokenizeLatinWords(text)
	if !hasLatin {
		return nil
	}

	type langHit struct {
		lang  string
		score int
	}

	var hits []langHit
	for _, prof := range latinProfiles {
		score := 0
		if prof.uniqueChars != "" {
			for _, r := range text {
				if strings.ContainsRune(prof.uniqueChars, r) {
					score += 3
					break
				}
			}
		}
		swHits := 0
		greetHits := 0
		for _, w := range words {
			if prof.greetings[w] {
				greetHits++
			}
			if prof.stopwords[w] {
				swHits++
			}
		}
		if greetHits > 0 {
			score += greetHits * 2
		}
		if swHits > 0 {
			score += swHits
		}

		// Require strong evidence for a Latin language so stray cognates don't false-trigger.
		if score >= 2 {
			hits = append(hits, langHit{lang: prof.lang, score: score})
		}
	}

	if len(hits) == 0 {
		// Latin letters present with no specific stopword match (e.g. "OK", "test", "Python code"):
		// only default to English when no non-Latin script was detected, or handle gracefully.
		if len(words) > 0 && !containsNonLatinLetters(text) {
			return []string{"english"}
		}
		return nil
	}

	// Keep languages that have meaningful score relative to the top hit
	maxScore := 0
	for _, h := range hits {
		if h.score > maxScore {
			maxScore = h.score
		}
	}
	var out []string
	for _, h := range hits {
		if h.score >= 2 && (h.score == maxScore || h.score >= 3) {
			out = append(out, h.lang)
		}
	}
	return out
}

func containsNonLatinLetters(text string) bool {
	for _, r := range text {
		if unicode.IsLetter(r) && r > 0x024F {
			return true
		}
	}
	return false
}
