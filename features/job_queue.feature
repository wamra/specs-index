Feature: Follow-up runs are requested through the project's job queue
  The hook asks for a run by adding a job to the project's own queue. The
  queue starts the worker, merges requests, and makes projects take turns on a
  model that runs on this machine. The steps themselves run as before.

  Background:
    Given a project with an index and follow-up steps configured

  @S-queue-01
  Scenario: The hook queues one job and the queue's worker runs the steps
    When the hook runs a text pass
    Then the project's queue holds one queued job
    And no step has run yet
    When the queue's worker runs
    Then the run record names the request it answered
    And the job is done

  @S-queue-02
  Scenario: Requests made before the worker runs become one job
    Given the hook has queued a job
    When 3 more runs are requested
    Then the project's queue holds one job

  @S-queue-03
  Scenario: A job with no new request does not run the steps again
    Given a run that answered the current request
    When another job for the same request is run
    Then the run record is unchanged

  @S-queue-04
  Scenario: A new request after a run is answered by another run
    Given a run that answered the current request
    When a new request is made and its job is run
    Then the run record names the new request

  @S-queue-05
  Scenario: The worker is started directly when the queue cannot be used
    Given the project's queue file is not a database
    When a run is requested
    Then one worker is started directly for the project
    And that worker runs the steps without the queue

  @S-queue-06
  Scenario: A run that may use a local model waits while another program holds the model
    Given the embed step uses a model server on this machine
    And another program holds the shared model limit
    When the queue's worker runs
    Then no step runs until the limit is free
    And the steps run once it is free

  @S-queue-07
  Scenario: A run that uses no model does not wait for the model
    Given no step uses a model
    And another program holds the shared model limit
    When the queue's worker runs
    Then the steps run at once

  @S-queue-08
  Scenario Outline: Only local model servers count for taking turns
    Given the embed provider is "<embed>" and the refine provider is "<refine>"
    When the steps are "<steps>"
    Then the run takes turns on the model: <turns>

    Examples:
      | embed   | refine  | steps                 | turns |
      | ollama  | ollama  | convert               | no    |
      | ollama  | ollama  | convert, embed        | yes   |
      | ollama  | ollama  | refine                | yes   |
      | bedrock | bedrock | convert, refine, embed | no    |
      | none    | off     | convert, refine, embed | no    |
      | openai  |         | embed                 | yes   |
      |         | auto    | refine                | yes   |
