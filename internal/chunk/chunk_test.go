package chunk

import (
	"fmt"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestShortTextIsOneChunkWithEverything(t *testing.T) {
	cs := Compose("Plan > Intake", "FR-1", "Receive parcels", "The depot shall log each parcel.")
	if len(cs) != 1 {
		t.Fatalf("chunks = %d", len(cs))
	}
	want := "Plan > Intake\nFR-1\nReceive parcels\nThe depot shall log each parcel."
	if cs[0].Text != want {
		t.Errorf("text = %q", cs[0].Text)
	}
	if got := string([]rune(cs[0].Text)[cs[0].ContentStart:]); got != "The depot shall log each parcel." {
		t.Errorf("content = %q", got)
	}
	if Compose("", "", "", "") != nil {
		t.Error("nothing to say must give no chunk")
	}
}

func sentences(n int) string {
	var out []string
	for i := range n {
		out = append(out, fmt.Sprintf("Sentence number %d describes how the ward records observations for bed %d.", i, i))
	}
	return strings.Join(out, " ")
}

func TestLongTextIsSplitIntoOverlappingWindowsAndNothingIsLost(t *testing.T) {
	body := sentences(120)
	cs := Compose("Ward > Observations", "OBS-1", "Records", body)
	if len(cs) < 4 {
		t.Fatalf("chunks = %d", len(cs))
	}
	var all string
	for i, c := range cs {
		if n := utf8.RuneCountInString(c.Text); n > MaxRunes {
			t.Errorf("window %d has %d runes", i, n)
		}
		if !strings.HasPrefix(c.Text, "Ward > Observations\nOBS-1\nRecords\n") {
			t.Errorf("window %d lacks the header: %q", i, c.Text[:60])
		}
		content := string([]rune(c.Text)[c.ContentStart:])
		if i > 0 {
			first, _, _ := strings.Cut(content, "\n")
			if first == "" || !strings.Contains(string([]rune(cs[i-1].Text)), first) {
				t.Errorf("window %d does not overlap the one before: %q", i, first)
			}
		}
		all += " " + strings.ReplaceAll(content, "\n", " ")
	}
	for i := range 120 {
		if !strings.Contains(all, fmt.Sprintf("for bed %d.", i)) {
			t.Errorf("sentence %d is lost", i)
		}
	}
}

func table(rows int) string {
	out := []string{"| Lane | Rule |", "|------|------|"}
	for i := range rows {
		out = append(out, fmt.Sprintf("| L%d | the sorter keeps lane %d clear of oversize parcels |", i, i))
	}
	return strings.Join(out, "\n")
}

func TestShortTableStaysWhole(t *testing.T) {
	body := sentences(22) + "\n" + table(8)
	for _, w := range Windows(body, 1000, 100) {
		if strings.Contains(w, "| L0 |") && !strings.Contains(w, "| L7 |") {
			t.Errorf("table split: %q", w)
		}
	}
}

func TestLongTableRepeatsItsHeaderRow(t *testing.T) {
	ws := Windows("Lanes follow.\n"+table(80), 600, 100)
	if len(ws) < 5 {
		t.Fatalf("windows = %d", len(ws))
	}
	seen := 0
	for i, w := range ws {
		if utf8.RuneCountInString(w) > 600 {
			t.Errorf("window %d too long", i)
		}
		if strings.Contains(w, "| L") {
			if !strings.Contains(w, "| Lane | Rule |\n|------|------|\n") {
				t.Errorf("window %d has rows without the header: %q", i, w)
			}
		}
		seen += strings.Count(w, "oversize parcels |")
	}
	if seen != 80 {
		t.Errorf("rows seen = %d, want each exactly once", seen)
	}
}

func TestLongContextKeepsTheNearestHeadings(t *testing.T) {
	got := Context([]string{strings.Repeat("a", 200), strings.Repeat("b", 200), "Leaf"})
	if got != strings.Repeat("b", 200)+" > Leaf" {
		t.Errorf("context = %q", got)
	}
}

func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func FuzzWindows(f *testing.F) {
	f.Add(sentences(10), 200, 40)
	f.Add("x\n"+table(10), 90, 30)
	f.Add("| a |\n| "+strings.Repeat("é ", 300)+"|", 50, 10)
	f.Add(strings.Repeat("z", 500), 7, 2)
	f.Fuzz(func(t *testing.T, content string, size, overlap int) {
		if !utf8.ValidString(content) || size < 2 || size > 5000 || len(content) > 20000 {
			t.Skip()
		}
		ws := Windows(content, size, overlap)
		var all strings.Builder
		for _, w := range ws {
			if utf8.RuneCountInString(w) > size {
				t.Fatalf("window of %d runes, size %d", utf8.RuneCountInString(w), size)
			}
			all.WriteString(squash(w))
		}
		// every non-space rune of the content is in some window
		have := map[rune]int{}
		for _, r := range all.String() {
			have[r]++
		}
		for _, r := range squash(content) {
			have[r]--
			if have[r] < 0 {
				t.Fatalf("rune %q lost", r)
			}
		}
	})
}
