package corpus

// Requirement forms of the generalisation corpus: obligations written as "is to
// be done", If/then sentences without a modal, further user story wordings,
// permissions stated as a may and may not pair, and requirements buried in long
// prose. The labels were made by reading the text.

func init() { addGen(genFormSources, genFormCovers) }

var genFormCovers = map[string][]string{
	"gen/g37_obligation_forms.txt": {"is to be and are to be followed by a participle as obligations, beside aims, scheduling and RFC 2119 boilerplate", "If/then sentences without a modal about a system, beside ones about people", "user stories with I'd like, without a comma, and as In order to, the X needs", "may view but may not edit pairs"},
	"gen/g38_buried_in_prose.txt":  {"requirements inside long paragraphs: after a one-letter or unit abbreviation, before a lower-case product name, with weak modals whose subject only contains a word about people or plans, and with again, as soon as or takes longer in a subordinate clause"},
}

var genFormSources = map[string]string{
	"gen/g37_obligation_forms.txt": gsrc(`
# Harbour Fuel Depot

## Storage

{{r ref=a1 kind=functional}}Every delivery is to be recorded against the tank that received it.{{/}}

{{r ref=a2 kind=functional}}Dip readings are to be taken before the first sale of the day.{{/}}

{{r ref=a3 kind=constraint}}The bund drain is not to be left open overnight.{{/}}

{{r ref=a4 kind=functional}}Spill kits are to be automatically listed for restocking after each use.{{/}}

{{i of=a5}}HF-1{{/}}: {{r ref=a5 kind=functional}}The transfer log is to be kept for seven years.{{/}}

The aim is to be the cleanest depot on the estuary. A formal opening is to be expected at some point. The colour of the new fence is to be decided.

The key words in this note are to be interpreted as described in RFC 2119.

## Alarms

{{r ref=b1 kind=functional}}If a tank level passes the high mark, then the pump controller closes the inlet valve.{{/}}

{{r ref=b2 kind=functional}}If the vapour sensor loses power, then the panel shows a fault banner.{{/}}

{{r ref=b3 kind=functional}}If a card is reported stolen, the dispenser is to be locked for that card.{{/}}

If you are new to the depot, then welcome aboard. If the weather holds, then we paint the jetty ourselves. If so, then the matter rests.

## Stories

{{r ref=c1 kind=story}}As a skipper, I'd like a receipt on my phone so that I can claim the duty back.{{/}}

{{r ref=c2 kind=story}}As a night attendant I want the forecourt lights to follow the tide table.{{/}}

{{r ref=c3 kind=story}}As the depot clerk, I’d like to export a month of sales as one file.{{/}}

{{r ref=c4 kind=story}}In order to plan the next tanker call, the supply planner needs a seven day demand estimate.{{/}}

In order to follow this history, the reader needs a little background. In order to finish before dark, we need more hands.

## Access

{{r ref=d1 kind=constraint flags=compound}}Berth holders may view their own invoices but may not edit them.{{/}}

{{r ref=d2 kind=constraint flags=compound}}Auditors may read the meter history but may not export card numbers.{{/}}

{{r ref=d3 kind=constraint flags=compound}}Relief managers may open a shift{{/}}, {{r ref=d6 kind=constraint flags=compound}}but may not close the accounting period.{{/}}

{{r ref=d4 kind=constraint flags=compound}}Contractors may view site drawings{{/}} and {{r ref=d5 kind=constraint flags=compound}}may not download them.{{/}}
`),

	"gen/g38_buried_in_prose.txt": gsrc(`
# Allotment Water Metering

## How the site works

The site has forty plots fed from two mains, and most of them were fitted with meters years ago by a firm that has since closed. The older meters sit in zone B. {{r ref=p1 kind=functional}}The collector shall read every meter in the zone once an hour.{{/}} Readings travel by radio to a box in the tool shed, which has a screen nobody looks at. A reading takes about 5 sec. {{r ref=p2 kind=functional}}The collector must discard a reading that arrives with a bad checksum.{{/}} The shed also holds the strimmers.

Billing has always been a sore point among tenants, especially after the dry summer. {{r ref=p3 kind=functional}}The project register should list every meter with its plot number and the date it was fitted.{{/}} Some of those dates are guesses. {{r ref=p4 kind=functional}}The tenant portal will show each plot its use for the current quarter.{{/}} Tenants asked for graphs, which pleased the treasurer.

Radio cover behind the polytunnels is poor, and a farmer next door runs equipment on a nearby band. {{r ref=p5 kind=functional}}The collector should try a silent meter again after ten minutes.{{/}} {{r ref=p6 kind=functional}}The portal should send the treasurer a notice as soon as a leak is suspected.{{/}} {{r ref=p7 kind=functional}}The box should flag a meter when a reading takes longer than 30 seconds to arrive.{{/}} Replacing the radios outright costs more than the site earns in a year.

Frost damaged three meters last January. {{r ref=p8 kind=functional}}Each meter record shall note frost damage against the plot.{{/}} eBilling came up at the annual meeting and was dropped. {{r ref=p9 kind=functional}}The collector shall store ninety days of readings.{{/}} iPads are not used on site.
`),
}
