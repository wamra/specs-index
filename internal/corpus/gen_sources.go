package corpus

import "strings"

// The generalisation corpus: a second set of synthetic requirement documents,
// written after the rule detector was tuned on the first (baddocs_sources.go),
// in other domains and other wording, to check that the detection rules
// generalise. The markers are those of baddocs.go and the labels were made by
// reading the text, never by running a parser. The documents are exported by
// TestGenDirIsCurrent to testdata/gen, with a .txt extension because Markdown
// fixtures are never tracked; "reqeval -corpus internal/corpus/testdata/gen"
// scores them.
//
// Conventions of the labels: a requirement's span is its statement (the body
// sentence of an ID heading, the cell of a table row, the sentence after an ID
// label); a requirement with lettered sub-items (a), (b) spans the lead-in and
// its items; Given/When/Then over several lines is one requirement; an
// author ID is the token as written (a word and number label such as
// "Story 7" is the whole label).

// genText replaces the invisible characters the sources spell out.
var genText = strings.NewReplacer("<NBSP>", " ", "<TAB>", "\t", "<SP>", " ")

func gsrc(s string) string { return genText.Replace(strings.TrimPrefix(s, "\n")) }

var genCRLF = map[string]bool{"gen/g17_nbsp_quotes_accents.txt": true}
var genBOM = map[string]bool{"gen/g17_nbsp_quotes_accents.txt": true, "gen/g18_wrapped_items.txt": true, "gen/g07_year_style_ids.txt": true}

// genFlagsScored lists, per document, the quality flags beyond the ones every
// document is scored on that its labels cover completely.
var genFlagsScored = map[string][]string{
	"gen/g29_greenhouse_flags.txt": {"missing_modal", "no_verification"},
	"gen/g30_library_flags.txt":    {"missing_modal"},
}

var genCovers = map[string][]string{
	"gen/g29_greenhouse_flags.txt":        {"quality flags: vague wording, escape clauses, TBD and TBR, compound statements, missing modal and missing verification"},
	"gen/g30_library_flags.txt":           {"quality flags: escape clauses, vague wording, dangling reference, a retired ID used again, a duplicated ID"},
	"gen/g25_actors_and_plans.txt":        {"weak modals with a locker, courier or role subject as requirements", "council, operator, named-person and schedule sentences as negatives", "a strong capitalised modal inside a Plan section still counts"},
	"gen/g01_heading_and_body_ids.txt":    {"an ID in a heading repeated at the start of the body statement (one requirement)", "ID Title headings with the statement in the body", "a heading whose text is the statement"},
	"gen/g02_meeting_notes.txt":           {"will and may in minutes and attendee lists", "a past-perfect must have been", "declared IDs inside a Minutes section still count"},
	"gen/g03_project_plan.txt":            {"plan, schedule, background and history sections with weak modals", "should have been in history", "requirements without IDs in a scope section"},
	"gen/g04_game_narrative.txt":          {"weak modals in narrative text as negatives, weak modals with a system actor as requirements", "edits of a document without IDs"},
	"gen/g05_bold_and_colon_ids.txt":      {"IDs in bold, in italics and with a trailing colon inside the markup"},
	"gen/g06_lower_case_ids.txt":          {"lower-case IDs fr-1 and nfr-1"},
	"gen/g07_year_style_ids.txt":          {"REQ-2024-015 style IDs", "SHA-512, Q3-2025 decoys inside requirements", "a byte order mark"},
	"gen/g08_multi_segment_ids.txt":       {"SYS_REQ_17, NFR.SEC.3 and NFR.PERF.1 style IDs"},
	"gen/g09_prefix_tail_and_letters.txt": {"HLR-12.3 prefix, number and dotted tail", "single-letter prefixes F-7 and T12"},
	"gen/g10_word_number_labels.txt":      {"Story 7 and Requirement 12 labels"},
	"gen/g11_table_id_columns.txt":        {"IDs in the last and in a middle table column", "a running number in the first column", "edits that move and add table rows"},
	"gen/g12_ditto_cells.txt":             {"empty, ditto and same-as-above cells that must not inherit the ID above"},
	"gen/g13_section_number_ids.txt":      {"section numbers as IDs", "numbered headings without #", "bold lines used as headings"},
	"gen/g14_single_scheme_once.txt":      {"an ID scheme that appears only once, in a defining position with a statement", "a ticket number mentioned in prose"},
	"gen/g15_lettered_subitems.txt":       {"lettered sub-items under an unnumbered intro (each its own requirement)", "lettered sub-items under a requirement with an ID (part of it)"},
	"gen/g16_nested_lists_tabs.txt":       {"nested lists, tab indentation and trailing spaces", "edits inside a nested list"},
	"gen/g17_nbsp_quotes_accents.txt":     {"non-breaking spaces, smart quotes, accents and the euro sign", "CRLF line breaks and a byte order mark"},
	"gen/g18_wrapped_items.txt":           {"list items wrapped over two lines", "a list item that is not a requirement", "a byte order mark"},
	"gen/g19_lower_case_stories.txt":      {"lower-case user stories and in order to", "edits of stories"},
	"gen/g20_given_when_then_if_then.txt": {"Given, When, Then over three lines", "Given, when, then in one sentence", "If then in a list item"},
	"gen/g21_duplicate_id_lines.txt":      {"the same ID on two ID: text lines", "an ID reused for another statement"},
	"gen/g22_decoys.txt":                  {"TLS-1.3, HTTP-2, SHA-512, Windows-11, A4, B2B, v2.1.0, Q3-2025 and PN-4471-C inside requirements", "ISO-27001 at the start of a heading"},
	"gen/g23_loan_weak_modals.txt":        {"should and may with a system or role actor as requirements", "must have been and should have been as negatives", "will in an Actions list"},
	"gen/g24_sensor_node_no_ids.txt":      {"requirements without any ID", "a sentence with will about people", "edits of a document without IDs"},
}

var genSources = map[string]string{
	"gen/g01_heading_and_body_ids.txt": gsrc(`
# Patient Registry

## {{i of=a1}}PAT-12{{/}} Patient lookup

{{i of=a1}}PAT-12{{/}}: {{r ref=a1 kind=functional}}The registry shall return a patient record within two seconds of a lookup by national number.{{/}}

## {{i of=a2}}PAT-13{{/}} Duplicate detection

**{{i of=a2}}PAT-13{{/}}** {{r ref=a2 kind=functional}}The registry must flag a new patient whose name and birth date match an existing record.{{/}}

## {{i of=a3}}PAT-14{{/}} Merge records

{{r ref=a3 kind=functional}}A clinician with the merge role shall be able to combine two patient records into one.{{/}}

## {{i of=a4}}PAT-16{{/}} {{r ref=a4 kind=functional}}The registry shall log every lookup with the user and the time.{{/}}

## {{i of=a5}}PAT-17{{/}} Retention

{{r ref=a5 kind=functional}}Inactive records shall be archived after ten years.{{/}}
`),

	"gen/g02_meeting_notes.txt": gsrc(`
# Steering Committee: Minutes of 14 March

## Attendees

The sponsor will attend by video. The project manager may join late.

## Minutes

The team will review the vendor contract next week. The sponsor may stop the project if the budget is exceeded. The legacy gateway must have been installed in 2009, because the logs start then. This module will not be migrated again.

{{i of=m1}}SC-2{{/}}: {{r ref=m1 kind=functional}}The export shall include the approval date of every document.{{/}}

## Actions

- Dana will send the revised plan to the board.
- The vendor may be asked to reduce the price.

## Requirements raised

{{i of=m2}}SC-1{{/}}: {{r ref=m2 kind=functional}}The portal shall log every board member login.{{/}}
`),

	"gen/g03_project_plan.txt": gsrc(`
# Billing Migration Project Plan

## Background

The old billing system will be switched off after the migration. It must have been replaced years ago, but nobody owned the budget.

## Plan

Phase 1 will start in April. The data team will clean the customer table. Testing may take longer than planned.

## Schedule

| Phase | Start | Owner |
|-------|-------|-------|
| Clean-up | April | Data team |
| Cut-over | October | Operations |

## History

The first plan should have been approved in 2021. The vendor must have been told about the delay.

## What the new billing system must do

{{r ref=p1 kind=functional}}The new billing system shall invoice every customer in the customer's own currency.{{/}}

{{r ref=p2 kind=nonfunctional}}The billing system must keep every invoice for ten years.{{/}}
`),

	"gen/g04_game_narrative.txt": gsrc(`
# Studio Handbook: how the launcher grew

## How we got here

We shipped the first title in 2012. The launcher must have been rewritten twice by 2014. Players will notice the new patcher only when it fails. The studio may drop the console port next year. This will not be migrated again.

## Launcher behaviour

{{r ref=n1 kind=functional}}The launcher shall verify every downloaded patch against its checksum.{{/}}

{{r ref=n2 kind=functional}}The launcher should show the download size before it starts.{{/}}

{{r ref=n3 kind=functional}}The patcher will resume an interrupted download from the last complete block.{{/}}
`),

	"gen/g05_bold_and_colon_ids.txt": gsrc(`
# Infusion Pump Controller

## Safety

**{{i of=b1}}FR-21{{/}}:** {{r ref=b1 kind=functional}}The pump shall stop the infusion when an occlusion is detected.{{/}}

**{{i of=b2}}FR-22{{/}}:** {{r ref=b2 kind=functional}}The pump shall sound an alarm within three seconds of stopping.{{/}}

**{{i of=b3}}FR-23{{/}}** - {{r ref=b3 kind=functional}}The pump must not restart without a nurse confirmation.{{/}}

## Display

*{{i of=b4}}FR-24{{/}}:* {{r ref=b4 kind=functional}}The display shall show the remaining volume in millilitres.{{/}}

__{{i of=b5}}NFR-5{{/}}:__ {{r ref=b5 kind=nonfunctional}}The display shall remain readable in direct sunlight.{{/}}
`),

	"gen/g06_lower_case_ids.txt": gsrc(`
# Vending Firmware

## Requirements

- {{i of=c1}}fr-1{{/}}: {{r ref=c1 kind=functional}}The firmware shall reject a coin that is not on the accepted list.{{/}}
- {{i of=c2}}fr-2{{/}}: {{r ref=c2 kind=functional}}The firmware shall dispense the product only after payment is complete.{{/}}
- {{i of=c3}}fr-3{{/}}: {{r ref=c3 kind=functional}}The firmware shall refund the coins when a selection is cancelled.{{/}}
- {{i of=c4}}nfr-1{{/}}: {{r ref=c4 kind=nonfunctional}}A purchase shall complete within five seconds.{{/}}
`),

	"gen/g07_year_style_ids.txt": gsrc(`
# Procurement Portal Requirements 2024

{{i of=d1}}REQ-2024-015{{/}} {{r ref=d1 kind=functional}}The portal shall list every open tender on its start page.{{/}}

{{i of=d2}}REQ-2024-016{{/}} {{r ref=d2 kind=functional}}A supplier must be able to download the tender pack as one archive with a {{x}}SHA-512{{/}} checksum.{{/}}

{{i of=d3}}REQ-2025-001{{/}}: {{r ref=d3 kind=functional}}The portal shall publish the award decision before the end of {{x}}Q3-2025{{/}}.{{/}}
`),

	"gen/g08_multi_segment_ids.txt": gsrc(`
# Avionics Interface Document

## System level

- {{i of=e1}}SYS_REQ_17{{/}} {{r ref=e1 kind=functional}}The unit shall report its status on bus A every 100 ms.{{/}}
- {{i of=e2}}SYS_REQ_18{{/}} {{r ref=e2 kind=functional}}The unit shall switch to bus B when bus A is silent for one second.{{/}}

## Security and performance

{{i of=e3}}NFR.SEC.3{{/}}: {{r ref=e3 kind=nonfunctional}}Every message shall carry a signature.{{/}}

{{i of=e4}}NFR.SEC.4{{/}}: {{r ref=e4 kind=nonfunctional}}The unit shall reject an unsigned message.{{/}}

{{i of=e5}}NFR.PERF.1{{/}}: {{r ref=e5 kind=nonfunctional}}Signature checking shall add no more than 2 ms to a message.{{/}}
`),

	"gen/g09_prefix_tail_and_letters.txt": gsrc(`
# Radar Tracking Software

## High level

{{i of=f1}}HLR-12.3{{/}} {{r ref=f1 kind=functional}}The tracker shall keep a track for every echo that persists for three sweeps.{{/}}

{{i of=f2}}HLR-12.4{{/}} {{r ref=f2 kind=functional}}The tracker shall drop a track after ten sweeps without an echo.{{/}}

{{i of=f3}}HLR-13.1{{/}} {{r ref=f3 kind=functional}}The tracker shall report the speed of every track.{{/}}

## Low level

- {{i of=f4}}F-7{{/}} {{r ref=f4 kind=functional}}The filter shall run once per sweep.{{/}}
- {{i of=f5}}F-8{{/}} {{r ref=f5 kind=functional}}The filter shall reset when the antenna stops.{{/}}

{{i of=f6}}T12{{/}}: {{r ref=f6 kind=functional}}The timer shall be accurate to one millisecond.{{/}}

{{i of=f7}}T13{{/}}: {{r ref=f7 kind=functional}}The timer shall restart after a power loss.{{/}}
`),

	"gen/g10_word_number_labels.txt": gsrc(`
# Library App Backlog

{{i of=w1}}Story 7{{/}}: {{r ref=w1 kind=story}}As a member, I want to renew a loan from my phone, so that I do not have to visit the desk.{{/}}

{{i of=w2}}Story 8{{/}}: {{r ref=w2 kind=story}}As a librarian, I want to see overdue loans on one screen, so that I can write to the members.{{/}}

{{i of=w3}}Requirement 12{{/}}: {{r ref=w3 kind=functional}}The app shall send a reminder two days before a loan is due.{{/}}

{{i of=w4}}Requirement 13{{/}}: {{r ref=w4 kind=functional}}The app shall let a member hold a book that is on loan.{{/}}
`),

	"gen/g11_table_id_columns.txt": gsrc(`
# Ticket Kiosk Specification

## Functions

| # | Requirement | Priority | Ref |
|---|-------------|----------|-----|
| 1 | {{r ref=k1 kind=functional}}The kiosk shall print a receipt for every sale.{{/}} | High | {{i of=k1}}KS-01{{/}} |
| 2 | {{r ref=k2 kind=functional}}The kiosk shall refund a cancelled ticket to the card.{{/}} | High | {{i of=k2}}KS-02{{/}} |
| 3 | {{r ref=k3 kind=functional}}The kiosk should keep working offline for ten minutes.{{/}} | Low | {{i of=k3}}KS-03{{/}} |

## Constraints

| Priority | Ref | Constraint |
|----------|-----|------------|
| High | {{i of=k4}}KC-1{{/}} | {{r ref=k4 kind=constraint}}The kiosk must run on a 12 V supply.{{/}} |
| Low | {{i of=k5}}KC-2{{/}} | {{r ref=k5 kind=constraint}}The enclosure shall resist rain.{{/}} |
`),

	"gen/g12_ditto_cells.txt": gsrc(`
# Gate Scanner

| Ref | Statement |
|-----|-----------|
| {{i of=q1}}TK-1{{/}} | {{r ref=q1 kind=functional}}The scanner shall read a QR code.{{/}} |
| " | {{r ref=q2 kind=functional}}The scanner shall read a barcode.{{/}} |
|  | {{r ref=q3 kind=functional}}The scanner shall read an NFC tag.{{/}} |
| same as above | {{r ref=q4 kind=functional}}The scanner shall read a magnetic stripe.{{/}} |
| {{i of=q5}}TK-2{{/}} | {{r ref=q5 kind=functional}}The scanner shall open the gate within one second of a valid read.{{/}} |
| {{i of=q6}}TK-3{{/}} | {{r ref=q6 kind=functional}}The scanner shall keep the gate closed after an invalid read.{{/}} |
`),

	"gen/g13_section_number_ids.txt": gsrc(`
# Tram Door Specification

3 Safety

{{i of=h1}}3.1{{/}} {{r ref=h1 kind=functional}}The doors shall not close on a passenger.{{/}}

{{i of=h2}}3.2{{/}} {{r ref=h2 kind=functional}}The doors shall reopen when an obstacle is detected.{{/}}

**4 Operation**

- {{i of=h3}}4.1.1{{/}} {{r ref=h3 kind=functional}}The driver shall be able to release all doors with one switch.{{/}}
- {{i of=h4}}4.1.2{{/}} {{r ref=h4 kind=functional}}The driver shall see which doors are open.{{/}}

**{{i of=h5}}4.3{{/}} Door fault**

{{r ref=h5 kind=functional}}The system shall report a door fault to the driver within one second.{{/}}
`),

	"gen/g14_single_scheme_once.txt": gsrc(`
# Vault API Notes

## Overview

The vault stores secrets for internal services. Operations track incidents as {{x}}JIRA-4471{{/}} and similar tickets.

## Rules

{{i of=s1}}SAF-7{{/}}: {{r ref=s1 kind=functional}}The vault shall refuse a request without a valid token.{{/}}

{{r ref=s2 kind=functional}}The vault shall rotate its keys every 90 days.{{/}}
`),

	"gen/g15_lettered_subitems.txt": gsrc(`
# Ticket Machine

## Payment

Payment rules for the ticket machine:
(a) {{r ref=l1 kind=functional}}The machine shall accept coins up to 2 euro.{{/}}
(b) {{r ref=l2 kind=functional}}The machine shall accept contactless cards.{{/}}
(c) {{r ref=l3 kind=constraint}}The machine shall not accept banknotes.{{/}}

## Reports

{{i of=l4}}TM-30{{/}}: {{r ref=l4 kind=functional}}The machine shall export a sales report in these formats:
(a) PDF;
(b) CSV.{{/}}

{{i of=l5}}TM-31{{/}}: {{r ref=l5 kind=functional}}The machine shall keep the sales of the last 90 days.{{/}}
`),

	"gen/g16_nested_lists_tabs.txt": gsrc(`
# Hospital Bed Management

1. Admissions
   - {{r ref=g1 kind=functional}}The system shall record the time a patient is admitted.{{/}}
   - {{r ref=g2 kind=functional}}The system shall assign a bed from the ward of the admitting doctor.{{/}}
     - {{r ref=g3 kind=functional}}The system must not assign an occupied bed.{{/}}
2. Transfers
<TAB>- {{r ref=g4 kind=functional}}The system shall ask for a reason when a patient is moved between wards.{{/}}<SP><SP>
<TAB>- {{r ref=g5 kind=functional}}The system shall notify the receiving ward.{{/}}
`),

	"gen/g17_nbsp_quotes_accents.txt": gsrc(`
# Café Ordering App

## Menu

{{i of=u1}}CAF-1{{/}}<NBSP>{{r ref=u1 kind=functional}}The app shall show every price in euros (€) with two decimals.{{/}}

{{i of=u2}}CAF-2{{/}}: {{r ref=u2 kind=functional}}The app shall display the “Annuler” button on every payment screen.{{/}}

{{i of=u3}}CAF-3{{/}}: {{r ref=u3 kind=functional}}The app shall let a customer choose “à emporter” or “sur place”.{{/}}

{{i of=u4}}CAF-4{{/}}: {{r ref=u4 kind=functional}}The app shall remember the customer’s last order.{{/}}

- {{r ref=u5 kind=functional}}The app must<NBSP>keep the basket for 30 minutes.{{/}}
`),

	"gen/g18_wrapped_items.txt": gsrc(`
# Warehouse Scanner

- {{r ref=w1 kind=functional}}The scanner shall read a pallet label even when the label is partly
  covered by shrink film, as long as the digits are readable.{{/}}
- {{r ref=w2 kind=functional}}The scanner must upload the scan to the server when the
  connection returns after a loss.{{/}}
- Packing notes: gloves are kept in the red box.
- {{r ref=w3 kind=functional}}The scanner should vibrate once for every successful scan, and twice for an unsuccessful one.{{/}}
`),

	"gen/g19_lower_case_stories.txt": gsrc(`
# Parking App Stories

## Reservation

{{r ref=t1 kind=story}}as a driver, i want to reserve a space for tomorrow in order to avoid circling the block.{{/}}

{{r ref=t2 kind=story}}As an attendant I want to see which spaces are reserved, in order to direct visitors correctly.{{/}}

{{r ref=t3 kind=story}}As a driver I want to extend my parking from the phone so that I do not need to return to the car.{{/}}
`),

	"gen/g20_given_when_then_if_then.txt": gsrc(`
# Smart Lock Acceptance

{{r ref=a1 kind=acceptance}}Given a locked door
When the owner presses the unlock button
Then the door opens within one second{{/}}

{{r ref=a2 kind=acceptance}}Given a parked car, when the owner taps the key, then the doors unlock.{{/}}

- {{r ref=a3 kind=functional}}If the card is declined, then the terminal shall show the decline reason.{{/}}
`),

	"gen/g21_duplicate_id_lines.txt": gsrc(`
# Smart Meter

{{i of=r1}}FR-1{{/}}: {{r ref=r1 kind=functional}}The meter shall record consumption every 15 minutes.{{/}}

{{i of=r2}}FR-2{{/}}: {{r ref=r2 kind=functional flags=duplicate_id}}The meter shall report consumption to the utility once a day.{{/}}

{{i of=r3}}FR-2{{/}}: {{r ref=r3 kind=functional flags=duplicate_id}}The meter shall log a tamper event with its time.{{/}}

{{i of=r4}}FR-3{{/}}: {{r ref=r4 kind=functional}}The meter shall keep its clock within one second a week.{{/}}
`),

	"gen/g22_decoys.txt": gsrc(`
# Gateway Security Notes

## {{x}}ISO-27001{{/}} controls

{{i of=x1}}GW-1{{/}}: {{r ref=x1 kind=functional}}The gateway shall negotiate {{x}}TLS-1.3{{/}} or newer on every connection.{{/}}

{{i of=x2}}GW-2{{/}}: {{r ref=x2 kind=functional}}The gateway shall serve the admin pages over {{x}}HTTP-2{{/}} only.{{/}}

{{i of=x3}}GW-3{{/}}: {{r ref=x3 kind=functional}}The gateway shall store each password as a {{x}}SHA-512{{/}} hash with a salt.{{/}}

{{r ref=x4 kind=constraint}}The admin console must run on {{x}}Windows-11{{/}} or a supported Linux release.{{/}}

{{r ref=x5 kind=functional}}Printed audit reports shall fit on {{x}}A4{{/}} paper and name the {{x}}B2B{{/}} partner.{{/}}

{{r ref=x6 kind=constraint}}The firmware release {{x}}v2.1.0{{/}} shall be rolled out before {{x}}Q3-2025{{/}}.{{/}}

{{r ref=x7 kind=constraint}}The enclosure shall use the bracket with part number {{x}}PN-4471-C{{/}}.{{/}}
`),

	"gen/g23_loan_weak_modals.txt": gsrc(`
# Loan Origination

## Background

The bank may change its scoring model next year. The old scorecard must have been approved by the regulator in 2016.

## Requirements

{{i of=y1}}LO-1{{/}}: {{r ref=y1 kind=functional}}The system shall calculate the monthly instalment from amount, rate and term.{{/}}

{{i of=y2}}LO-2{{/}}: {{r ref=y2 kind=functional}}The system should show the total interest over the loan term.{{/}}

{{r ref=y3 kind=functional}}An applicant may withdraw an application until the offer is signed.{{/}}

## Actions

- The credit team will review the thresholds in May.

## History

Version 1.2 was approved in March. The team should have added tests earlier.
`),

	"gen/g24_sensor_node_no_ids.txt": gsrc(`
# Soil Sensor Node

## Behaviour

{{r ref=z1 kind=functional}}The node shall measure soil moisture every ten minutes.{{/}}

{{r ref=z2 kind=functional}}The node shall transmit the last reading when asked by the gateway.{{/}}

{{r ref=z3 kind=functional}}The node must enter deep sleep between measurements.{{/}}

Maintenance: the field team will replace the batteries once a year.
`),
	"gen/g25_actors_and_plans.txt": gsrc(`
# Parcel Locker Rollout

## Locker behaviour

{{r ref=y1 kind=functional}}The locker should open the compartment within two seconds of a valid code.{{/}}

{{r ref=y2 kind=functional}}A courier may reserve up to three compartments for one delivery run.{{/}}

{{r ref=y3 kind=functional}}The locker will send the recipient a pickup code by text message.{{/}}

## Rollout notes

The council will vote on the second site in August. Installation may run longer than planned. The operator must have been told about the power outage at the first site.

Anna will visit the depot next week.

## Plan

{{r ref=y4 kind=nonfunctional}}The locker SHALL keep a tamper log for two years.{{/}}

The pilot should have started in May.
`),
	"gen/g29_greenhouse_flags.txt": gsrc(`
# Greenhouse Climate Controller

## Ventilation

{{i of=h1}}GH-1{{/}}: {{r ref=h1 flags=vague+no_verification}}The controller shall open the roof vents rapidly when the air is too warm.{{/}}

{{i of=h2}}GH-2{{/}}: {{r ref=h2 flags=escape_clause+no_verification}}The controller shall close the vents during rain, wherever feasible.{{/}}

{{i of=h3}}GH-3{{/}}: {{r ref=h3 flags=tbd+no_verification}}The fan speed limit in the north bay shall be TBD.{{/}}

{{i of=h4}}GH-4{{/}}: {{r ref=h4 flags=missing_modal+no_verification}}Humidity readings every ten minutes.{{/}}

{{i of=h5}}GH-5{{/}}: {{r ref=h5}}The controller shall record every vent movement.{{/}}
Verification: bench test

## Alarms

{{i of=h6}}GH-6{{/}}: {{r ref=h6 flags=compound+no_verification}}The panel shall sound a horn and the gateway shall text the grower.{{/}}

{{i of=h7}}GH-7{{/}}: {{r ref=h7 flags=vague+no_verification}}The pump should run for a reasonable period after the valve opens.{{/}}

## Open points

{{r ref=h8 flags=tbr}}The alarm log shall be kept for 90 days (to be reviewed).{{/}}

{{r ref=h9 flags=compound}}The system shall poll each sensor every minute{{/}} and {{r ref=h10 flags=compound}}shall discard readings older than an hour.{{/}}
`),
	"gen/g30_library_flags.txt": gsrc(`
# Library Lending

## Loans

### {{i of=b1}}LB-1{{/}} Renewal

{{r ref=b1 flags=escape_clause}}A member shall be able to renew a loan online if necessary.{{/}}

### {{i of=b2}}LB-2{{/}} Holds

{{r ref=b2 flags=escape_clause}}The system shall notify a member of an available hold as soon as practicable.{{/}}

### {{i of=b3}}LB-3{{/}} Fines

{{r ref=b3 flags=missing_modal+tbd}}The fine for an overdue item is to be confirmed.{{/}}

### {{i of=b4}}LB-4{{/}} Kiosk

{{r ref=b4 flags=vague}}The kiosk shall be intuitive and easy to use.{{/}}

### {{i of=b5}}LB-5{{/}} Returns

{{r ref=b5}}The system shall mark a returned item as available, see {{l src=b5 dst=?LB-40 rel=references flags=dangling_ref}}LB-40{{/}}.{{/}}

## Catalogue

The number LB-6 was retired last year and must not be used again.

### {{i of=b6}}LB-6{{/}} Search

{{r ref=b6 flags=reused_id}}The catalogue shall support search by author.{{/}}

### {{i of=b7}}LB-7{{/}} Receipts

{{r ref=b7 flags=duplicate_id}}The desk shall print a receipt for every loan.{{/}}

### {{i of=b8}}LB-7{{/}} Reminders

{{r ref=b8 flags=duplicate_id}}The desk shall send a reminder two days before the due date.{{/}}
`),
}

func init() {
	for n, v := range genCovers {
		badCovers[n] = v
	}
	for n := range genCRLF {
		badCRLF[n] = true
	}
	for n := range genBOM {
		badBOM[n] = true
	}
}
