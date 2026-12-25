package fsvm

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTrigramTable(t *testing.T) {
	for i, tr := range Trigrams {
		if tr.Code != 7-i {
			t.Errorf("%s code=%d", tr.Name, tr.Code)
		}
		// bits string must equal the binary of code.
		want := []byte("000")
		for b := 0; b < 3; b++ {
			if tr.Code&(4>>uint(b)) != 0 {
				want[b] = '1'
			}
		}
		if string(want) != tr.Bits {
			t.Errorf("%s bits=%s want %s", tr.Name, tr.Bits, want)
		}
	}
}

func TestEventMapping(t *testing.T) {
	if got := EventTag(EventDilate); got != "[bagua:zhen:100:4:policy-boundary:act]" {
		t.Fatal(got)
	}
	if got := EventTag(EventMarker); got != "[bagua:li:101:5:evidenced-policy:ground]" {
		t.Fatal(got)
	}
	if EventTag(EventNone) != "" {
		t.Fatal("idle must not be tagged")
	}
	if EndTag() != "[bagua:kun:000:0:ungrounded-prose:eof]" {
		t.Fatal(EndTag())
	}
}

func TestOracleByte(t *testing.T) {
	cases := []struct {
		code, rank int
		p, h       bool
		want       int
	}{
		{5, 0, false, false, 5},
		{5, 0, true, true, 5 + 64 + 128},
		{0, 1, true, false, 8 + 64},
		{7, 3, false, true, 7 + 24 + 128},
	}
	for _, c := range cases {
		if got := OracleByte(c.code, c.rank, c.p, c.h); got != c.want {
			t.Errorf("%+v got %d", c, got)
		}
	}
}

func TestFanin(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{nil, "kun"},
		{[]string{"qian", "li"}, "li"},
		{[]string{"li", "zhen"}, "zhen"},
		{[]string{"zhen", "dui", "li"}, "dui"},
		{[]string{"kan", "dui", "qian"}, "kan"},
		{[]string{"xun", "kan"}, "xun"},
		{[]string{"gen", "xun", "qian"}, "gen"},
	}
	for _, c := range cases {
		got, err := Fanin(c.in...)
		if err != nil || got != c.want {
			t.Errorf("%v -> %q,%v want %q", c.in, got, err, c.want)
		}
	}
	if _, err := Fanin("bogus"); err == nil {
		t.Fatal("unknown name accepted")
	}
}

func TestSummaryBagua(t *testing.T) {
	empty := mustNew(t, Options{})
	b := empty.Bagua()
	if b.Trigram != "kun" || b.EvidenceRank != 1 || b.EvidenceTier != "none" {
		t.Fatalf("%+v", b)
	}
	s := mustNew(t, Options{})
	_ = s.IngestBitString("0000000000", nil)
	b = s.Bagua()
	if b.Trigram != "li" || b.EvidenceRank != 0 || b.Byte != 5+64+128 {
		t.Fatalf("%+v", b)
	}
	_ = s.IngestBitString("11", nil)
	b = s.Bagua()
	if b.Trigram != "zhen" || b.Byte != 4+64+128 {
		t.Fatalf("%+v", b)
	}
	// byte formula for rank 0: code + 64*parity + 128*holds
	if b.Byte != OracleByte(b.Code, b.EvidenceRank, b.ParetoParity, b.Holds) {
		t.Fatal("byte formula")
	}
}

func TestSummaryJSON(t *testing.T) {
	s := mustNew(t, Options{Mode: SketchV2})
	_ = s.IngestBitString("11001100000000011", nil)
	raw, err := json.Marshal(s.Summarize())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	bg := m["bagua"].(map[string]any)
	for _, k := range []string{"v", "trigram", "bits", "code", "meaning", "act", "evidence_tier", "evidence_rank", "pareto_parity", "holds", "byte"} {
		if _, ok := bg[k]; !ok {
			t.Errorf("bagua missing %q", k)
		}
	}
	if !strings.HasPrefix(m["sketch"].(string), "0x") || m["sketch_mode"] != "v2" {
		t.Fatalf("%v", m)
	}
	if m["tag"] != "[bagua:kun:000:0:ungrounded-prose:eof]" {
		t.Fatal(m["tag"])
	}
}

func TestNewBaguaUnknown(t *testing.T) {
	if _, err := NewBagua("nope", "eval", 0, true, true); err == nil {
		t.Fatal("expected error")
	}
}
