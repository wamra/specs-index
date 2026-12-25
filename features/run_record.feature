Feature: Every run leaves a record
  What a hook run and a worker run did must be readable afterwards, not
  guessed from the state of the index. Today the record is the last run only.

  Background:
    Given a project with an index

  @S-record-01
  Scenario: A hook run records its outcome and summary
    When the hook runs
    Then the auto state file has the outcome "ok", a start and a finish time, and a summary

  @S-record-02
  Scenario: A run in progress is recorded as running
    Given a hook run that is in its first pass
    When the state file is read meanwhile
    Then its outcome is "running"

  @S-record-03
  Scenario: A run that could not read a document is recorded as partial and names the file
    Given a document that cannot be read
    When the hook runs
    Then the outcome is "partial"
    And stderr names the failed file and its reason

  @S-record-04
  Scenario: A run that gave way to a manual index run is recorded as skipped with the reason
    Given a manual index run holds the index lock
    When the hook runs
    Then the outcome is "skipped"
    And the summary says an index run holds the lock

  @S-record-05
  Scenario: A worker run records every step with its outcome and summary
    When the worker runs
    Then the work state file has a start and a finish time and one entry per step

  @S-record-06
  Scenario: A worker that stops at its limit still writes its record
    Given the limit has already passed
    When the worker runs
    Then the work state file has a finish time and every step is pending

  @S-record-07
  Scenario: The status shows the last run and each step
    Given a hook run and a worker run
    When status is run
    Then it shows the mode and the outcome of the last run
    And it shows "step <name>: <outcome>" for each step

  @S-record-08 @gap
  Scenario: The record keeps a history of runs
    Given three hook runs
    When the status is read as JSON
    Then it lists three runs, each with its start, its end, its counts and its stop reason

  @S-record-09 @gap
  Scenario: Log lines carry a time
    Given a run that reports a failed file
    When stderr is read
    Then every line starts with a timestamp

  @S-record-10 @gap
  Scenario: The worker log keeps the earlier runs
    Given the worker is started for the second time
    When its log is opened
    Then it is opened for appending, not truncated
