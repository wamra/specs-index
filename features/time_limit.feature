Feature: A run stops at its time limit without failing anything
  The background worker has one time limit for a whole run (default ten
  minutes). When it is reached the run stops, what finished is kept, what did
  not is pending, and the next run continues. The text pass of a hook has its
  own, separate limit.

  Background:
    Given a project with an index

  @S-limit-01
  Scenario: The embedding step stops at the limit and is pending
    Given an embedder that never answers
    When the step "embed" runs with a limit of a fraction of a second
    Then its outcome is "pending"
    And its summary names the time limit

  @S-limit-02
  Scenario: The model pass stops at the limit and is pending
    Given a model whose answers are slower than the limit
    When the step "refine" runs against the limit
    Then its outcome is "pending"
    And its summary names the time limit

  @S-limit-03
  Scenario: A step the run never reached is pending, not failed
    Given the limit has already passed
    When the steps run
    Then every step is "pending" and says it did not start

  @S-limit-04 @gap
  Scenario: A step that never started names the time limit, not a raw error
    Given the limit has already passed
    When the steps run
    Then the summary of each step says "time limit"
    And it does not say "context deadline exceeded"

  @S-limit-05
  Scenario: Nothing is marked failed when the worker stops at the limit
    Given an embedder that never answers
    When the worker runs with a limit of a fraction of a second
    Then no step is "failed"
    And the state file has a finish time

  @S-limit-06
  Scenario: A question in flight when the limit hits is not counted as failed
    Given thirty questions and a limit that arrives during the seventh answer
    When the queue is drained
    Then the drain stops with the limit as its reason
    And no question is cached as empty
    And the questions not yet answered are still queued

  @S-limit-07
  Scenario: Answers that arrived before the limit are kept and applied
    Given the model pass has finished its first loop and the second loop is cut by the limit
    When the model requirements are read
    Then the first loop's answers are applied

  @S-limit-08
  Scenario: The next run continues where the stopped run ended
    Given a drain that was stopped by the limit
    When the queue is drained again without a limit
    Then only the questions that were not answered are asked
    And the queue ends empty

  @S-limit-09
  Scenario: The hook's text pass stops at its own limit and records it
    Given index.auto_deadline_s is 1 and a text pass that takes longer
    When the hook runs
    Then the run ends with outcome "deadline"
    And the summary names index.auto_deadline_s and says the next run continues

  @S-limit-10
  Scenario Outline: The worker limit comes from the config key, then the plugin setting, then the default
    Given the config key index.auto_work_s is "<key>" and the plugin setting is "<plugin>"
    When the settings of the project are read
    Then the worker limit is <seconds> seconds
    And its source is "<source>"

    Examples:
      | key | plugin | seconds | source         |
      |     |        | 600     | default        |
      |     | 3      | 180     | plugin setting |
      |     | 2.5    | 150     | plugin setting |
      | 67  |        | 67      | file           |
      | 67  | 3      | 67      | file           |
      | 0   | 3      | 180     | plugin setting |

  @S-limit-11
  Scenario Outline: A bad plugin setting is ignored
    Given the plugin setting is "<plugin>"
    When the settings of the project are read
    Then the worker limit is 600 seconds from the default

    Examples:
      | plugin |
      | 0      |
      | 0.5    |
      | -3     |
      | abc    |
      | 999    |
      | 240.5  |
      | NaN    |
      | 10m    |

  @S-limit-12
  Scenario Outline: The config command shows the worker limit and where it comes from
    Given the config file "<file>" and the plugin setting "<plugin>"
    When config is run
    Then the output has the line "<line>"

    Examples:
      | file                  | plugin | line                                  |
      | {}                    |        | (worker limit 600 s, default)         |
      | {}                    | 3      | (worker limit 180 s, plugin setting)  |
      | {"index":{"auto_work_s":67}} | 3 | (worker limit 67 s, file)           |
      | {}                    | 999    | (worker limit 600 s, default)         |

  @S-limit-13
  Scenario: When embedding follows, the model pass keeps a quarter of the run for it
    Given a run with a deadline and an embedder configured
    When the model pass takes its share of the run
    Then it is given three quarters of the time left
    And without an embedder it is given all of it

  @S-limit-14 @gap
  Scenario: Every time limit the product applies is shown by the config command
    Given the product applies a model check limit and an index lock wait that no setting shows
    When config is run
    Then the output lists the model check limit and the index lock wait with their sources
