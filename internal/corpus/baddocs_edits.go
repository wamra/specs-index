package corpus

// badEdits are the edit scenarios, applied to the annotated source of a
// document. Refs persist across an edit: a ref in both versions must keep its
// identity, a ref only the edited version has must get a new one.
func init() {
	editRenames["baddocs/01_no_ids_prose.md|rename"] = "baddocs/01_notification_notes.md"
	editRenames["gen/g24_sensor_node_no_ids.txt|rename"] = "gen/g24_soil_node_renamed.txt"
	editRenames["gen/g34_similar_without_ids.txt|rename"] = "gen/g34_cold_store_renamed.txt"
}

var badEdits = map[string][]edit{
	"baddocs/01_no_ids_prose.md": {
		{"typo", "typo", replaceOnce("within five minutes of the carrier scan", "within 5 minutes of the carrier scan")},
		{"reorder", "reorder", swapContaining("\n\n", "ref=n1 ", "ref=n4 ")},
		{"insert", "insert", replaceOnce("{{r ref=n4 kind=constraint}}",
			"{{r ref=n5 kind=functional}}The service shall resend a failed notification up to three times.{{/}} It was missed in the first draft.\n\n{{r ref=n4 kind=constraint}}")},
		{"move", "move", chain(
			replaceOnce("{{r ref=n4 kind=constraint}}Messages may not contain the full card number or the security code.{{/}} This is a legal point from the compliance review.\n\n", ""),
			replaceOnce("## Glossary", "## Constraints\n\n{{r ref=n4 kind=constraint}}Messages may not contain the full card number or the security code.{{/}} This is a legal point from the compliance review.\n\n## Glossary"))},
		{"rename", "rename", identity},
		{"restore", "restore", replaceOnce("During the workshop the support team asked for more. {{r ref=n2 kind=functional}}The service must let a customer switch off marketing messages without switching off order messages.{{/}} Nobody objected to this one.\n\n", "")},
		{"split", "split", replaceOnce("{{r ref=n2 kind=functional}}The service must let a customer switch off marketing messages without switching off order messages.{{/}}",
			"{{r ref=n2 kind=functional}}The service must let a customer switch off marketing messages.{{/}} {{r ref=n9 kind=functional}}The service must keep sending order messages while marketing is off.{{/}}")},
		{"merge", "merge", chain(
			replaceOnce("{{r ref=n3 kind=nonfunctional}}Notification delivery should survive the loss of one data centre\nwith no message lost.{{/}}",
				"{{r ref=n3 kind=nonfunctional}}Notification delivery shall survive the loss of one data centre with no message lost and no card number or security code in any message.{{/}}"),
			replaceOnce("{{r ref=n4 kind=constraint}}Messages may not contain the full card number or the security code.{{/}} This is a legal point from the compliance review.\n\n", ""))},
		{"add-id", "add-id", replaceOnce("{{r ref=n1 kind=functional}}The system shall send", "{{i of=n1}}NTF-1{{/}}: {{r ref=n1 kind=functional}}The system shall send")},
	},
	"baddocs/04_table_id_not_first.md": {
		{"typo", "typo", replaceOnce("export any report as CSV", "export every report as CSV")},
		{"reorder", "reorder", swapContaining("\n", "of=t1}}", "of=t2}}")},
		{"insert", "insert", replaceOnce("| {{r ref=t3 ",
			"| {{r ref=t6 kind=functional}}The module shall let a user share a report by link.{{/}} | Low | {{i of=t6}}RPT-04{{/}} | Draft |\n| {{r ref=t3 ")},
	},
	"baddocs/06_duplicate_reused_ids.md": {
		{"typo", "typo", replaceOnce("when a reorder alert is raised", "whenever a reorder alert is raised")},
		{"reorder", "reorder", swapContaining("\n### ", "of=d2}}", "of=d3}}")},
		{"insert", "insert", replaceOnce("### {{i of=d3}}",
			"### {{i of=d5}}INV-005{{/}} Stock count\n\n{{r ref=d5 kind=functional}}The system shall record the result of every physical stock count.{{/}}\n\n### {{i of=d3}}")},
	},
	"baddocs/07_lists_numbered_bulleted.md": {
		{"typo", "typo", replaceOnce("show the order list when it opens", "show the order list when it starts")},
		{"reorder", "reorder", swapContaining("\n", "of=l1}}", "of=l5}}")},
		{"insert", "insert", replaceOnce("- {{i of=l7}}",
			"- {{i of=l10}}MA-12{{/}}: {{r ref=l10 kind=functional}}The app shall let the user choose the currency.{{/}}\n- {{i of=l7}}")},
	},
	"baddocs/11_ears_sentences.md": {
		{"typo", "typo", replaceOnce("keep every door locked", "keep all doors locked")},
		{"reorder", "reorder", swapContaining("\n", "While the vehicle is moving", "Where the vehicle has a sunroof")},
		{"insert", "insert", replaceOnce("4. {{r ref=e4 ",
			"3. {{r ref=e7 kind=functional}}When the driver presses the lock button, the door controller shall lock the driver door.{{/}}\n4. {{r ref=e4 ")},
	},
	"baddocs/13_crossrefs_dangling.md": {
		{"typo", "typo", replaceOnce("refund a cancelled order to", "refund a cancelled order in full to")},
		{"reorder", "reorder", swapContaining("\n### ", "of=o2}}", "of=o4}}")},
		{"insert", "insert", replaceOnce("### {{i of=o3}}",
			"### {{i of=o7}}OM-7{{/}} Hold order\n\n{{r ref=o7 kind=functional}}The system shall let a clerk put an order on hold.{{/}}\n\n### {{i of=o3}}")},
	},
	"baddocs/16_well_formed.md": {
		{"typo", "typo", replaceOnce("follow a parcel from pickup", "follow a parcel from the pickup")},
		{"reorder", "reorder", swapContaining("\n## ", "of=b2}}", "of=b4}}")},
		{"insert", "insert", replaceOnce("## {{i of=b3}}",
			"## {{i of=b5}}BRD-105{{/}} Parcel locker\nStatus: draft    Priority: P2\n\n{{r ref=b5 kind=business}}The service shall support delivery to a parcel locker.{{/}}\n\n## {{i of=b3}}")},
		{"change-id", "change-id", replaceOnce("## {{i of=b2}}BRD-102{{/}} Delivery estimate", "## {{i of=b2}}BRD-112{{/}} Delivery estimate")},
	},
}
