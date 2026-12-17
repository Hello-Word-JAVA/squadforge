package i18n

import (
	"bufio"
	"embed"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

//go:embed locales/*.properties
var localeFS embed.FS

type Locale string

const (
	LocaleZhCN Locale = "zh-CN"
	LocaleEnUS Locale = "en-US"
)

type Bundle struct {
	zh map[string]string
	en map[string]string
}

var defaultBundle *Bundle

func init() {
	b, err := LoadEmbeddedBundle()
	if err != nil {
		panic(fmt.Sprintf("failed to load embedded i18n bundle: %v", err))
	}
	defaultBundle = b
}

func Default() *Bundle {
	return defaultBundle
}

func LoadEmbeddedBundle() (*Bundle, error) {
	zhBytes, err := localeFS.ReadFile("locales/messages_zh_CN.properties")
	if err != nil {
		return nil, err
	}
	enBytes, err := localeFS.ReadFile("locales/messages_en_US.properties")
	if err != nil {
		return nil, err
	}
	return &Bundle{
		zh: parseProperties(string(zhBytes)),
		en: parseProperties(string(enBytes)),
	}, nil
}

func (b *Bundle) KeyCount(loc Locale) int {
	if NormalizeLocale(string(loc)) == LocaleEnUS {
		return len(b.en)
	}
	return len(b.zh)
}

// Render renders a semantic message key for an explicit Locale using {0}, {1}... placeholders.
// Falls back to diagnostic text if key is absent, preserving upstream SystemMessages contract.
func (b *Bundle) Render(key string, args []any, diagnostic string, loc Locale) string {
	norm := NormalizeLocale(string(loc))
	dict := b.zh
	if norm == LocaleEnUS {
		dict = b.en
	}
	tpl, ok := dict[key]
	if !ok || tpl == "" {
		if diagnostic != "" {
			return diagnostic
		}
		return key
	}
	return formatPlaceholders(tpl, args)
}

func Render(key string, args []any, diagnostic string, loc Locale) string {
	return defaultBundle.Render(key, args, diagnostic, loc)
}

func formatPlaceholders(tpl string, args []any) string {
	// Java MessageFormat treats '' as literal single quote when formatting arguments
	out := tpl
	if len(args) > 0 && strings.Contains(out, "''") {
		out = strings.ReplaceAll(out, "''", "'")
	}
	for i, arg := range args {
		token := "{" + strconv.Itoa(i) + "}"
		out = strings.ReplaceAll(out, token, fmt.Sprint(arg))
	}
	return out
}

// NormalizeLocale maps supported locale strings to zh-CN or en-US, defaulting to zh-CN per upstream spec.
func NormalizeLocale(raw string) Locale {
	cleaned := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
	if strings.HasPrefix(cleaned, "en") {
		return LocaleEnUS
	}
	if strings.HasPrefix(cleaned, "zh") {
		return LocaleZhCN
	}
	return LocaleZhCN
}

// IsSupportedSnapshot reports whether a stored notification/IM locale snapshot is explicitly supported.
func IsSupportedSnapshot(raw string) bool {
	cleaned := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(raw, "_", "-")))
	return cleaned == "zh-cn" || cleaned == "en-us"
}

type weightedLang struct {
	tag   string
	q     float64
	order int
}

// ParseAcceptLanguage resolves Accept-Language header weights (`q=...`), defaulting to zh-CN when absent or unsupported.
func ParseAcceptLanguage(header string) Locale {
	header = strings.TrimSpace(header)
	if header == "" {
		return LocaleZhCN
	}
	parts := strings.Split(header, ",")
	candidates := make([]weightedLang, 0, len(parts))
	for idx, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		segments := strings.Split(part, ";")
		tag := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(segments[0], "_", "-")))
		q := 1.0
		for _, seg := range segments[1:] {
			seg = strings.TrimSpace(seg)
			if strings.HasPrefix(seg, "q=") {
				if parsed, err := strconv.ParseFloat(strings.TrimPrefix(seg, "q="), 64); err == nil {
					q = parsed
				}
			}
		}
		if q <= 0 {
			continue
		}
		candidates = append(candidates, weightedLang{tag: tag, q: q, order: idx})
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].q == candidates[j].q {
			return candidates[i].order < candidates[j].order
		}
		return candidates[i].q > candidates[j].q
	})
	for _, c := range candidates {
		if strings.HasPrefix(c.tag, "en") {
			return LocaleEnUS
		}
		if strings.HasPrefix(c.tag, "zh") {
			return LocaleZhCN
		}
	}
	return LocaleZhCN
}

func parseProperties(content string) map[string]string {
	res := make(map[string]string)
	scanner := bufio.NewScanner(strings.NewReader(content))
	var logicalLine strings.Builder
	continuing := false

	flushLine := func(line string) {
		trimmed := strings.TrimLeft(line, " \t\f")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "!") {
			return
		}
		sepIdx := -1
		escaped := false
		for i := 0; i < len(trimmed); i++ {
			ch := trimmed[i]
			if escaped {
				escaped = false
				continue
			}
			if ch == '\\' {
				escaped = true
				continue
			}
			if ch == '=' || ch == ':' {
				sepIdx = i
				break
			}
		}
		if sepIdx == -1 {
			return
		}
		key := strings.TrimSpace(unescapeProps(trimmed[:sepIdx]))
		val := unescapeProps(strings.TrimLeft(trimmed[sepIdx+1:], " \t\f"))
		if key != "" {
			res[key] = val
		}
	}

	for scanner.Scan() {
		raw := strings.TrimRight(scanner.Text(), "\r")
		if continuing {
			raw = strings.TrimLeft(raw, " \t\f")
		}
		bsCount := 0
		for i := len(raw) - 1; i >= 0 && raw[i] == '\\'; i-- {
			bsCount++
		}
		if bsCount%2 == 1 {
			logicalLine.WriteString(raw[:len(raw)-1])
			continuing = true
		} else {
			logicalLine.WriteString(raw)
			flushLine(logicalLine.String())
			logicalLine.Reset()
			continuing = false
		}
	}
	if logicalLine.Len() > 0 {
		flushLine(logicalLine.String())
	}
	return res
}

func unescapeProps(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		i++
		switch s[i] {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case 'u':
			if i+4 < len(s) {
				if code, err := strconv.ParseUint(s[i+1:i+5], 16, 32); err == nil {
					b.WriteRune(rune(code))
					i += 4
					continue
				}
			}
			b.WriteByte('u')
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}
