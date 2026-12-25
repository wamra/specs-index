Feature: Follow-up work always gets done
  After the text pass, the hook asks for a background worker. The worker runs
  the configured steps (convert, refine, embed) for one project. Work that a
  run could not finish must not wait for luck.

  Background:
    Given a project with an index and follow-up steps configured

  @S-followup-01
  Scenario: After the text pass a worker is requested and started
    When the hook runs a text pass
    Then a work request is written
    And one worker is started for the project
    And the hook's summary lists the steps that were started

  @S-followup-02
  Scenario: The request exists before the worker starts
    When the hook runs a text pass
    Then the work request was already on disk when the worker was started

  @S-followup-03
  Scenario: A worker that cannot be started does not fail the hook
    Given starting a worker fails
    When the hook runs a text pass
    Then the hook exits 0
    And stderr says the worker could not be started
    And the text pass is recorded as ok

  @S-followup-04
  Scenario: A request that arrives while the worker runs makes it go again
    Given a worker that is running its steps
    When a new work request arrives during the run
    Then the worker runs its steps once more

  @S-followup-05
  Scenario: Only one worker runs per project
    Given a worker holds the project's lock
    When a second worker is started
    Then it returns at once
    And it runs no step

  @S-followup-06
  Scenario: A failed step does not stop the steps after it
    Given steps where the first fails and the second succeeds
    When the worker runs
    Then both steps are reported
    And the second ends "ok"

  @S-followup-07
  Scenario: A file written during the text pass is picked up by one more pass
    Given a text pass that is walking the project
    When another hook leaves its request because the lock is held
    Then the running pass looks again and indexes the new file

  @S-followup-08 @gap
  Scenario: Work left pending by a stopped or down-server run is picked up without another edit
    Given a worker run that ended with a step pending
    When no file is edited in the project
    Then a further worker run is arranged for the project

  @S-followup-09 @gap
  Scenario: At session start, pending work in other registered projects is picked up
    Given project B is registered and its last worker run ended with a step pending
    When a session starts in project A
    Then a worker is started for project B
