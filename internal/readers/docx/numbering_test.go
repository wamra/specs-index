package docx

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/wamra/specs-index/internal/doctest"
	"github.com/wamra/specs-index/internal/matrixtest"
)

func TestFormatNumber(t *testing.T) {
	for _, tc := range []struct {
		v      int
		format string
		want   string
	}{
		{3, "decimal", "3"},
		{3, "decimalZero", "03"},
		{12, "decimalZero", "12"},
		{3, "none", ""},
		{3, "ordinalText", "3"}, // a format Word has and this reader does not: digits
		{1, "lowerLetter", "a"},
		{26, "lowerLetter", "z"},
		{27, "lowerLetter", "aa"},
		{28, "upperLetter", "BB"},
		{780, "lowerLetter", strings.Repeat("z", 30)},
		{781, "lowerLetter", "781"},
		{0, "lowerLetter", "0"},
		{4, "lowerRoman", "iv"},
		{1994, "upperRoman", "MCMXCIV"},
		{3999, "lowerRoman", "mmmcmxcix"},
		{4000, "upperRoman", "4000"},
		{0, "lowerRoman", "0"},
	} {
		if got := formatNumber(tc.v, tc.format); got != tc.want {
			t.Errorf("formatNumber(%d, %s) = %q, want %q", tc.v, tc.format, got, tc.want)
		}
	}
}

// What a list item looks like for each number format at its first and third
// item: 9 formats x 2 positions = 18, a small exhaustive space, so every
// combination runs.
var numberFormatMatrix = matrixtest.Matrix{
	Name: "docx-number-format-position",
	Dims: []matrixtest.Dim{
		{Name: "format", Levels: []string{"decimal", "decimalZero", "lowerLetter", "upperLetter", "lowerRoman", "upperRoman", "bullet", "none", "unknown"}},
		{Name: "item", Levels: []string{"first", "third"}},
	},
	Strategy: matrixtest.Full,
}

func TestNumberFormatMatrix(t *testing.T) {
	// the number Word shows for the first and the third item, from the
	// definition of each format
	shown := map[string][2]string{
		"decimal":     {"1", "3"},
		"decimalZero": {"01", "03"},
		"lowerLetter": {"a", "c"},
		"upperLetter": {"A", "C"},
		"lowerRoman":  {"i", "iii"},
		"upperRoman":  {"I", "III"},
		"none":        {"", ""},
		"unknown":     {"1", "3"},
	}
	matrixtest.Run(t, numberFormatMatrix, func(t *testing.T, c matrixtest.Combo) {
		format := c.Get("format")
		a, n := doctest.List(1, doctest.Level(0, 1, format, "%1."))
		p := doctest.Body(doctest.Heading(1, "List"))
		for i := 1; i <= 3; i++ {
			p.Document += doctest.Numbered("", 1, 0, "Item "+strconv.Itoa(i))
		}
		p.Numbering = a + n
		pos, item := 0, "Item 1"
		if c.Is("item", "third") {
			pos, item = 1, "Item 3"
		}
		want := "- " + shown[format][pos] + ". " + item
		if format == "decimal" || format == "decimalZero" || format == "unknown" {
			want = shown[format][pos] + ". " + item // a number as a list marker is written as is
		}
		if format == "bullet" {
			want = "- " + item
		}
		lines(t, read(t, p), want)
	})
}

// Numbering rules that Word applies and that change the numbers.
func TestNumberingRules(t *testing.T) {
	lvl := func(i int, extra, text string) string {
		return `<w:lvl w:ilvl="` + strconv.Itoa(i) + `"><w:start w:val="1"/><w:numFmt w:val="decimal"/>` + extra + `<w:lvlText w:val="` + text + `"/></w:lvl>`
	}
	// list 1: a legal level shows the numbers above it in digits
	a1, n1 := doctest.List(1, doctest.Level(0, 1, "upperRoman", "%1."),
		`<w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="lowerLetter"/><w:isLgl/><w:lvlText w:val="%1.%2"/></w:lvl>`)
	// list 2: level 2 restarts only after level 1, not after level 2 (restart 1)
	a2, n2 := doctest.List(2, lvl(0, "", "%1."), lvl(1, "", "%1.%2"), lvl(2, `<w:lvlRestart w:val="1"/>`, "%3)"))
	// list 3: level 1 never restarts
	a3, n3 := doctest.List(3, lvl(0, "", "%1."), lvl(1, `<w:lvlRestart w:val="0"/>`, "(%2)"))
	// list 4: the format is read from the compatibility fallback; list 11: a label of over 100 characters is dropped
	a4, n4 := doctest.List(4, `<w:lvl w:ilvl="0"><w:start w:val="1"/><mc:AlternateContent><mc:Choice Requires="w14"/><mc:Fallback><w:numFmt w:val="upperLetter"/></mc:Fallback></mc:AlternateContent><w:lvlText w:val="%1."/></w:lvl>`)
	a11, n11 := doctest.List(11, lvl(0, "", strings.Repeat("x", 101)+"%1"))
	// list 5: a definition without levels; an override that brings its own level; overrides that are ignored
	a5 := `<w:abstractNum w:abstractNumId="5"/>`
	n5 := `<w:num w:numId="5"><w:abstractNumId w:val="5"/><w:lvlOverride w:ilvl="0"><w:lvl w:ilvl="0"><w:start w:val="7"/><w:numFmt w:val="lowerRoman"/><w:lvlText w:val="[%1]"/></w:lvl></w:lvlOverride>` +
		`<w:lvlOverride w:ilvl="12"><w:startOverride w:val="3"/></w:lvlOverride><w:lvlOverride/></w:num>`
	// list 6: names a definition that does not exist
	n6 := `<w:num w:numId="6"><w:abstractNumId w:val="99"/></w:num>`
	// lists 8 and 9: a definition that is a link to the list of a numbering style
	a8 := `<w:abstractNum w:abstractNumId="8"><w:numStyleLink w:val="ListStyle"/></w:abstractNum>`
	n8 := `<w:num w:numId="8"><w:abstractNumId w:val="8"/></w:num>`
	a9, n9 := doctest.List(9, doctest.Level(0, 1, "lowerLetter", "%1)"))
	// list 12: a link to a style that does not exist, and list 13: a link that leads back to itself
	a12 := `<w:abstractNum w:abstractNumId="12"><w:numStyleLink w:val="NoSuchStyle"/></w:abstractNum>`
	n12 := `<w:num w:numId="12"><w:abstractNumId w:val="12"/></w:num>`
	a13 := `<w:abstractNum w:abstractNumId="13"><w:numStyleLink w:val="LoopStyle"/></w:abstractNum>`
	n13 := `<w:num w:numId="13"><w:abstractNumId w:val="13"/></w:num>`
	// list 10: the style of a paragraph carries the level
	a10, n10 := doctest.List(10, lvl(0, "", "%1."), lvl(1, "", "%1.%2"))

	styles := doctest.HeadingStyles() +
		`<w:style w:type="numbering" w:styleId="ListStyle"><w:name w:val="List Style"/><w:pPr><w:numPr><w:numId w:val="9"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="numbering" w:styleId="LoopStyle"><w:name w:val="Loop Style"/><w:pPr><w:numPr><w:numId w:val="13"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Sub"><w:name w:val="Sub"/><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="10"/></w:numPr></w:pPr></w:style>`

	p := doctest.Parts{Styles: styles}
	item := func(num, lvl int, s string) { p.Document += doctest.Numbered("", num, lvl, s) }
	p.Document += doctest.Heading(1, "Rules")
	item(1, 0, "legal one")
	item(1, 1, "legal one-a")
	item(1, 1, "legal one-b")
	item(1, 0, "legal two")
	item(1, 1, "legal two-a")
	item(2, 0, "r first")
	item(2, 1, "r first-1")
	item(2, 2, "r first-1-1")
	item(2, 2, "r first-1-2")
	item(2, 1, "r first-2")
	item(2, 2, "r first-2-1")
	item(2, 0, "r second")
	item(2, 1, "r second-1")
	item(2, 2, "r second-1-1")
	item(3, 0, "n first")
	item(3, 1, "n first-1")
	item(3, 0, "n second")
	item(3, 1, "n second-2")
	item(4, 0, "fallback format")
	item(11, 0, "long label")
	item(5, 0, "overridden level")
	item(5, 0, "overridden again")
	item(5, 3, "undefined level")
	item(6, 0, "list without a definition")
	item(77, 0, "list that does not exist")
	item(8, 0, "through a style link")
	item(12, 0, "link to a missing style")
	item(13, 0, "link that returns")
	item(10, 0, "style level top")
	p.Document += doctest.Styled("Sub", doctest.Run("style level sub"))
	p.Document += `<w:p><w:pPr><w:numPr><w:numId w:val="0"/></w:numPr></w:pPr>` + doctest.Run("numbering switched off") + `</w:p>`
	p.Numbering = a1 + a2 + a3 + a4 + a5 + a8 + a9 + a10 + a11 + a12 + a13 + n1 + n2 + n3 + n4 + n5 + n6 + n8 + n9 + n10 + n11 + n12 + n13
	text := read(t, p)
	lines(t, text,
		"- I. legal one",
		"  - 1.1 legal one-a",
		"  - 1.2 legal one-b",
		"- II. legal two",
		"  - 2.1 legal two-a",
		"1. r first",
		"  - 1.1 r first-1",
		"    1) r first-1-1",
		"    2) r first-1-2",
		"  - 1.2 r first-2",
		"    3) r first-2-1", // level 2 does not restart after level 1
		"2. r second",
		"  - 2.1 r second-1",
		"    1) r second-1-1", // but it does after level 0
		"1. n first",
		"  - (1) n first-1",
		"2. n second",
		"  - (2) n second-2", // level 1 never restarts
		"- A. fallback format",
		"long label",
		"- [vii] overridden level",
		"- [viii] overridden again",
		"undefined level",
		"list without a definition",
		"list that does not exist",
		"- a) through a style link",
		"link to a missing style",
		"link that returns",
		"1. style level top",
		"  - 1.1 style level sub",
		"numbering switched off",
	)
	absent(t, text, "xxxxxxxx")
}

func TestStyleOutlineAndHeadingNames(t *testing.T) {
	styled := func(id, name, ppr string) string {
		return `<w:style w:type="paragraph" w:styleId="` + id + `"><w:name w:val="` + name + `"/><w:pPr>` + ppr + `</w:pPr></w:style>`
	}
	styles := `<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		styled("H3", "Heading 3", "") + // named, no outline level
		styled("Deep", "Deep", `<w:outlineLvl w:val="9"/>`) + // 9 is body text
		styled("Out2", "Out2", `<w:outlineLvl w:val="1"/>`) +
		styled("Based", "Based", "") // nothing of its own and based on nothing
	body := `<w:p><w:pPr><w:pStyle w:val="H3"/></w:pPr>` + doctest.Run("Named three") + `</w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Deep"/></w:pPr>` + doctest.Run("Deep body") + `</w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Out2"/></w:pPr>` + doctest.Run("Outline two") + `</w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Based"/><w:outlineLvl w:val="4"/></w:pPr>` + doctest.Run("Own five") + `</w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Out2"/><w:outlineLvl w:val="9"/></w:pPr>` + doctest.Run("Own nine") + `</w:p>` +
		`<w:p><w:pPr><w:pStyle w:val="Based"/></w:pPr>` + doctest.Run("Plain") + `</w:p>`
	text := read(t, doctest.Parts{Styles: styles, Document: body})
	lines(t, text, "### Named three", "Deep body", "## Outline two", "##### Own five", "Own nine", "Plain")
}

func TestStyleFormattingDrivesGuessedHeadings(t *testing.T) {
	// no heading style at all: a character style holds the size and the weight,
	// the document defaults hold the body size
	styles := `<w:docDefaults><w:rPrDefault><w:rPr><w:sz w:val="22"/></w:rPr></w:rPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="character" w:styleId="Big"><w:name w:val="Big"/><w:rPr><w:b/><w:sz w:val="36"/></w:rPr></w:style>` +
		`<w:style w:type="character" w:styleId="Medium"><w:name w:val="Medium"/><w:basedOn w:val="Big"/><w:rPr><w:b w:val="0"/><w:sz w:val="28"/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="BigPara"><w:name w:val="BigPara"/><w:rPr><w:b/><w:sz w:val="30"/></w:rPr></w:style>`
	run := func(style, s string) string {
		return `<w:p><w:r><w:rPr><w:rStyle w:val="` + style + `"/></w:rPr><w:t>` + s + `</w:t></w:r></w:p>`
	}
	para := func(s string) string { return doctest.Para(s) }
	text := read(t, doctest.Parts{Styles: styles, Document: run("Big", "Order service") +
		para("This document describes the order service in some plain words, one sentence.") +
		para("Another sentence of the body text, also plain.") +
		`<w:p><w:pPr><w:pStyle w:val="BigPara"/></w:pPr><w:r><w:t>Scope</w:t></w:r></w:p>` +
		para("More plain body text follows the heading here.") +
		run("Medium", "Medium line not bold")})
	lines(t, text, "# Order service", "## Scope")
	// the character style that turns bold off and is of body size or larger is not a heading
	if strings.Contains(text, "# Medium line") {
		t.Errorf("a line whose style turns bold off became a heading:\n%s", text)
	}
}

func TestBooleanValuesOfRuns(t *testing.T) {
	// w:b with a false value is not bold, whatever spelling says it
	for _, off := range []string{"0", "false", "off", "none"} {
		bold := `<w:p><w:r><w:rPr><w:b w:val="` + off + `"/><w:sz w:val="40"/></w:rPr><w:t>Not bold large</w:t></w:r></w:p>`
		small := doctest.Para("Plain body text of the document stays small and ordinary here.")
		text := read(t, doctest.Parts{Document: bold + small})
		if strings.Contains(text, "# Not bold") || strings.Contains(text, "**Not bold") {
			t.Errorf("w:b w:val=%q was read as bold:\n%s", off, text)
		}
	}
}

// A label text of up to 100 characters is kept (only a longer one is
// dropped), and a legal level keeps the leading zero of a level above it
// that is numbered "01, 02, ...": legal numbering turns the levels above
// into digits, and those already are.
func TestLabelLengthLimitAndLegalLeadingZero(t *testing.T) {
	longest := strings.Repeat("x", 98) + "%1" // 100 characters
	a1, n1 := doctest.List(1, doctest.Level(0, 1, "decimal", longest))
	a2, n2 := doctest.List(2, doctest.Level(0, 1, "decimalZero", "%1."),
		`<w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimalZero"/><w:isLgl/><w:lvlText w:val="%1.%2"/></w:lvl>`)
	p := doctest.Body(doctest.Heading(1, "Labels"))
	p.Document += doctest.Numbered("", 1, 0, "longest label")
	p.Document += doctest.Numbered("", 2, 0, "zero top")
	p.Document += doctest.Numbered("", 2, 1, "zero legal")
	p.Numbering = a1 + a2 + n1 + n2
	text := read(t, p)
	var got []string
	for _, l := range strings.Split(text, "\n") {
		for _, item := range []string{"longest label", "zero top", "zero legal"} {
			if strings.HasSuffix(l, item) {
				got = append(got, strings.TrimLeft(strings.TrimPrefix(strings.TrimSpace(l), "- "), " "))
			}
		}
	}
	want := []string{strings.Repeat("x", 98) + "1 longest label", "01. zero top", "01.01 zero legal"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("labelled lines = %q, want %q\n%s", got, want, text)
	}
}
