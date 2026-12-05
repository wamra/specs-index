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
}
