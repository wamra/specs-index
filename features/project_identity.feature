Feature: The hook indexes the repository that owns the file
  A hook run belongs to one project. Today that is the session folder
  (CLAUDE_PROJECT_DIR, else the hook's working directory); the edited file is
  only used to decide whether the run is worth starting. The owner needs the
  repository that owns the edited file to be the one that is indexed.

  Background:
    Given a repository with a requirement document and no index

  @S-project-01
  Scenario: The first session start in a repository builds its index
    When a session starts in the repository
    Then the repository's index is built and holds the document

  @S-project-02
  Scenario: An edit of an indexed file in the session's repository updates that index
    Given the repository has an index
    When a requirement document of the repository is edited
    Then the index of the repository is updated

  @S-project-03
  Scenario: An edit of a file the project does not index starts no run
    Given the repository has an index
    When a source file that matches no pattern is edited
    Then the hook says the file is not one the project indexes
    And no run starts

  @S-project-04
  Scenario: A session started in a subfolder uses the repository's index
    Given the repository has an index
    When a session starts in a subfolder of the repository
    Then the repository's index is used
    And the subfolder gets no index of its own

  @S-project-05
  Scenario: An edit in a repository nested in the session's repository updates the session's index
    Given the session's repository contains another repository with a document
    When the nested document is edited
    Then the session's index holds it
    And the nested repository gets no index of its own

  @S-project-06
  Scenario: The home directory is never the project
    Given a git directory and a document in the home directory
    When a session starts in the home directory
    Then the hook says the project root is the home directory
    And nothing is indexed

  @S-project-07
  Scenario Outline: A first index is not built when the hook must not create one
    Given "<situation>"
    When a session starts in the repository
    Then the hook says "<reason>"
    And no index is created

    Examples:
      | situation                                         | reason                               |
      | index.auto is off                                 | index.auto is off                    |
      | index.auto_create is off                          | index.auto_create is off             |
      | the folder is not a git repository                | not a git repository                 |
      | no file matches the include patterns              | no file matches index.include        |

  @S-project-08
  Scenario: In session mode an edit starts no run
    Given index.auto is "session"
    When a requirement document is edited
    Then the hook says edits start no run
    And no index is created

  @S-project-09
  Scenario: An edit of a file outside every repository is skipped quietly
    Given the session is in a repository and the edited file is in a folder that is no repository
    When the file is edited
    Then the hook skips the run and writes nothing to stderr
    And no index is created for the folder

  @S-project-10 @gap
  Scenario: An edit in another repository updates that repository's index
    Given the session is in repository A and repository B has an index
    When a requirement document of B is edited
    Then the index of B holds the new text
    And the index of A is unchanged

  @S-project-11 @gap
  Scenario: An edit in a repository still works when the session folder is not a repository
    Given the session folder is not a repository and repository B has an index
    When a requirement document of B is edited
    Then the index of B holds the new text

  @S-project-12 @gap
  Scenario: An edit in a repository that has no index yet builds that repository's index
    Given the session is in repository A and repository B has no index
    When a requirement document of B is edited
    Then B gets an index that holds the document
