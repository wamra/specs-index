package corpus

// Reference documents of the generalisation corpus: which references are
// dangling. A reference is dangling when it looks as if it should resolve and
// does not: an ID of a scheme the project defines with no definition, or a
// section number or title that a document with numbered sections lacks. A
// reference to a scheme nothing defines (an upstream or test artefact kept
// elsewhere), a URL, and a section of a document without numbered sections are
// not. The labels were made by reading the text.

func init() { addGen(genRefSources, genRefCovers) }

var genRefCovers = map[string][]string{
	"gen/g42_refs_numbered.txt":   {"section numbers and quoted titles that exist in several heading styles, ones that do not, undefined IDs of a defined and of an undefined scheme, a URL"},
	"gen/g43_refs_unnumbered.txt": {"section references in a document without numbered sections, undefined IDs of a defined and of an undefined scheme"},
}

var genRefSources = map[string]string{
	"gen/g42_refs_numbered.txt": gsrc(`
# Orchard Cold Chain

## 1. Scope of loads

{{i of=a1}}OC-1{{/}}: {{r ref=a1 kind=functional}}The logger shall tag each bin with its block, see {{l src=a1 dst=?section-2.1 rel=references}}section 2.1{{/}}.{{/}}

## 2. Cooling

### 2.1) Pre-cooling

{{i of=a2}}OC-2{{/}}: {{r ref=a2 kind=functional}}The cooler shall start within an hour of picking, see {{l src=a2 dst=?section-3 rel=references}}section 3{{/}}.{{/}}

### 2.2: Holding

{{i of=a3}}OC-3{{/}}: {{r ref=a3 kind=functional}}The cooler shall hold fruit at one degree, see {{l src=a3 dst=?section-2.2 rel=references}}section 2.2{{/}}.{{/}}

## Section 3: Dispatch checks

{{i of=a4}}OC-4{{/}}: {{r ref=a4 kind=functional}}The dispatcher shall check the core temperature as described in "Dispatch checks", see {{l src=a4 dst=?section-Dispatch-checks rel=references}}"Dispatch checks,"{{/}} before loading.{{/}}

## 4. Returns

{{i of=a5}}OC-5{{/}}: {{r ref=a5 kind=functional}}The dispatcher shall hold a returned bin, see {{l src=a5 dst=?section-Returns rel=references}}"Returns"{{/}}.{{/}}

{{i of=a6}}OC-6{{/}}: {{r ref=a6 kind=functional flags=dangling_ref}}The dispatcher shall print a label, see {{l src=a6 dst=?section-7.4 rel=references flags=dangling_ref}}section 7.4{{/}}.{{/}}

{{i of=a7}}OC-7{{/}}: {{r ref=a7 kind=functional flags=dangling_ref}}The dispatcher shall quarantine a warm bin, see {{l src=a7 dst=?section-Quarantine-bay rel=references flags=dangling_ref}}"Quarantine bay"{{/}}.{{/}}

{{i of=a8}}OC-8{{/}}: {{r ref=a8 kind=functional flags=dangling_ref}}The dispatcher shall reuse the picking date, as per {{l src=a8 dst=?OC-40 rel=references flags=dangling_ref}}OC-40{{/}}.{{/}}

{{i of=a9}}OC-9{{/}}: {{r ref=a9 kind=functional}}The logger shall keep the audit trail that satisfies {{l src=a9 dst=?GRW-7 rel=implements}}GRW-7{{/}}.{{/}}

{{i of=a10}}OC-10{{/}}: {{r ref=a10 kind=functional}}The logger shall follow the packing code, see {{l src=a10 dst=?https://example.org/packing rel=references}}https://example.org/packing{{/}}.{{/}}

{{i of=a11}}OC-11{{/}}: {{r ref=a11 kind=functional}}The logger shall export a season, as per {{l src=a11 dst=a2 rel=references}}OC-2{{/}}.{{/}}
`),

	"gen/g43_refs_unnumbered.txt": gsrc(`
# Choir Library

## Lending

| ID | Requirement | Related to |
|----|-------------|------------|
| {{i of=m1}}CL-1{{/}} | {{r ref=m1 kind=functional}}The librarian screen shall list every score on loan.{{/}} | {{l src=m1 dst=?NEED-2 rel=references}}NEED-2{{/}} |
| {{i of=m2}}CL-2{{/}} | {{r ref=m2 kind=functional flags=dangling_ref}}The librarian screen shall flag a score that is a month late.{{/}} | {{l src=m2 dst=?CL-77 rel=references flags=dangling_ref}}CL-77{{/}} |

## Catalogue

{{i of=n1}}CL-3{{/}}: {{r ref=n1 kind=functional}}The catalogue shall sort by composer, see {{l src=n1 dst=?section-Lending rel=references}}"Lending"{{/}}.{{/}}

{{i of=n2}}CL-4{{/}}: {{r ref=n2 kind=functional}}The catalogue shall follow the shelving rules, see {{l src=n2 dst=?section-5.1 rel=references}}section 5.1{{/}}.{{/}}

{{i of=n3}}CL-5{{/}}: {{r ref=n3 kind=functional}}The catalogue shall print spine labels, see {{l src=n3 dst=?section-Label-stock rel=references}}"Label stock"{{/}}.{{/}}

{{i of=n4}}CL-6{{/}}: {{r ref=n4 kind=functional}}The catalogue shall satisfy the retention rule and traces to {{l src=n4 dst=?POL-3 rel=traces_to}}POL-3{{/}}.{{/}}

## Coverage

| Test case | Requirement |
|-----------|-------------|
| CHK-1 | {{l src=m1 dst=?CHK-1 rel=verified_by}}CL-1{{/}} |
`),
}
