Feature: The model is checked before a run uses it, and loaded only when needed
  Each provider has a driver that reports the state of its model: ready,
  cold (installed, not loaded), missing (the server does not have it) or down
  (the server does not answer). A stage sends no request while the model is
  missing or down; its items stay pending and it says why once. A cold model
  is loaded by a warm-up request, by mode: auto loads only when cold, on
  always loads, off never loads. Hosted providers and Bedrock are never
  warmed and the check never bills.

  Background:
    Given a model server and a model name

  @S-ready-01
  Scenario Outline: Ollama reports the state of its model
    Given an Ollama server where "<situation>"
    When the driver is asked whether the model is ready
    Then the state is "<state>"
    And no request that asks the model anything is sent

    Examples:
      | situation                              | state   |
      | the model is installed and loaded      | ready   |
      | the model is installed but not loaded  | cold    |
      | nothing is loaded                      | cold    |
      | the model is not installed             | missing |
      | the server does not answer             | down    |
      | the model runs on another host         | ready   |
      | the loaded list cannot be read         | ready   |

  @S-ready-02
  Scenario Outline: LM Studio reports the state of its model
    Given an LM Studio server where "<situation>"
    When the driver is asked whether the model is ready
    Then the state is "<state>"
    And no request that asks the model anything is sent

    Examples:
      | situation                  | state   |
      | the model is loaded        | ready   |
      | the model is not loaded    | cold    |
      | the model is absent        | missing |
      | the server does not answer | down    |

  @S-ready-03
  Scenario Outline: A server without LM Studio's model list is assumed ready and nothing is loaded
    Given an OpenAI-compatible server where "<situation>"
    When the driver is asked whether the model is ready and is warmed
    Then the state is "ready"
    And no load request is sent

    Examples:
      | situation                             |
      | the LM Studio list path is not found  |
      | the LM Studio list path is not allowed |
      | the LM Studio list is not JSON        |
      | the LM Studio list has another shape  |
      | the LM Studio list has no models      |

  @S-ready-04
  Scenario: LM Studio loads a cold model on request
    Given an LM Studio server with the model installed and not loaded
    When the driver is warmed
    Then one load request names the model
    And no billable request is sent

  @S-ready-05
  Scenario Outline: A hosted OpenAI-compatible server is never warmed and never billed by the check
    Given a hosted server whose model listing "<listing>"
    When the driver is asked whether the model is ready and is warmed
    Then the state is "<state>"
    And no request other than the model listing is sent

    Examples:
      | listing        | state |
      | answers        | ready |
      | says 403       | ready |
      | says 401       | ready |
      | fails with 503 | down  |

  @S-ready-06
  Scenario: Bedrock is always ready and the check makes no call
    Given a Bedrock embedder and a Bedrock generator
    When each is asked whether its model is ready and is warmed
    Then the state is "ready"
    And no model call is made

  @S-ready-07
  Scenario Outline: The warm-up mode decides whether the driver is asked to load
    Given a model that is "<state>"
    When the model is prepared in mode "<mode>"
    Then the driver is asked to load <loads> time(s)
    And the result is "<result>"

    Examples:
      | state   | mode | loads | result  |
      | ready   | auto | 0     | ready   |
      | ready   | on   | 1     | ready   |
      | ready   | off  | 0     | ready   |
      | cold    | auto | 1     | ready   |
      | cold    | on   | 1     | ready   |
      | cold    | off  | 0     | cold    |
      | missing | auto | 0     | missing |
      | missing | on   | 0     | missing |
      | missing | off  | 0     | missing |
      | down    | auto | 0     | down    |
      | down    | on   | 0     | down    |
      | down    | off  | 0     | down    |

  @S-ready-08
  Scenario: Loading that takes longer than the warm-up limit gives up and says so
    Given a cold model whose load never finishes
    When the model is prepared with a limit of a fraction of a second
    Then the result is "down" with the reason that the model did not finish loading in time
    And it returns within the limit

  @S-ready-09
  Scenario: The embedding step with a missing model sends no text and says so once
    Given an embedding server that is up and does not have the model
    When the step "embed" runs
    Then its outcome is "pending"
    And its summary says the model is not installed and how many chunks wait
    And no text was sent to be embedded

  @S-ready-10
  Scenario: The embedding step with a server that is down stays pending
    Given an embedding server that does not answer
    When the step "embed" runs
    Then its outcome is "pending"
    And its summary says the embedder is unreachable

  @S-ready-11
  Scenario Outline: The model pass asks nothing while the model is missing or down
    Given a queue of three questions and a model that is "<state>"
    When the queue is drained
    Then the drain stops because the model is not ready, with the state "<state>"
    And no question was asked
    And all three questions are still queued

    Examples:
      | state   |
      | missing |
      | down    |

  @S-ready-12
  Scenario Outline: The model pass warms by mode before its first question
    Given a model that is "<state>" and warm-up mode "<mode>"
    When the queue is drained
    Then the model is warmed <warms> time(s)
    And every question is answered

    Examples:
      | state | mode | warms |
      | ready | auto | 0     |
      | cold  | auto | 1     |
      | cold  | off  | 0     |
      | ready | on   | 1     |
      | ready | off  | 0     |

  @S-ready-13
  Scenario: A cold model is warmed once, before the first question, with the questions' context size
    Given a cold model in warm-up mode auto and several questions
    When the model pass runs
    Then exactly one warm-up request is sent
    And it is the first request after the checks
    And every question asks for the same context size as the warm-up

  @S-ready-14
  Scenario: A slow load leaves the questions queued and the model pass pending
    Given a cold model whose load never finishes and a short warm-up limit
    When the queue is drained
    Then the drain stops with the warm-up timeout as its reason
    And all questions are still queued
    And nothing is asked after the warm-up gave up

  @S-ready-15
  Scenario Outline: The warm-up setting comes from the config key, then the plugin setting, then the default
    Given the config file "<file>" and the plugin settings mode "<mode>" and limit "<limit>"
    When the warm-up settings are read
    Then the mode is "<result_mode>" from "<mode_source>"
    And the load limit is <result_limit> seconds from "<limit_source>"

    Examples:
      | file                                    | mode | limit | result_mode | mode_source    | result_limit | limit_source   |
      | {}                                      |      |       | auto        | default        | 120          | default        |
      | {}                                      | on   | 30    | on          | plugin setting | 30           | plugin setting |
      | {"warmup":{"mode":"off","timeout_s":45}} | on   | 30    | off         | file           | 45           | file           |
      | {"warmup":{"mode":"off"}}               | on   | 30    | off         | file           | 30           | plugin setting |
      | {}                                      | maybe | 5    | auto        | default        | 120          | default        |

  @S-ready-16
  Scenario Outline: The warm-up keys reject values that make no sense
    Given the config file "<file>"
    When the config is loaded
    Then it is refused and the message names "<key>"

    Examples:
      | file                              | key              |
      | {"warmup":{"mode":"sometimes"}}   | warmup.mode      |
      | {"warmup":{"timeout_s":5}}        | warmup.timeout_s |
      | {"warmup":{"timeout_s":901}}      | warmup.timeout_s |

  @S-ready-17
  Scenario: The warm-up reaches the model pass from the plugin setting, and the key wins over it
    Given a cold model, the plugin setting "off" and then the config key "auto"
    When the model pass runs
    Then no warm-up is sent with the plugin setting alone
    And one warm-up is sent when the key says auto
