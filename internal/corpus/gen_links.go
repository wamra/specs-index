package corpus

// Link documents of the generalisation corpus, written after the link
// extractor, with other wording than the in-repo link documents. A link label
// names the requirement the text is written for (src) and the target (dst, a
// requirement ref, or ?text for a target no requirement defines; a section
// reference is ?section-N); rel is the relation of the edge from src to dst.
// "Derived from: X" written for Y is the edge X parent_of Y.

func init() {
	for n, v := range genLinkSources {
		genSources[n] = v
	}
	for n, v := range genLinkCovers {
		genCovers[n] = v
		badCovers[n] = v
	}
}

var genLinkCovers = map[string][]string{
	"gen/g26_links_field_lines.txt": {"field lines under ID headings: Traces to, Derived from, Satisfies, Depends on", "a field naming an artifact no requirement defines"},
	"gen/g27_links_prose.txt":       {"refines, supersedes, conflicts with, verifies, satisfies, derived from, see section, see a quoted title", "a plain mention of another requirement", "standards named after a cross-reference phrase are not links", "a number after covers or satisfies is not a section"},
	"gen/g28_links_tables.txt":      {"a Parent column, a reverse trace matrix with a Test case first column, a forward matrix with Satisfies and Related to, a ditto cell"},
}

var genLinkSources = map[string]string{
	"gen/g26_links_field_lines.txt": gsrc(`
# Infusion Pump Controller

## {{i of=p1}}PMP-1{{/}} Dose limit
Priority: P0
Traces to: {{l src=p1 dst=?SAF-4 rel=traces_to}}SAF-4{{/}}

{{r ref=p1 kind=functional}}The pump shall refuse a dose above the programmed limit.{{/}}

## {{i of=p2}}PMP-2{{/}} Occlusion alarm
Derived from: {{l src=p1 dst=p2 rel=parent_of}}PMP-1{{/}}

{{r ref=p2 kind=functional}}The pump shall raise an alarm within two seconds of an occlusion.{{/}}

## {{i of=p3}}PMP-3{{/}} Alarm log
Satisfies: {{l src=p3 dst=?SAF-9 rel=implements}}SAF-9{{/}}, {{l src=p3 dst=?SAF-11 rel=implements}}SAF-11{{/}}
Depends on: {{l src=p3 dst=p2 rel=depends_on}}PMP-2{{/}}

{{r ref=p3 kind=functional}}The pump shall store every alarm with a timestamp.{{/}}
`),

	"gen/g27_links_prose.txt": gsrc(`
# Ticket Kiosk

## Sales

- {{i of=k1}}FR-1{{/}}: {{r ref=k1 kind=functional}}The kiosk shall accept contactless cards.{{/}}
- {{i of=k2}}FR-2{{/}}: {{r ref=k2 kind=functional}}The kiosk shall print a receipt for every sale; this refines {{l src=k1 dst=k2 rel=parent_of}}FR-1{{/}}.{{/}}
- {{i of=k3}}FR-3{{/}}: {{r ref=k3 kind=functional}}The kiosk shall lock after five failed PIN entries.{{/}}
- {{i of=k4}}FR-4{{/}}: {{r ref=k4 kind=functional}}The kiosk shall lock after three failed PIN entries and it supersedes {{l src=k4 dst=k3 rel=supersedes}}FR-3{{/}}.{{/}}
- {{i of=k5}}FR-5{{/}}: {{r ref=k5 kind=functional}}The kiosk shall accept cash and it conflicts with {{l src=k5 dst=k1 rel=conflicts_with}}FR-1{{/}} on an unattended platform.{{/}}
- {{i of=k6}}FR-6{{/}}: {{r ref=k6 kind=functional}}The kiosk shall show the fare computed by {{l src=k6 dst=k2 rel=references}}FR-2{{/}}.{{/}}
- {{i of=k7}}FR-7{{/}}: {{r ref=k7 kind=functional}}The kiosk shall refund a cancelled sale, see {{l src=k7 dst=?section-Refunds rel=references}}"Refunds"{{/}}.{{/}}
- {{i of=k8}}FR-8{{/}}: {{r ref=k8 kind=functional}}The kiosk shall keep a sales journal that satisfies {{l src=k8 dst=?BRD-12 rel=implements}}BRD-12{{/}} and {{l src=k8 dst=?BRD-14 rel=implements}}BRD-14{{/}}.{{/}}
- {{i of=k9}}FR-9{{/}}: {{r ref=k9 kind=functional}}The kiosk shall exercise the printer self test, which verifies {{l src=k2 dst=k9 rel=verified_by}}FR-2{{/}}.{{/}}
- {{i of=k10}}FR-10{{/}}: {{r ref=k10 kind=nonfunctional}}The kiosk shall encrypt card data in transit, in accordance with TLS-1.3 and ISO-27001.{{/}}
- {{i of=k11}}FR-11{{/}}: {{r ref=k11 kind=nonfunctional}}The kiosk shall run on battery and covers 3.5 hours of an outage.{{/}}
- {{i of=k12}}FR-12{{/}}: {{r ref=k12 kind=functional}}The kiosk shall greet the rider, see {{l src=k12 dst=?section-4.2 rel=references}}section 4.2{{/}}.{{/}}
- {{i of=k13}}FR-13{{/}}: {{r ref=k13 kind=functional}}The kiosk shall derive the day pass price from the zone, as described in the appendix.{{/}}
`),

	"gen/g28_links_tables.txt": gsrc(`
# Library Loans

## Requirements

| ID | Requirement | Parent |
|----|-------------|--------|
| {{i of=m1}}FR-1{{/}} | {{r ref=m1 kind=functional}}The system shall let a member borrow up to five books.{{/}} |   |
| {{i of=m2}}FR-2{{/}} | {{r ref=m2 kind=functional}}The system shall block a member with unpaid fines.{{/}} | {{l src=m1 dst=m2 rel=parent_of}}FR-1{{/}} |
| {{i of=m3}}FR-3{{/}} | {{r ref=m3 kind=functional}}The system shall email a reminder two days before a due date.{{/}} |  |

## Coverage

| Test case | Requirement |
|-----------|-------------|
| TC-7 | {{l src=m1 dst=?TC-7 rel=verified_by}}FR-1{{/}}, {{l src=m2 dst=?TC-7 rel=verified_by}}FR-2{{/}} |
| TC-8 | {{l src=m3 dst=?TC-8 rel=verified_by}}FR-3{{/}} |

## Cross map

| Requirement | Satisfies | Related to |
|-------------|-----------|------------|
| FR-1 | {{l src=m1 dst=?BR-2 rel=implements}}BR-2{{/}} | - |
| FR-2 | " | {{l src=m2 dst=m3 rel=references}}FR-3{{/}} |
`),
}

// addGen adds documents of one theme to the generalisation corpus.
func addGen(sources map[string]string, covers map[string][]string) {
	for n, v := range sources {
		genSources[n] = v
	}
	for n, v := range covers {
		genCovers[n] = v
		badCovers[n] = v
	}
}
