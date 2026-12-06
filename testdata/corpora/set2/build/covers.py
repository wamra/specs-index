NOTE = ("Synthetic regression corpus 2: every document and label was written by hand; "
        "none comes from a real project. Same format as the in-repo corpus truth files: spans are 1-based lines and 0-based "
        "byte offsets into the document bytes as written (end exclusive). Documents live under docs/ (name is "
        "relative to this file). The edited document of an edit scenario is stored as edits/<scenario name>/"
        "<document name>; its truth is the scenario's after.")

COVERS = {
 "01_nursery_climate_brd": ["business requirements document", "objectives in a table with business kind", "ID before a colon, Supports/Depends on/Refines field lines", "dates, versions, standards and fiscal years as decoys", "out-of-scope and background text"],
 "02_museum_loans_srs": ["software requirements specification", "setext and ATX headings mixed", "bold IDs", "cross-references in parentheses and field lines", "definition that sounds normative", "reference to an external clause"],
 "03_dock_scheduling_fds": ["functional design", "ID and dash before the statement", "numbered headings", "links to needs, tests and requirements", "unresolved reference in own scheme without definition", "TBD rate"],
 "04_theatre_boxoffice_stories": ["user story backlog", "ID in a heading only", "acceptance criteria lists without IDs", "story without so-that clause", "story points and pull request number as decoys"],
 "05_ferry_checkin_matrix": ["requirements table plus forward and reverse trace matrices", "empty matrix cells", "requirements outside the table", "IDs with underscores"],
 "06_bakery_wholesale_prose": ["informal note without any numbering", "requirements buried in informal prose", "several requirements in one paragraph", "obligation wording about people and history"],
 "07_bikeshare_mixed_ids": ["mixed ID styles in one document", "lines without blank lines between", "item without ID among items with IDs", "cross-reference in words", "model numbers as decoys"],
 "08_leisure_centre_duplicates": ["duplicate IDs", "identical statement twice", "reused ID after a withdrawal note", "dangling reference"],
 "09_waste_rounds_prose": ["position paper", "setext headings", "requirements inside long sentences", "compound clauses", "metrics and road number as decoys"],
 "10_auction_runon_lines": ["no blank lines between headings and requirements", "short run-together IDs", "lower-case reference lines under a requirement", "escape clause"],
 "11_shelter_odd_tables": ["tables with unusual headers", "row numbers that are not IDs", "ID column after the statement", "Parent column", "glossary table with normative wording"],
 "12_marina_lists": ["numbered, bulleted and task lists", "nested list without terminal stops", "no IDs", "list items that are not requirements", "item wrapped over two lines"],
 "13_charity_donor_vague": ["vague wording", "TBD, TBC and TBR", "escape clauses", "open points that are not requirements"],
 "14_allotment_minutes": ["meeting minutes with no requirements", "obligation wording about people and site rules", "decoys without any real ID"],
 "15_hotel_housekeeping_acceptance": ["acceptance criteria", "ID on its own line", "three-line Given/When/Then", "scenario captions", "form, release and ticket numbers as decoys"],
 "16_printshop_decoys": ["many ID-shaped decoys", "standards, hashes, tags and error codes", "unnumbered requirement before numbered ones", "reference to an external policy"],
 "17_radio_playout_crossrefs": ["cross-references in words", "section references", "reference to a missing section", "IDs with a dot", "citation of an external code section"],
 "18_apiary_records_control": ["well-formed control document", "bold IDs", "Parent, Depends on, Refines and Verified by lines"],
}
