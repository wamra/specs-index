package corpus

// genEdits are the edit scenarios of the generalisation corpus; see
// baddocs_edits.go for the conventions.
var genEdits = map[string][]edit{
	"gen/g01_heading_and_body_ids.txt": {
		{"typo", "typo", replaceOnce("within two seconds of a lookup", "within 2 seconds of a lookup")},
		{"reorder", "reorder", swapContaining("\n## ", "ref=a2 ", "ref=a3 ")},
		{"insert", "insert", replaceOnce("## {{i of=a5}}",
			"## {{i of=a6}}PAT-18{{/}} Consent\n\n{{r ref=a6 kind=functional}}The registry shall store the consent flag of every patient.{{/}}\n\n## {{i of=a5}}")},
		{"change-id", "change-id", replaceOnce("## {{i of=a5}}PAT-17{{/}} Retention", "## {{i of=a5}}PAT-27{{/}} Retention")},
	},
	"gen/g04_game_narrative.txt": {
		{"typo", "typo", replaceOnce("verify every downloaded patch against its checksum", "verify each downloaded patch against its checksum")},
		{"reorder", "reorder", swapContaining("\n\n", "ref=n1 ", "ref=n3 ")},
		{"insert", "insert", replaceOnce("{{r ref=n3 ",
			"{{r ref=n4 kind=functional}}The launcher shall show the size of the update before it installs it.{{/}}\n\n{{r ref=n3 ")},
	},
	"gen/g11_table_id_columns.txt": {
		{"typo", "typo", replaceOnce("print a receipt for every sale", "print a receipt after every sale")},
		{"reorder", "reorder", swapContaining("\n", "of=k1}}", "of=k3}}")},
		{"insert", "insert", replaceOnce("| 2 | {{r ref=k2 ",
			"| 9 | {{r ref=k9 kind=functional}}The kiosk shall sell a day pass.{{/}} | Low | {{i of=k9}}KS-09{{/}} |\n| 2 | {{r ref=k2 ")},
	},
	"gen/g13_section_number_ids.txt": {
		{"reorder", "reorder", swapContaining("\n\n", "of=h1}}", "of=h2}}")},
	},
	"gen/g16_nested_lists_tabs.txt": {
		{"typo", "typo", replaceOnce("record the time a patient is admitted", "record the time when a patient is admitted")},
		{"insert", "insert", replaceOnce("2. Transfers",
			"   - {{r ref=g9 kind=functional}}The system shall print a wristband for every admitted patient.{{/}}\n2. Transfers")},
	},
	"gen/g19_lower_case_stories.txt": {
		{"typo", "typo", replaceOnce("reserve a space for tomorrow", "reserve a space for the next day")},
		{"insert", "insert", replaceOnce("{{r ref=t3 ",
			"{{r ref=t4 kind=story}}As a driver I want to cancel a reservation so that I am not charged for an unused space.{{/}}\n\n{{r ref=t3 ")},
	},
	"gen/g21_duplicate_id_lines.txt": {
		{"typo", "typo", replaceOnce("once a day", "once per day")},
	},
	"gen/g24_sensor_node_no_ids.txt": {
		{"typo", "typo", replaceOnce("every ten minutes", "every 10 minutes")},
		{"reorder", "reorder", swapContaining("\n\n", "ref=z1 ", "ref=z3 ")},
		{"insert", "insert", replaceOnce("{{r ref=z3 ",
			"{{r ref=z4 kind=functional}}The node shall store the last 100 readings while the gateway is away.{{/}}\n\n{{r ref=z3 ")},
		{"move", "move", chain(
			replaceOnce("{{r ref=z3 kind=functional}}The node must enter deep sleep between measurements.{{/}}\n\n", ""),
			replaceOnce("Maintenance: the field", "## Power\n\n{{r ref=z3 kind=functional}}The node must enter deep sleep between measurements.{{/}}\n\nMaintenance: the field"))},
		{"rename", "rename", identity},
		{"restore", "restore", replaceOnce("{{r ref=z2 kind=functional}}The node shall transmit the last reading when asked by the gateway.{{/}}\n\n", "")},
		{"split", "split", replaceOnce("{{r ref=z2 kind=functional}}The node shall transmit the last reading when asked by the gateway.{{/}}",
			"{{r ref=z9 kind=functional}}The node shall transmit the last reading.{{/}} {{r ref=z2 kind=functional}}The node shall only transmit when asked by the gateway.{{/}}")},
		{"merge", "merge", chain(
			replaceOnce("{{r ref=z1 kind=functional}}The node shall measure soil moisture every ten minutes.{{/}}\n\n", ""),
			replaceOnce("{{r ref=z2 kind=functional}}The node shall transmit the last reading when asked by the gateway.{{/}}",
				"{{r ref=z2 kind=functional}}The node shall measure soil moisture every ten minutes and transmit the last reading when asked by the gateway.{{/}}"))},
		{"add-id", "add-id", replaceOnce("{{r ref=z1 kind=functional}}The node shall measure", "{{i of=z1}}SN-1{{/}}: {{r ref=z1 kind=functional}}The node shall measure")},
	},
	"gen/g31_adjacent_id_lines.txt": {
		{"typo", "typo", replaceOnce("count the foot passengers on board", "count the foot passengers aboard")},
		{"reorder", "reorder", swapContaining("\n", "ref=a1 ", "ref=a3 ")},
		{"insert", "insert", replaceOnce("{{i of=e3}}wx-3{{/}}",
			"{{i of=e4}}wx-4{{/}}: {{r ref=e4 kind=functional}}the console shall show the tide height{{/}}\n{{i of=e3}}wx-3{{/}}")},
	},
	"gen/g32_adjacent_plain_lines.txt": {
		{"typo", "typo", replaceOnce("close the valve after the set volume", "close the valve after the preset volume")},
		{"reorder", "reorder", swapContaining("\n", "ref=a1 ", "ref=a2 ")},
		{"insert", "insert", replaceOnce("{{r ref=a3 ",
			"{{r ref=a9 kind=functional}}The controller shall skip a block that had rain today{{/}}\n{{r ref=a3 ")},
	},
	"gen/g33_adjacent_schemes.txt": {
		{"typo", "typo", replaceOnce("accept a cash deposit", "accept a deposit in cash")},
		{"reorder", "reorder", swapContaining("\n", "ref=d1 ", "ref=d2 ")},
		{"insert", "insert", replaceOnce("{{i of=c2}}5.2{{/}}",
			"{{i of=c3}}5.3{{/}} {{r ref=c3 kind=functional}}The rack shall count the handsets it holds.{{/}}\n{{i of=c2}}5.2{{/}}")},
	},
	"gen/g34_similar_without_ids.txt": {
		{"typo", "typo", replaceOnce("Alarms must persist.", "Alarms must presist.")},
		{"typo-short", "typo", replaceOnce("It must beep.", "It must bleep.")},
		{"typo-boilerplate", "typo", replaceOnce("ref=b2 kind=functional}}The sensor shall report the humidity.", "ref=b2 kind=functional}}The sensor shall report teh humidity.")},
		{"reorder", "reorder", swapContaining("\n", "ref=a1 ", "ref=a3 ")},
		{"reorder-sections", "reorder", swapContaining("\n## ", "ref=a1 ", "ref=b1 ")},
		{"reorder-duplicates", "reorder", swapContaining("\n", "ref=d1 ", "ref=d2 ")},
		{"insert", "insert", replaceOnce("{{r ref=a2 ",
			"{{r ref=a9 kind=functional}}The sensor shall report the pressure.{{/}}\n{{r ref=a2 ")},
		{"insert-boilerplate", "insert", replaceOnce("{{r ref=b2 kind=functional}}The sensor shall report the humidity.{{/}}",
			"{{r ref=b2 kind=functional}}The sensor shall report the humidity.{{/}}\n{{r ref=b9 kind=functional}}The sensor shall report the door state.{{/}}")},
		{"restore", "restore", replaceOnce("{{r ref=a2 kind=functional}}The sensor shall report the humidity.{{/}}\n", "")},
		{"rename", "rename", identity},
		{"move", "move", chain(
			replaceOnce("{{r ref=c2 kind=functional}}Alarms must repeat.{{/}}\n", ""),
			replaceOnce("## Staff\n\n", "## Staff\n\n{{r ref=c2 kind=functional}}Alarms must repeat.{{/}}\n"))},
		{"renamed-heading-typo", "typo", chain(replaceOnce("## Alarms", "## Alerts"), replaceOnce("Alarms must repeat.", "Alarms must repaet."))},
	},
	"gen/g35_short_lines_no_stops.txt": {
		{"typo", "typo", replaceOnce("show the steam level", "show the stem level")},
		{"reorder", "reorder", swapContaining("\n", "ref=a1 ", "ref=a3 ")},
		{"insert", "insert", replaceOnce("{{r ref=a2 ",
			"{{r ref=a9 kind=functional}}The panel shall show the door seal state{{/}}\n{{r ref=a2 ")},
		{"restore", "restore", replaceOnce("{{r ref=a2 kind=functional}}The panel shall show the steam level{{/}}\n", "")},
		{"add-id", "add-id", replaceOnce("{{r ref=a1 ", "{{i of=a1}}PN-1{{/}}: {{r ref=a1 ")},
	},
	"gen/g36_lines_that_lose_neighbours.txt": {
		{"delete-after-intro", "restore", replaceOnce("{{i of=a2}}SL-2{{/}}: {{r ref=a2 kind=functional}}The sluice shall close at high water.{{/}}\n", "")},
		{"delete-dot", "restore", replaceOnce("{{i of=b2}}WH-2{{/}}. {{r ref=b2 kind=functional}}The wheel shall report its speed{{/}}\n", "")},
		{"delete-after-preposition", "restore", replaceOnce("{{i of=c3}}HP-3{{/}}: {{r ref=c3 kind=functional}}The panel shall show the weight of flour{{/}}\n", "")},
		{"typo", "typo", replaceOnce("count its turns", "count its revolutions")},
	},
}
