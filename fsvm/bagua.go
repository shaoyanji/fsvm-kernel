package fsvm

import "fmt"

// Trigram is one row of the canonical Bagua table.
type Trigram struct {
	Glyph   string
	Name    string
	Bits    string
	Code    int
	Meaning string
	Act     string
}

// Trigrams is the canonical table, ordered qian..kun (code 7..0).
var Trigrams = [8]Trigram{
	{"☰", "qian", "111", 7, "full-triad-oracle", "synthesize"},
	{"☱", "dui", "110", 6, "structural-policy", "validate"},
	{"☲", "li", "101", 5, "evidenced-policy", "ground"},
	{"☳", "zhen", "100", 4, "policy-boundary", "act"},
	{"☴", "xun", "011", 3, "typed-claim", "tension"},
	{"☵", "kan", "010", 2, "ontology-only", "uncertainty"},
	{"☶", "gen", "001", 1, "epistemic-only", "halt"},
	{"☷", "kun", "000", 0, "ungrounded-prose", "eof"},
}

// LookupTrigram finds a trigram by name.
func LookupTrigram(name string) (Trigram, bool) {
	for _, t := range Trigrams {
		if t.Name == name {
			return t, true
		}
	}
	return Trigram{}, false
}

// Tag renders the canonical greppable tag.
func (t Trigram) Tag() string {
	return fmt.Sprintf("[bagua:%s:%s:%d:%s:%s]", t.Name, t.Bits, t.Code, t.Meaning, t.Act)
}

// Bagua is the JSON annotation object (key "bagua").
type Bagua struct {
	V            int    `json:"v"`
	Trigram      string `json:"trigram"`
	Bits         string `json:"bits"`
	Code         int    `json:"code"`
	Meaning      string `json:"meaning"`
	Act          string `json:"act"`
	EvidenceTier string `json:"evidence_tier"`
	EvidenceRank int    `json:"evidence_rank"`
	ParetoParity bool   `json:"pareto_parity"`
	Holds        bool   `json:"holds"`
	Byte         int    `json:"byte"`
}

// OracleByte computes code + rank*8 + parity*64 + holds*128.
func OracleByte(code, rank int, parity, holds bool) int {
	b := code + rank*8
	if parity {
		b += 64
	}
	if holds {
		b += 128
	}
	return b
}

// NewBagua builds an annotation for the named trigram.
func NewBagua(name, tier string, rank int, parity, holds bool) (Bagua, error) {
	t, ok := LookupTrigram(name)
	if !ok {
		return Bagua{}, fmt.Errorf("unknown trigram %q", name)
	}
	return Bagua{
		V: 1, Trigram: t.Name, Bits: t.Bits, Code: t.Code, Meaning: t.Meaning,
		Act: t.Act, EvidenceTier: tier, EvidenceRank: rank,
		ParetoParity: parity, Holds: holds, Byte: OracleByte(t.Code, rank, parity, holds),
	}, nil
}

// Tag renders the greppable tag for the annotation.
func (b Bagua) Tag() string {
	return fmt.Sprintf("[bagua:%s:%s:%d:%s:%s]", b.Trigram, b.Bits, b.Code, b.Meaning, b.Act)
}

// EventTrigram maps an event kind to its trigram name: DILATE -> zhen
// (event boundary), MARKER -> li (evidence marker). EventNone has no mapping
// ("" , false): idle is not an event, and kun is reserved for stream end.
func EventTrigram(k EventKind) (string, bool) {
	switch k {
	case EventDilate:
		return "zhen", true
	case EventMarker:
		return "li", true
	}
	return "", false
}

// EventTag returns the tag for an event, or "" for EventNone.
func EventTag(k EventKind) string {
	n, ok := EventTrigram(k)
	if !ok {
		return ""
	}
	t, _ := LookupTrigram(n)
	return t.Tag()
}

// EndTag is the tag for stream end (kun/eof, out-of-band transport only).
func EndTag() string {
	t, _ := LookupTrigram("kun")
	return t.Tag()
}

// faninOrder lists trigram names from highest to lowest precedence
// (defensive beats forward).
var faninOrder = [8]string{"gen", "xun", "kan", "dui", "zhen", "li", "qian", "kun"}

// Fanin returns the winning trigram name among names by the fan-in
// precedence gen > xun > kan > dui > zhen > li > qian > kun. Unknown names
// are an error; an empty input yields "kun".
func Fanin(names ...string) (string, error) {
	rank := map[string]int{}
	for i, n := range faninOrder {
		rank[n] = i
	}
	best := len(faninOrder)
	for _, n := range names {
		r, ok := rank[n]
		if !ok {
			return "", fmt.Errorf("unknown trigram %q", n)
		}
		if r < best {
			best = r
		}
	}
	if best == len(faninOrder) {
		return "kun", nil
	}
	return faninOrder[best], nil
}

// Posture is the trigram describing a finished stream: zhen when any
// dilation (boundary) was seen, else li when any marker was seen, else kun.
// This follows the fan-in order (zhen > li > kun).
func (s *State) Posture() string {
	var names []string
	if s.Dilations > 0 {
		names = append(names, "zhen")
	}
	if s.Markers > 0 {
		names = append(names, "li")
	}
	n, _ := Fanin(names...)
	return n
}

// EvidenceRank is 0 once any bit was processed (tier "eval"), and 1 for an
// empty state (tier "none").
func (s *State) EvidenceRank() (tier string, rank int) {
	if s.BitsProcessed > 0 {
		return "eval", 0
	}
	return "none", 1
}

// Bagua builds the summary annotation. holds reflects State.Valid;
// pareto_parity is true when events never outnumber bits processed.
func (s *State) Bagua() Bagua {
	tier, rank := s.EvidenceRank()
	parity := s.Dilations+s.Markers <= s.BitsProcessed
	b, _ := NewBagua(s.Posture(), tier, rank, parity, s.Valid())
	return b
}

// Summary is the externally visible view of a State.
type Summary struct {
	Width         int    `json:"width"`
	Sketch        string `json:"sketch_mode"`
	SketchValue   string `json:"sketch"`
	SketchDelta   int    `json:"sketch_delta"`
	R             uint32 `json:"r"`
	Window        string `json:"window"`
	LastBit       int    `json:"last_bit"`
	ZeroRun       uint64 `json:"zero_run"`
	BitsProcessed uint64 `json:"bits_processed"`
	Dilations     uint64 `json:"dilations"`
	Markers       uint64 `json:"markers"`
	Tag           string `json:"tag"`
	Bagua         Bagua  `json:"bagua"`
}

// Summarize returns the summary of the state. Tag is the stream-end tag
// (kun) since a summary is produced at stream end; Bagua carries the posture.
func (s *State) Summarize() Summary {
	return Summary{
		Width: int(s.Width), Sketch: s.Mode.String(),
		SketchValue: fmt.Sprintf("0x%016x", s.Sketch), SketchDelta: int(s.SketchDelta),
		R: s.R, Window: s.WindowBits(), LastBit: int(s.LastBit), ZeroRun: s.ZeroRun,
		BitsProcessed: s.BitsProcessed, Dilations: s.Dilations, Markers: s.Markers,
		Tag: EndTag(), Bagua: s.Bagua(),
	}
}
