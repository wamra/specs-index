package corpus

import "strings"

// badCRLF and badBOM name the documents written with CRLF line breaks and
// with a UTF-8 byte order mark, so offsets are checked against both.
var (
	badCRLF = map[string]bool{"baddocs/08_setext_inconsistent_levels.md": true, "baddocs/07_lists_numbered_bulleted.md": true}
	badBOM  = map[string]bool{"baddocs/12_tbd_vague.md": true, "baddocs/07_lists_numbered_bulleted.md": true}
)

// badCovers says what each document is for.
var badCovers = map[string][]string{
	"baddocs/01_no_ids_prose.md":               {"no IDs at all", "requirements buried in prose paragraphs", "a requirement wrapped over two lines", "introduction, glossary and revision history that are not requirements"},
	"baddocs/02_compound_sentences.md":         {"several requirements in one sentence", "an 'and' that does not join two requirements", "upper, mixed and lower case normative words", "a decoy ID inside a requirement"},
	"baddocs/03_mixed_id_shapes.md":            {"REQ-001, FR-12, NFR_3, R1, REQ.4, SRS-3.2.1, REQ-3.2.1-a, [REQ-12], req~login~2 and 3.2.1 in one project", "IDs in headings, paragraphs and list items"},
	"baddocs/04_table_id_not_first.md":         {"IDs only in a table column that is not the first", "a table whose first column is a row number"},
	"baddocs/05_table_unusual_headers.md":      {"Req #, Identifier, Description, Rationale, Priority, Status, Owner, Verification and Traces To headers", "links in a Traces To column"},
	"baddocs/06_duplicate_reused_ids.md":       {"the same ID on two requirements", "an ID withdrawn and used again"},
	"baddocs/07_lists_numbered_bulleted.md":    {"IDs in numbered, bulleted and nested lists", "bulleted requirements without IDs", "a list that is not requirements", "CRLF line breaks and a byte order mark"},
	"baddocs/08_setext_inconsistent_levels.md": {"setext headings, one of them numbered like a list item (a person reads a heading, CommonMark reads a list item and a rule)", "heading levels that skip and numbering that does not follow them", "section numbers used as IDs", "CRLF line breaks"},
	"baddocs/09_decoy_ids.md":                  {"SHA-256, UTF-8, ISO-8601, RFC-2119, COVID-19 and AES-128 that are not IDs", "decoys at the start of headings"},
	"baddocs/10_user_stories.md":               {"As a / I want / so that stories", "Given / When / Then acceptance criteria in lists and in prose", "lower case story wording"},
	"baddocs/11_ears_sentences.md":             {"EARS sentences: ubiquitous, While, When, Where, If-Then and combined", "a requirement wrapped over two lines in a list item", "prose that uses when, while and will without stating a requirement"},
	"baddocs/12_tbd_vague.md":                  {"TBD and TBR markers", "vague wording and escape clauses", "a byte order mark"},
	"baddocs/13_crossrefs_dangling.md":         {"cross references in prose: as per, see section, traces to, depends on", "references to IDs and a section that do not exist"},
	"baddocs/14_trace_matrix.md":               {"a trace matrix table that repeats requirement IDs", "an empty matrix cell"},
	"baddocs/15_non_requirement_prose.md":      {"introduction, purpose, glossary and revision history only", "shall, should, will and may in sentences that are not requirements", "a decoy ID in a table's first column"},
	"baddocs/16_well_formed.md":                {"a control document in the layout the current parser expects", "field-line links (Parent, Depends on)"},
}

func src(s string) string { return strings.TrimPrefix(s, "\n") }

// badSources are the annotated documents; see baddocs.go for the markers.
var badSources = map[string]string{
	"baddocs/01_no_ids_prose.md": src(`
# Customer Notifications: Working Notes

## Introduction

This document describes what the notification service will do for customers. It is a draft prepared by the product team and it will change.

## What we agreed

Customers expect to hear when an order ships. {{r ref=n1 kind=functional}}The system shall send a shipping confirmation email within five minutes of the carrier scan.{{/}} We discussed SMS too, but that is phase two.

During the workshop the support team asked for more. {{r ref=n2 kind=functional}}The service must let a customer switch off marketing messages without switching off order messages.{{/}} Nobody objected to this one.

Performance came up as well. {{r ref=n3 kind=nonfunctional}}Notification delivery should survive the loss of one data centre
with no message lost.{{/}} The operations lead will confirm what that means in practice.

{{r ref=n4 kind=constraint}}Messages may not contain the full card number or the security code.{{/}} This is a legal point from the compliance review.

## Glossary

Carrier scan: the moment a parcel is first scanned by the courier.
Marketing message: a message that is not about an existing order.

## Revision history

Version 0.1 was written on 3 March and version 0.2 on 11 March.
`),

	"baddocs/02_compound_sentences.md": src(`
# Billing Service Requirements

## Invoices

{{r ref=c1 kind=functional flags=compound}}The billing service shall generate an invoice for every completed order{{/}} and {{r ref=c2 kind=functional flags=compound}}shall email the invoice as a PDF to the account owner{{/}} and {{r ref=c3 kind=functional flags=compound}}shall keep a copy for seven years{{/}}.

{{r ref=c11 kind=functional}}The monthly report shall list orders and refunds.{{/}}

## Sign-in

{{r ref=c4 kind=functional flags=compound}}The portal must authenticate the user{{/}}, {{r ref=c5 kind=functional flags=compound}}must lock the account after five failed attempts{{/}}, and {{r ref=c6 kind=functional flags=compound}}must log every failed attempt{{/}}.

## Reviewer comments

The exporter notes were typed in a hurry, so the wording varies.

{{r ref=c7 kind=functional flags=case}}the exporter SHALL write {{x}}UTF-8{{/}} files{{/}}.

{{r ref=c8 kind=functional flags=case}}The Exporter Shall include a header row in every file.{{/}}

{{r ref=c9 kind=constraint flags=case}}exports will be limited to 10000 rows per request unless the caller has the admin role.{{/}}

{{r ref=c10 kind=functional}}Users may export their own data at any time.{{/}}
`),

	"baddocs/03_mixed_id_shapes.md": src(`
# Customer Portal Requirements, merged from three teams

## Team A

### {{i of=m1}}REQ-001{{/}} Registration

{{r ref=m1 kind=functional}}The portal shall let a visitor register with an email address.{{/}}

{{i of=m2}}FR-12{{/}}: {{r ref=m2 kind=functional}}The portal shall email a confirmation link within one minute of registration.{{/}}

[{{i of=m3}}REQ-12{{/}}] {{r ref=m3 kind=functional}}The portal shall expire a confirmation link after 24 hours.{{/}}

## Team B

- {{i of=m4}}NFR_3{{/}} {{r ref=m4 kind=nonfunctional}}Pages shall load in under two seconds on a 10 Mbit/s link.{{/}}
- {{i of=m5}}R1{{/}} {{r ref=m5 kind=constraint}}The portal must support the current versions of Chrome, Firefox and Safari.{{/}}
- {{i of=m6}}REQ.4{{/}} {{r ref=m6 kind=functional}}The portal shall remember the language chosen by the visitor.{{/}}

## Team C

{{i of=m7}}SRS-3.2.1{{/}} {{r ref=m7 kind=functional}}The system shall show the order history of a signed-in customer.{{/}}

{{i of=m8}}REQ-3.2.1-a{{/}} {{r ref=m8 kind=functional}}The order history shall be sorted by date, newest first.{{/}}

{{i of=m9}}req~login~2{{/}}: {{r ref=m9 kind=functional}}The portal shall sign a visitor out after thirty minutes of inactivity.{{/}}

{{i of=m10}}3.2.1{{/}} {{r ref=m10 kind=functional}}The portal shall show a delivery estimate for each open order.{{/}}
`),

	"baddocs/04_table_id_not_first.md": src(`
# Reporting Module

## Requirement list

| Description | Priority | Identifier | Status |
|-------------|----------|------------|--------|
| {{r ref=t1 kind=functional}}The module shall export any report as CSV.{{/}} | High | {{i of=t1}}RPT-01{{/}} | Approved |
| {{r ref=t2 kind=functional}}The module shall let a user schedule a report to run every night.{{/}} | Medium | {{i of=t2}}RPT-02{{/}} | Approved |
| {{r ref=t3 kind=nonfunctional}}Reports with up to 100000 rows shall render within ten seconds.{{/}} | High | {{i of=t3}}RPT-03{{/}} | Draft |

## Access rules

| # | ID | Text |
|---|----|------|
| 1 | {{i of=t4}}RPT-10{{/}} | {{r ref=t4 kind=constraint}}Only users with the analyst role shall see financial reports.{{/}} |
| 2 | {{i of=t5}}RPT-11{{/}} | {{r ref=t5 kind=functional}}The module shall write an audit entry whenever a report is opened.{{/}} |
`),

	"baddocs/05_table_unusual_headers.md": src(`
# Warehouse Scanner

## System requirements

| Req # | Description | Rationale | Priority | Status | Owner | Verification | Traces To |
|-------|-------------|-----------|----------|--------|-------|--------------|-----------|
| {{i of=w1}}SYS-001{{/}} | {{r ref=w1 kind=functional}}The scanner shall read a barcode in under half a second.{{/}} | Pickers wait for every scan. | High | Approved | J. Lee | Test | {{l src=w1 dst=?BR-3 rel=traces_to}}BR-3{{/}} |
| {{i of=w2}}SYS-002{{/}} | {{r ref=w2 kind=functional}}The scanner shall show the item name after each scan.{{/}} | Confirms the right item was read. | Medium | Draft | A. Kim | Demonstration | {{l src=w2 dst=?BR-3 rel=traces_to}}BR-3{{/}}, {{l src=w2 dst=?BR-5 rel=traces_to}}BR-5{{/}} |
| {{i of=w3}}SYS-003{{/}} | {{r ref=w3 kind=nonfunctional}}The scanner battery shall last one full shift.{{/}} | Charging during a shift costs picking time. | High | Approved | J. Lee | Inspection | {{l src=w3 dst=?BR-7 rel=traces_to}}BR-7{{/}} |

## Interface requirements

| Identifier | Statement | Verification |
|------------|-----------|--------------|
| {{i of=w4}}IF-1{{/}} | {{r ref=w4 kind=functional}}The scanner shall connect to the warehouse system over Wi-Fi.{{/}} | Test |
| {{i of=w5}}IF-2{{/}} | {{r ref=w5 kind=functional}}The scanner shall buffer scans while the network is down.{{/}} | Test |
`),

	"baddocs/06_duplicate_reused_ids.md": src(`
# Inventory Requirements

## Change log

INV-003 was withdrawn in version 0.3 and its number is used again below for a different item.

## Stock

### {{i of=d1}}INV-001{{/}} Stock levels

{{r ref=d1 kind=functional}}The system shall show the current stock level of every item.{{/}}

### {{i of=d2}}INV-002{{/}} Reorder alert

{{r ref=d2 kind=functional flags=duplicate_id}}The system shall raise a reorder alert when stock falls below the reorder point.{{/}}

### {{i of=d3}}INV-002{{/}} Reorder email

{{r ref=d3 kind=functional flags=duplicate_id}}The system shall email the purchasing team when a reorder alert is raised.{{/}}

### {{i of=d4}}INV-003{{/}} Barcode lookup

{{r ref=d4 kind=functional flags=reused_id}}The system shall look up an item by its barcode.{{/}}
`),

	"baddocs/07_lists_numbered_bulleted.md": src(`
# Mobile App

## Order screens

1. {{i of=l1}}MA-1{{/}} {{r ref=l1 kind=functional}}The app shall show the order list when it opens.{{/}}
2. {{i of=l2}}MA-2{{/}} {{r ref=l2 kind=functional}}The app shall let the user open an order to see its items.{{/}}
   - {{i of=l3}}MA-2.1{{/}} {{r ref=l3 kind=functional}}The item view shall show a photo when one exists.{{/}}
   - {{i of=l4}}MA-2.2{{/}} {{r ref=l4 kind=functional}}The item view shall show the price including tax.{{/}}
3. {{i of=l5}}MA-3{{/}} {{r ref=l5 kind=functional}}The app shall let the user cancel an order before it ships.{{/}}

## Settings

- {{i of=l6}}MA-10{{/}}: {{r ref=l6 kind=functional}}The app shall store the chosen language on the device.{{/}}
- {{i of=l7}}MA-11{{/}}: {{r ref=l7 kind=functional}}The app shall offer a dark theme.{{/}}

## Behaviour without IDs

- {{r ref=l8 kind=constraint}}The app must not send any notification between 22:00 and 07:00 local time.{{/}}
- {{r ref=l9 kind=functional}}The app should keep working for read-only screens when the network is down.{{/}}

## Supported devices

- iOS 17 and later
- Android 14 and later
`),

	"baddocs/08_setext_inconsistent_levels.md": src(`
Payments
========

Introduction text for the payments chapter, with no requirements in it.

2. Card payments
----------------

{{i of=s1}}2.1{{/}} {{r ref=s1 kind=functional}}The checkout shall accept Visa and Mastercard cards.{{/}}

{{i of=s2}}2.3{{/}} {{r ref=s2 kind=functional}}The checkout shall reject a card that has expired.{{/}}

#### 2.3.1 Declines

{{i of=s3}}2.3.1{{/}} {{r ref=s3 kind=functional}}The checkout shall show the decline reason returned by the bank.{{/}}

## 3. Wallets

{{i of=s4}}3.1{{/}} {{r ref=s4 kind=functional}}The checkout should support one mobile wallet at launch.{{/}}

# Appendix

{{i of=s5}}5.1{{/}} {{r ref=s5 kind=nonfunctional}}The audit log shall be kept for ten years.{{/}}
`),

	"baddocs/09_decoy_ids.md": src(`
# Security Baseline

## {{x}}SHA-256{{/}} hashing

{{i of=x1}}SEC-01{{/}} {{r ref=x1 kind=functional}}Password hashes shall be computed with {{x}}SHA-256{{/}} and a per-user salt.{{/}}

## {{x}}UTF-8{{/}} handling

{{i of=x2}}SEC-02{{/}} {{r ref=x2 kind=functional}}All text input shall be treated as {{x}}UTF-8{{/}}.{{/}}

## {{x}}ISO-8601{{/}} timestamps

{{i of=x3}}SEC-03{{/}} {{r ref=x3 kind=functional}}Every audit record shall carry a timestamp in {{x}}ISO-8601{{/}} format.{{/}}

## Keywords

Words in capitals are used as described in {{x}}RFC-2119{{/}}.

## Health data

{{i of=x4}}SEC-04{{/}} {{r ref=x4 kind=constraint}}The system shall not log test results such as {{x}}COVID-19{{/}} status.{{/}}

## Encryption

{{i of=x5}}SEC-05{{/}} {{r ref=x5 kind=functional}}Data at rest shall be encrypted with {{x}}AES-128{{/}} or stronger.{{/}}
`),

	"baddocs/10_user_stories.md": src(`
# Mobile Banking Stories

## Balance on the home screen

{{r ref=st1 kind=story}}As a customer, I want to see my balance on the home screen, so that I can decide quickly whether I can afford a purchase.{{/}}

Acceptance criteria:

- {{r ref=ac1 kind=acceptance}}Given I am signed in, when I open the app, then my current balance is shown within two seconds.{{/}}
- {{r ref=ac2 kind=acceptance}}Given the network is down, when I open the app, then the last known balance is shown with its timestamp.{{/}}

## Freeze a card

{{i of=st2}}US-7{{/}}: {{r ref=st2 kind=story}}As a card holder I want to freeze my card from the app so that nobody can use it after I lose it.{{/}}

Acceptance: {{r ref=ac3 kind=acceptance}}Given a frozen card, When a merchant tries to charge it, Then the payment is declined and I get a notification.{{/}} {{r ref=ac4 kind=acceptance}}Given a frozen card, When I choose unfreeze, Then payments work again within one minute.{{/}}

## Admin export

{{r ref=st3 kind=story}}as an administrator i want to export all transactions of a month so that the auditors get them without a ticket.{{/}}
`),

	"baddocs/11_ears_sentences.md": src(`
# Door Controller

## Behaviour

1. {{r ref=e1 kind=functional}}The door controller shall report its firmware version on request.{{/}}
2. {{r ref=e2 kind=functional}}While the vehicle is moving, the door controller shall keep every door locked.{{/}}
3. {{r ref=e3 kind=functional}}When the driver presses the unlock button, the door controller shall unlock the driver door.{{/}}
4. {{r ref=e4 kind=functional}}Where the vehicle has a sunroof, the door controller shall close it when rain is detected.{{/}}
5. {{r ref=e5 kind=functional}}If the battery voltage is below 9 V, then the door controller shall show a warning on the dashboard.{{/}}
6. {{r ref=e6 kind=functional}}While the vehicle is parked, when a door is left open for more than ten minutes, the door controller
   shall sound a short chime.{{/}}

## Notes

We checked when the standard was published and while we were at it we added the chime. If the team agrees, we will ship this in the autumn release.
`),

	"baddocs/12_tbd_vague.md": src(`
# Backup Service

## Retention

{{r ref=v1 kind=nonfunctional flags=tbd}}The backup shall complete within [TBD] minutes for a 1 TB volume.{{/}}

{{r ref=v2 kind=nonfunctional flags=vague}}The service shall respond quickly to restore requests.{{/}}

{{r ref=v3 kind=nonfunctional flags=tbr}}Restore latency shall be below 200 ms (TBR).{{/}}

{{r ref=v4 kind=nonfunctional flags=vague+escape_clause}}The console should be user-friendly, where possible and as appropriate.{{/}}

{{r ref=v5 kind=functional flags=tbd+compound}}The service shall encrypt backups with a method TBD{{/}} and {{r ref=v6 kind=functional flags=compound}}shall support at least 3 retention schedules.{{/}}
`),

	// Neither "section 3.2" nor FR-99 raises dangling_ref: the document has no
	// numbered headings that could hold a section 3.2, and nothing in it uses
	// the FR scheme, as with BR-7 below. Both stay unresolved references.
	"baddocs/13_crossrefs_dangling.md": src(`
# Order Management

## Orders

### {{i of=o1}}OM-1{{/}} Create order

{{r ref=o1 kind=functional}}The system shall let a clerk create an order for an existing customer.{{/}}

### {{i of=o2}}OM-2{{/}} Cancel order

{{r ref=o2 kind=functional}}The system shall let a clerk cancel an order that has not shipped, as per {{l src=o2 dst=o1 rel=references}}OM-1{{/}}.{{/}}

### {{i of=o3}}OM-3{{/}} Refund

{{r ref=o3 kind=functional}}The system shall refund a cancelled order to the original payment method, see {{l src=o3 dst=?section-3.2 rel=references}}section 3.2{{/}}.{{/}}

### {{i of=o4}}OM-4{{/}} Invoice

{{r ref=o4 kind=functional}}The system shall issue an invoice for every shipped order, as per {{l src=o4 dst=?FR-99 rel=references}}FR-99{{/}}.{{/}}

### {{i of=o5}}OM-5{{/}} Customer record

{{r ref=o5 kind=functional}}The system shall keep a customer record for every order; this traces to {{l src=o5 dst=?BR-7 rel=traces_to}}BR-7{{/}}.{{/}}

### {{i of=o6}}OM-6{{/}} Repeat order

{{r ref=o6 kind=functional}}A repeat order shall copy the items of an earlier order and depends on {{l src=o6 dst=o1 rel=depends_on}}OM-1{{/}}.{{/}}
`),

	"baddocs/14_trace_matrix.md": src(`
# Traceability Matrix

## Requirements

| ID | Requirement |
|----|-------------|
| {{i of=x1}}TR-1{{/}} | {{r ref=x1 kind=functional}}The gateway shall reject requests without a valid token.{{/}} |
| {{i of=x2}}TR-2{{/}} | {{r ref=x2 kind=functional}}The gateway shall log every rejected request.{{/}} |
| {{i of=x3}}TR-3{{/}} | {{r ref=x3 kind=nonfunctional}}The gateway shall answer a health check within one second.{{/}} |

## Matrix

| Requirement | Test case | Design |
|-------------|-----------|--------|
| TR-1 | {{l src=x1 dst=?TC-101 rel=verified_by}}TC-101{{/}}, {{l src=x1 dst=?TC-102 rel=verified_by}}TC-102{{/}} | {{l src=x1 dst=?DS-5 rel=traces_to}}DS-5{{/}} |
| TR-2 | {{l src=x2 dst=?TC-103 rel=verified_by}}TC-103{{/}} | {{l src=x2 dst=?DS-5 rel=traces_to}}DS-5{{/}} |
| TR-3 |  | {{l src=x3 dst=?DS-7 rel=traces_to}}DS-7{{/}} |
`),

	"baddocs/15_non_requirement_prose.md": src(`
# Document Control

## Introduction

This document will describe the scope of the project. The reader will find the purpose, the glossary and the revision history here. It will be reviewed every quarter.

## Purpose

The purpose of the project is to replace the paper forms used by the front desk. The project team will hold a weekly meeting and the sponsor may attend.

## Glossary

| Term | Meaning |
|------|---------|
| Shall | A word that marks a mandatory requirement in the specification. |
| Should | A word that marks a recommendation. |
| {{x}}ISO-8601{{/}} | A date and time format. |

## Revision history

| Version | Date | Author | Change |
|---------|------|--------|--------|
| 0.1 | 2026-02-03 | Team | First draft |
| 0.2 | 2026-02-17 | Team | Added the glossary and fixed typos |
`),

	"baddocs/16_well_formed.md": src(`
---
type: brd
version: 0.1
---
# Parcel Tracking Requirements

## {{i of=b1}}BRD-101{{/}} Track a parcel
Status: approved    Priority: P0

{{r ref=b1 kind=business}}The service shall let a customer follow a parcel from pickup to delivery.{{/}}

## {{i of=b2}}BRD-102{{/}} Delivery estimate
Status: approved    Priority: P1
Depends on: {{l src=b2 dst=b1 rel=depends_on}}BRD-101{{/}}

{{r ref=b2 kind=business}}The service shall show an estimated delivery time for every parcel in transit.{{/}}

## {{i of=b3}}BRD-103{{/}} Delivery alert
Status: draft    Priority: P2
Parent: {{l src=b1 dst=b3 rel=parent_of}}BRD-101{{/}}

{{r ref=b3 kind=business}}The service shall notify the customer when a delivery attempt fails.{{/}}

## {{i of=b4}}BRD-104{{/}} Proof of delivery
Status: approved    Priority: P1
Parent: {{l src=b1 dst=b4 rel=parent_of}}BRD-101{{/}}

{{r ref=b4 kind=business}}The service shall store a signature or photo as proof of every delivery.{{/}}
`),
}
