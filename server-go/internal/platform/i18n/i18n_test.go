package i18n

import "testing"

func TestEmbeddedBundleParity(t *testing.T) {
	b := Default()
	zhCount := b.KeyCount(LocaleZhCN)
	enCount := b.KeyCount(LocaleEnUS)
	if zhCount == 0 || enCount == 0 {
		t.Fatalf("expected non-empty embedded i18n bundles, got zh=%d en=%d", zhCount, enCount)
	}
	if zhCount != enCount {
		t.Fatalf("expected bilingual key parity between zh_CN (%d) and en_US (%d)", zhCount, enCount)
	}
}

func TestParseAcceptLanguageWeights(t *testing.T) {
	if got := ParseAcceptLanguage(""); got != LocaleZhCN {
		t.Fatalf("empty header must default to zh-CN, got %s", got)
	}
	if got := ParseAcceptLanguage("fr-FR, en-US;q=0.8, zh-CN;q=0.9"); got != LocaleZhCN {
		t.Fatalf("higher q zh-CN should win, got %s", got)
	}
	if got := ParseAcceptLanguage("zh-CN;q=0.5, en-GB;q=0.9"); got != LocaleEnUS {
		t.Fatalf("higher q en-GB should resolve to en-US, got %s", got)
	}
}

func TestPlaceholderAndFallbackRender(t *testing.T) {
	b := &Bundle{
		zh: map[string]string{"demo.greet": "你好，{0}（共 {1} 项）"},
		en: map[string]string{"demo.greet": "Hello, {0} ({1} items)"},
	}
	if got := b.Render("demo.greet", []any{"AutoWonder", 3}, "diag", LocaleZhCN); got != "你好，AutoWonder（共 3 项）" {
		t.Fatalf("unexpected zh render: %s", got)
	}
	if got := b.Render("demo.greet", []any{"AutoWonder", 3}, "diag", LocaleEnUS); got != "Hello, AutoWonder (3 items)" {
		t.Fatalf("unexpected en render: %s", got)
	}
	if got := b.Render("missing.key", nil, "raw diagnostic preserved", LocaleEnUS); got != "raw diagnostic preserved" {
		t.Fatalf("expected diagnostic fallback, got %s", got)
	}
}
