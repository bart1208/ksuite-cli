package address

import "testing"

func TestValid(t *testing.T) {
	for s, want := range map[string]bool{
		"ann@example.ch":                 true,
		"Ann.Lee+tag@sub.example.ch":     true,
		"o'neil@example.ch":              true,
		"jörg@bücher.ch":                 true,
		"":                               false,
		"ann":                            false,
		"@example.ch":                    false,
		"ann@":                           false,
		" ann@example.ch":                false,
		"Ann <ann@example.ch>":           false,
		"<ann@example.ch>":               false,
		"ann@example.ch (work)":          false,
		"evil@evil.test,me@example.ch":   false,
		"evil@evil.test;me@example.ch":   false,
		"evil@evil.test me@example.ch":   false,
		"evil@evil.test\nme@example.ch":  false,
		"<evil@evil.test>me@example.ch":  false,
		"evil@evil.test@example.ch":      false,
		`"evil@evil.test,me"@example.ch`: false,
		"evil@evil.test，me@example.ch":   false,
		"evil＠evil.test，me@example.ch":   false,
		"evil@evil.test\u00a0@x.ch":      false,
		"a\u202eb@example.ch":            false,
	} {
		if got := Valid(s); got != want {
			t.Errorf("Valid(%q) = %v, want %v", s, got, want)
		}
	}
}
