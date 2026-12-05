package policy

import "testing"

func TestRecipientPatterns(t *testing.T) {
	p := Policy{SendTo: []string{"*@Example.ch", "@team.test", "boss@corp.test"}}
	for addr, ok := range map[string]bool{
		"ann@example.ch": true, "ANN@EXAMPLE.CH": true, "x@team.test": true, "boss@corp.test": true,
		"other@corp.test": false, "ann@example.ch.evil.test": false, "ann@sub.example.ch": false,
	} {
		if err := p.CheckRecipients("send", []string{addr}); (err == nil) != ok {
			t.Errorf("%s: allowed=%v, want %v", addr, err == nil, ok)
		}
	}
	if err := (Policy{}).CheckRecipients("send", []string{"anyone@anywhere.test"}); err != nil {
		t.Error("an empty send_to allows everyone")
	}
}

func TestLevelsAreOrderedAndParse(t *testing.T) {
	prev := Level(-1)
	for _, n := range Names() {
		l, err := Parse(n)
		if err != nil || l <= prev || l.String() != n {
			t.Fatalf("%s: %v %v", n, l, err)
		}
		prev = l
	}
	if prev != Full {
		t.Error("full must be the highest level")
	}
}
