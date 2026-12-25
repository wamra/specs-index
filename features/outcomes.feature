Feature: Every item ends as done, pending, skipped or failed, and says which
  An item is a document, a follow-up step or a question to the model. What
  was not done on purpose is skipped, what waits for a later run is pending,
  and only what went wrong is failed, with its reason. The status report
  shows the same counts the index holds.

  Background:
    Given a project with one requirement document

  @S-outcome-01
  Scenario: A document that cannot be read ends as failed with its reason
    Given a file with a NUL byte that matches the include patterns
    When the project is indexed
    Then the document is stored with status "failed" and a reason
    And the readable documents are indexed

  @S-outcome-02
  Scenario Outline: A step with nothing to do in this configuration is skipped, not failed
    Given the configuration "<configuration>"
    When the step "<step>" runs
    Then its outcome is "skipped"
    And its summary says "<why>"

    Examples:
      | step    | configuration            | why                      |
      | embed   | no embedder              | no embedder configured   |
      | refine  | model pass off           | the model pass is off    |
      | convert | no converter installed   | converter                |

  @S-outcome-03
  Scenario: A step that did all its work is ok
    Given an embedder that answers
    When the step "embed" runs
    Then its outcome is "ok"
    And every chunk has a vector

  @S-outcome-04
  Scenario: A step with work left over is pending, not failed
    Given an embedder that does not answer
    When the step "embed" runs
    Then its outcome is "pending"
    And its summary says the rest waits for the next run

  @S-outcome-05
  Scenario Outline: A step that goes wrong is failed with its reason
    Given a step that "<cause>"
    When the worker runs it
    Then its outcome is "failed"
    And its summary is "<reason>"

    Examples:
      | cause                | reason       |
      | returns an error     | boom         |
      | is not a known step  | unknown step |

  @S-outcome-06
  Scenario: A question that timed out stays queued and counts a try
    Given five questions in the queue and a model that times out on each
    When the queue is drained
    Then no answer is stored
    And every question is still queued
    And the tries of the queue add up to at least the number of timeouts that stop a drain

  @S-outcome-07
  Scenario: A question the model rejects is cached as empty, not failed
    Given six questions in the queue and a model that rejects two of them
    When the queue is drained
    Then the drain returns no error and nothing is left
    And the two rejected questions are cached with an empty answer
    And the other four are cached with their answers

  @S-outcome-08
  Scenario: The worker state records the outcome of every step
    Given a worker with a step that fails and a step that succeeds
    When the worker runs
    Then the state file lists both steps with their outcomes
    And the state file has a start and a finish time

  @S-outcome-09
  Scenario: The status counts of documents equal what the index stores
    Given an index with one failed document and several good ones
    When the status is read as JSON
    Then the documents stage reports the total, the done and the failed counts the database holds
    And the attention list says "1 documents failed to read." and advises "specs-index index"

  @S-outcome-10
  Scenario: Chunks without vectors are pending in the status
    Given an indexed project whose embedding step has not run
    When the status is read as JSON and as text
    Then the embedded stage has all its chunks pending
    And the text shows "step embed: pending" after a worker run with the embedder down

  @S-outcome-11 @gap
  Scenario: Pending embeddings advise the command that embeds them
    Given an indexed project whose chunks are not embedded and an embedder that answers
    When the status is read as JSON
    Then the attention item for the unembedded chunks advises "specs-index index"
    And it does not advise "--reembed", which discards the vectors that exist
