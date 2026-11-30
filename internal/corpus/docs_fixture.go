package corpus

// docFiles holds the Markdown fixtures of the corpus. They are written out by
// Dir() as docs/<name>.md in a temporary copy, so no Markdown file is tracked.
var docFiles = map[string]string{
	"docs/acceptance.md": "" +
		"---\n" +
		"type: ac\n" +
		"version: 0.2\n" +
		"---\n" +
		"# Document portal acceptance criteria\n" +
		"\n" +
		"| AC ID | Acceptance criterion | FDS |\n" +
		"|-------|----------------------|-----|\n" +
		"| AC-001 | A 50 MB file uploads in under 30 seconds on the reference network. | FDS-001 |\n" +
		"| AC-002 | A bulk upload of 500 files completes and an interrupted one resumes. | FDS-002 |\n" +
		"| AC-003 | A new document is searchable within 60 seconds of upload. | FDS-003 |\n" +
		"| AC-004 | A status filter returns only documents with that status. | FDS-004, FDS-005 |\n" +
		"| AC-005 | The ten most recent versions are listed with author and time. | FDS-006 |\n" +
		"| AC-006 | A user without an identity provider account cannot sign in. | FDS-007 |\n" +
		"| AC-007 | A viewer is refused when trying to edit. | FDS-008 |\n" +
		"| AC-008 | An expired share link returns a not-found page. | FDS-009 |\n" +
		"| AC-009 | A document past retention is archived the next night. | FDS-011 |\n" +
		"| AC-010 | The exported archive contains a checksum file. | FDS-013 |\n",
	"docs/brd.md": "" +
		"---\n" +
		"type: brd\n" +
		"version: 0.3\n" +
		"---\n" +
		"# Document portal business requirements\n" +
		"\n" +
		"## BRD-001 Document portal platform\n" +
		"Status: approved    Priority: P0\n" +
		"\n" +
		"The portal gives teams one place to store, find and share documents.\n" +
		"\n" +
		"## BRD-002 Document upload\n" +
		"Status: approved    Priority: P0\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Users can upload a document into a folder from the browser.\n" +
		"\n" +
		"## BRD-003 Bulk upload\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-002\n" +
		"Depends on: BRD-002\n" +
		"\n" +
		"Users can upload many documents at once by dropping a folder.\n" +
		"\n" +
		"## BRD-004 Upload resume\n" +
		"Status: draft    Priority: P2\n" +
		"Parent: BRD-003\n" +
		"\n" +
		"An interrupted bulk upload can be resumed without sending finished files again.\n" +
		"\n" +
		"## BRD-005 Document search\n" +
		"Status: approved    Priority: P0\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Users can find documents by searching the portal.\n" +
		"\n" +
		"## BRD-006 Full-text search\n" +
		"Status: approved    Priority: P0\n" +
		"Parent: BRD-005\n" +
		"\n" +
		"Search matches words in titles and document text and ranks exact title matches first.\n" +
		"\n" +
		"## BRD-007 Search filters\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-005\n" +
		"Depends on: BRD-006\n" +
		"\n" +
		"Search results can be narrowed by status, owner and date.\n" +
		"\n" +
		"## BRD-008 Version history\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Every saved change to a document is kept as a numbered version.\n" +
		"\n" +
		"## BRD-009 Version restore\n" +
		"Status: draft    Priority: P2\n" +
		"Parent: BRD-008\n" +
		"Depends on: BRD-008\n" +
		"\n" +
		"An editor can restore an earlier version, which becomes the newest version.\n" +
		"\n" +
		"## BRD-010 Access control\n" +
		"Status: approved    Priority: P0\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Access to documents is limited to people who are allowed to see them.\n" +
		"\n" +
		"## BRD-011 Single sign-on\n" +
		"Status: approved    Priority: P0\n" +
		"Parent: BRD-010\n" +
		"\n" +
		"Employees sign in once through the corporate identity provider.\n" +
		"\n" +
		"## BRD-012 Role-based permissions\n" +
		"Status: approved    Priority: P0\n" +
		"Parent: BRD-010\n" +
		"\n" +
		"Permissions are granted by role to groups, not to individual files. See BRD-011 for how identities are established.\n" +
		"\n" +
		"## BRD-013 Share links\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-010\n" +
		"Conflicts with: BRD-014\n" +
		"\n" +
		"Owners can create share links that give outside people read access until an expiry date.\n" +
		"\n" +
		"## BRD-014 Disable external sharing\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-010\n" +
		"\n" +
		"Administrators can disable external sharing for a whole workspace.\n" +
		"\n" +
		"## BRD-015 Audit log\n" +
		"Status: draft    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Every view, edit and permission change is recorded in an audit log.\n" +
		"\n" +
		"## BRD-016 Retention policies\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Documents are archived or deleted automatically when their retention period ends.\n" +
		"\n" +
		"## BRD-017 Legal hold\n" +
		"Status: draft    Priority: P2\n" +
		"Parent: BRD-016\n" +
		"Depends on: BRD-016\n" +
		"\n" +
		"A legal hold suspends deletion of the held documents until it is lifted.\n" +
		"\n" +
		"## BRD-018 Document preview\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Documents render as page images in the browser without downloading. Rendering reuses the pipeline described by `FDS-010`.\n" +
		"\n" +
		"## BRD-019 Preview annotations\n" +
		"Status: draft    Priority: P3\n" +
		"Parent: BRD-018\n" +
		"\n" +
		"Reviewers can draw comments and highlights on a preview.\n" +
		"\n" +
		"## BRD-020 Notifications\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Watchers are told when a document they follow changes.\n" +
		"\n" +
		"```text\n" +
		"Example payload, not a requirement:\n" +
		"BRD-777 changed, see FDS-777\n" +
		"## BRD-888 Example heading inside a code block\n" +
		"```\n" +
		"\n" +
		"## BRD-021 Email digest\n" +
		"Status: draft    Priority: P2\n" +
		"Parent: BRD-020\n" +
		"\n" +
		"Watchers can choose a daily email digest instead of instant messages.\n" +
		"\n" +
		"## BRD-022 Export\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Users can export a folder with its version history for use outside the portal.\n" +
		"\n" +
		"## BRD-023 Legacy fax intake\n" +
		"Status: deprecated    Priority: P3\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"Paper documents received by fax are filed automatically. This capability is retired.\n" +
		"\n" +
		"## BRD-024 Accessibility\n" +
		"Status: approved    Priority: P1\n" +
		"Parent: BRD-001\n" +
		"\n" +
		"The portal meets WCAG 2.2 level AA.\n" +
		"\n" +
		"## BRD-025 Offline mode\n" +
		"Status: draft    Priority: P2\n" +
		"Parent: BRD-001\n" +
		"Depends on: BRD-099\n" +
		"\n" +
		"Users can open recently used documents without a network connection.\n",
	"docs/fds.md": "" +
		"---\n" +
		"type: fds\n" +
		"version: 0.3\n" +
		"---\n" +
		"# Document portal functional design\n" +
		"\n" +
		"| FDS ID | Functional design | Mapped BRDs |\n" +
		"|--------|-------------------|-------------|\n" +
		"| FDS-001 | Upload endpoint and storage | BRD-001, BRD-002 |\n" +
		"| FDS-002 | Chunked bulk upload with resume | BRD-003, BRD-004 |\n" +
		"| FDS-003 | Full-text index builder | BRD-006 |\n" +
		"| FDS-004 | Search filter parser | BRD-007 |\n" +
		"| FDS-005 | Search results page and ranking | BRD-005, BRD-006, BRD-007 |\n" +
		"| FDS-006 | Version store and restore | BRD-008, BRD-009 |\n" +
		"| FDS-007 | Corporate identity provider connector | BRD-010, BRD-011 |\n" +
		"| FDS-008 | Role permission evaluator | BRD-012 |\n" +
		"| FDS-009 | Share link service | BRD-013, BRD-014 |\n" +
		"| FDS-010 | Preview renderer | BRD-018 |\n" +
		"| FDS-011 | Retention scheduler and holds | BRD-016, BRD-017 |\n" +
		"| FDS-012 | Notification and digest dispatcher | BRD-020, BRD-021 |\n" +
		"| FDS-013 | Folder export to archive | BRD-022 |\n" +
		"| FDS-014 | Folder export to PDF bundle | BRD-022 |\n" +
		"| FDS-015 | Accessibility checker | BRD-024, BRD-025 |\n" +
		"\n" +
		"## Design notes\n" +
		"\n" +
		"### FDS-003 Full-text index builder\n" +
		"The builder tokenises document text on upload and feeds the ranking in `FDS-005`.\n" +
		"\n" +
		"### FDS-005 Search results page and ranking\n" +
		"Results are ordered by relevance and fall back to recency, see BRD-008 for the version timestamps used.\n" +
		"\n" +
		"### FDS-008 Role permission evaluator\n" +
		"The evaluator resolves a user's groups and returns the strongest role for a folder.\n" +
		"\n" +
		"### FDS-010 Preview renderer\n" +
		"The renderer converts each page to an image and caches the result for a day.\n" +
		"\n" +
		"## Appendix\n" +
		"\n" +
		"### AC-010 Export archive checksum\n" +
		"The archive must carry a checksum file so a recipient can verify it.\n",
}
