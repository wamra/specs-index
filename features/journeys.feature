Feature: An author's journeys through the index, from the first run to a moved or damaged one
  Each scenario is a sequence a person goes through over days: index, edit,
  lose or move things, upgrade, and ask again. What each step must leave
  behind comes from the README; where a run is interrupted or repeated, the
  end state must be the one a single clean run of the final files gives.

  @S-journey-01
  Scenario: A project with Markdown files is searchable after one index run, with nothing added
    Given a project with "docs/brd.md" holding BRD-001 and the default include patterns
    When the project is indexed without registering a source
    Then a search for "BRD-001" finds it in "docs/brd.md"
    And sources lists no registered source and the default patterns

  @S-journey-02
  Scenario: An index from an older release is refused by reads, upgraded by the next index run, and then answers with the same keys
    Given an indexed project with a reworded requirement whose key only its ledger keeps
    And its index marked as made by an older release
    When the author searches
    Then the search is refused with a message to run "specs-index index"
    When the project is indexed
    Then the search answers again, with the keys the index had before, the ledger-held one included

  @S-journey-03
  Scenario: After the index folder is deleted, reads say there is no index, and the next run mints the same key for an unchanged requirement
    Given an indexed project with a requirement that has no author ID
    When the index folder is deleted
    Then search, show and coverage say there is no index and create nothing
    When the project is indexed
    Then the unchanged requirement without an author ID is minted the key it had before

  @S-journey-04
  Scenario: An exported ledger keeps the key of a requirement that was edited while its index was lost
    Given an indexed project with a requirement that has no author ID
    And its ledger exported to a file
    When the index folder is deleted and the requirement is reworded
    And the folder is registered again, the ledger imported and the project indexed
    Then the reworded requirement has the key it had before
    And without the import the reworded requirement would get another key

  @S-journey-05
  Scenario: Narrowing the include patterns drops documents at the next index run, and widening them again brings the same keys back
    Given a project indexed through the patterns "docs/**/*.md" and "specs/**/*.md"
    And a reworded requirement in "specs/" whose key only its ledger keeps
    When "config set index.include" keeps only "docs/**/*.md" and the project is indexed
    Then the requirements of "specs/" are gone from search and coverage
    When the pattern of "specs/" is set again and the project is indexed
    Then they are back with the keys they had, the ledger-held one included

  @S-journey-06
  Scenario: A moved project is listed by repos under its new root after its next index run, and its old root is left out
    Given an indexed project whose index lives inside it, with a reworded requirement whose key only its ledger keeps
    When the project folder is moved
    Then repos no longer lists the old root
    When the project is indexed in its new place
    Then repos lists the new root, and the reworded requirement keeps its ledger-held key

  @S-journey-07
  Scenario: A peer that is edited and indexed again between two searches is searched with its new text
    Given a project and an indexed peer
    And a search that finds the peer's requirement
    When a word of the peer's requirement is replaced and the peer is indexed again
    Then a search for the removed word finds nothing in the peer
    And a search for the new word finds the requirement in the peer, not stale

  @S-journey-08
  Scenario: A peer indexed by an older release is skipped with a note, and searched again once it is indexed by this release
    Given a project and a peer whose index was made by an older release
    When the author searches the peers
    Then the search succeeds with a note that the peer was skipped
    When the peer is indexed by this release
    Then the same search finds the peer's requirement and has no note

  @S-journey-09
  Scenario: An index run stopped while embedding leaves a searchable text index, and the next run embeds only the chunks left
    Given a project with more chunks than one embedding request holds
    And an embedder that answers the first request and then stops answering
    When the index run is stopped while it waits for the embedder
    Then full-text search finds every requirement at once
    When the embedder answers again and the embed step runs
    Then only the chunks that were not embedded are sent
    And every chunk has a vector

  @S-journey-10
  Scenario: Through the plugin tools a folder is added, indexed, searched and removed again
    Given a project and a plugin session
    When the session calls add_source, index and search
    Then the search finds the requirement of the added folder
    When the session calls remove_source for the folder and searches again
    Then the search finds nothing, and status lists no source

  @S-journey-11
  Scenario: Two index runs started at the same time leave the index a single run gives
    Given a project with requirements, designs and scenarios
    When two index runs of it start at the same time
    Then both finish without an error
    And coverage lists BRD-002 without a design and nothing else, and BRD-001 traces to FDS-001 and its scenario
    And the entities, links and coverage equal those of one run of the same files

  @S-journey-12
  Scenario: A ledger can be imported into a project that has no index yet
    Given a ledger exported from an indexed project
    And a copy of the project on another machine, never indexed, with one requirement reworded
    When the ledger is imported and the project indexed
    Then the reworded requirement has the key the ledger gave it

  @S-journey-13
  Scenario: An edited requirement is embedded again, and only it
    Given a project indexed with an embedder
    When one requirement is reworded and the project is indexed again
    Then each chunk of that requirement holds the vector of its new text
    And the other requirement keeps its vectors
    And only the chunks of the reworded requirement were sent to the embedder
