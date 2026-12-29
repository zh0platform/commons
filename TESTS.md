# Test map

Every test of this module: its file, its level, the guarantees and rules it covers. The format and the check are in
`docs/test-map.md`; `make qa` runs the check, so a change that adds, removes, renames or moves a test updates this file
in the same commit.

```testmap
go unit:
go database: database
go keycloak: keycloak
go stack: stack
go ghcr: ghcr
go disk: diskfault
files script: scripts/check-allowlists.sh
files script: scripts/check-ci-form.sh
```

## Features

Only the guarantees whose failure loses data, crosses a trust boundary or harms another project; every README
guarantee counts as built.

- **G-2** (critical): a run changes only the project and folder it created.
- **G-4** (critical): the run's passwords and server key stay out of its files, output and server logs.
- **G-11** (critical): `sbom-retention` deletes only versions no surviving tag reaches, and stops on any doubt.
- **G-12** (critical): a commit adding a secret fails the Secrets workflow.
- **G-16** (critical): `disk-fault` touches only a volume it made.

## Tests

| Test | File | Level | Requirements | Guarantees |
|---|---|---|---|---|
| TestAProductMeetsAFullAndAReadOnlyDisk | cmd/disk-fault/disk_test.go | disk | — | — |
| TestAnythingElseIsRefusedUntouched | cmd/disk-fault/disk_test.go | disk | — | G-16 |
| TestCreateRefusesAndCleansUp | cmd/disk-fault/disk_test.go | disk | — | — |
| TestCallsGoByTheStateTheyFind | cmd/disk-fault/disk_test.go | disk | — | — |
| TestOneCallAtATimeHoldsTheVolume | cmd/disk-fault/disk_test.go | disk | — | — |
| TestFillCopiesTheBundlesFigures | cmd/golive/main_test.go | unit | — | — |
| TestFillRefuses | cmd/golive/main_test.go | unit | — | — |
| TestCheckExits | cmd/golive/main_test.go | unit | — | — |
| TestReadRefuses | golive/golive_test.go | unit | — | — |
| TestReadReportsEveryBrokenRule | golive/golive_test.go | unit | — | — |
| TestReadAcceptsAndWriteReturnsIt | golive/golive_test.go | unit | — | — |
| TestWriteRefuses | golive/golive_test.go | unit | — | — |
| TestRunMeasuresTheFirstMinuteAfterARestart | capacity/cold_test.go | stack | — | — |
| TestGeneratorReadsAStream | capacity/generator_test.go | stack | — | — |
| TestCompareJudgesTheFirstThreeUsableRuns | capacity/lib/compare_test.go | unit | — | — |
| TestJudgeSetsAsideOnlyOneGeneratorPause | capacity/lib/judge_test.go | unit | — | — |
| TestJudgeNamesAP99OverFewValues | capacity/lib/judge_test.go | unit | — | — |
| TestJudgeMeasuresAColdStep | capacity/lib/judge_test.go | unit | — | — |
| TestRunRefusesAnEntry | capacity/lib/run_test.go | unit | — | — |
| TestJudgePrintsTheShareItJudgedBy | capacity/lib/judge_test.go | unit | — | — |
| TestTheContainerHasItsLimitsAndItsVolume | cmd/qa-linux/main_test.go | unit | — | — |
| TestLimitsRefuseWhatWouldNotLimit | cmd/qa-linux/main_test.go | unit | — | — |
| TestCountsReadGoTestsOwnLines | cmd/qa-linux/record_test.go | unit | — | — |
| TestVerdictIsPassOnlyForACleanGreenRun | cmd/qa-linux/record_test.go | unit | — | — |
| TestWrittenVerdictIsTheRecordsOwn | cmd/qa-linux/record_test.go | unit | — | — |
| TestArgumentsThatCannotStart | cmd/sbom-retention/main_test.go | unit | — | G-11 |
| TestArgumentsThatStart | cmd/sbom-retention/main_test.go | unit | — | — |
| TestPlatformListRule | cmd/sbom-retention/main_test.go | unit | — | — |
| TestSBOMContentCheck | cmd/sbom-retention/main_test.go | unit | — | — |
| TestResult | cmd/sbom-retention/main_test.go | unit | — | — |
| TestReferrersList | cmd/sbom-retention/main_test.go | unit | — | — |
| TestKeepsTheNewestReleasesWithTheirSBOMsAndRetiresTheNext | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestYoungReleasesBeyondKeepStay | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestKeptReleaseMissingFromTheListingKeepsEverything | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestVersionListedTwiceCountsOnce | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestSameSecondTiesRankByID | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestStrayAndMixedTagsAreRoots | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestNestedIndexIsFollowed | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestSurvivingFallbackTagKeepsItsSBOM | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestYoungFallbackIndexOfARetiredPlatformKeepsItsSBOM | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestFailedReadWhoseTagIsGoneIsSkipped | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestFailedReadWhoseTagIsPresentStops | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestMalformedManifestStops | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestIndexWithoutAMediaTypeKeepsItsPlatforms | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestTagListMissingAListedTagDeletesNothing | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestNewTagBetweenTheReadsDeletesNothing | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestThisRunsImageIsKeptWhenOldAndRankedPastKeep | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestVersionWhoseNameIsNotADigestIsKeptWithAWarning | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestUnreferencedOldVersionsGoAndYoungOnesStay | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestLegacyReleaseWithoutSBOMsIsKept | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestPlatformSharedByKeptAndRetiredReleaseIsKept | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestDelete404IsDoneAndOtherFailureStops | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestMissingSBOMOfThisRunInListingWarns | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestPlanOnlyNeverCallsTheDeleter | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestListingWithoutRequiredFieldsStops | cmd/sbom-retention/retention_test.go | unit | — | G-11 |
| TestListingReadsTagsAndNames | cmd/sbom-retention/retention_test.go | unit | — | — |
| TestRetentionOnGHCRDeletesOnlyWhatNoKeptReleaseReaches | cmd/sbom-retention/ghcr_test.go | ghcr | — | G-11 |
| TestDocExamples | cmd/test-map/doc_test.go | unit | — | — |
| TestCheckPassesAMatchingMap | cmd/test-map/check_test.go | unit | — | — |
| TestCheckFindings | cmd/test-map/check_test.go | unit | — | — |
| TestCheckNamesTheRowsToExtend | cmd/test-map/check_test.go | unit | — | — |
| TestCheckRefusesLinksOutOfTheRepository | cmd/test-map/check_test.go | unit | — | G-14 |
| TestDeclarationBlock | cmd/test-map/declaration_test.go | unit | — | — |
| TestDeclarationBlockRejected | cmd/test-map/declaration_test.go | unit | — | — |
| TestFilePlacement | cmd/test-map/files_test.go | unit | — | — |
| TestFilePlacementFindings | cmd/test-map/files_test.go | unit | — | — |
| TestGitListsTrackedFilesFromTheTop | cmd/test-map/git_test.go | unit | — | G-14 |
| TestGitListsAConflictedPathOnce | cmd/test-map/git_test.go | unit | — | — |
| TestGitErrorIsOneLine | cmd/test-map/git_test.go | unit | — | — |
| TestGoTestFunctions | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoTestMainWithM | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoFileThatDoesNotParse | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoTestFiles | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoPlacement | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoPlacementOfABrokenConstraint | cmd/test-map/goreader_test.go | unit | — | — |
| TestIDFields | cmd/test-map/ids_test.go | unit | — | — |
| TestIDFieldsRejected | cmd/test-map/ids_test.go | unit | — | — |
| TestIDRangeBound | cmd/test-map/ids_test.go | unit | — | — |
| TestCommandInARealRepository | cmd/test-map/main_test.go | unit | — | G-14 |
| TestCommandCouldNotRun | cmd/test-map/main_test.go | unit | — | — |
| TestCommandReadsNoLinkOutOfTheRepository | cmd/test-map/main_test.go | unit | — | G-14 |
| TestMapReadsTheFormat | cmd/test-map/mapfile_test.go | unit | — | — |
| TestMapFormatFindings | cmd/test-map/mapfile_test.go | unit | — | — |
| TestReadmeGuarantees | cmd/test-map/mapfile_test.go | unit | — | — |
| TestSpecIDs | cmd/test-map/mapfile_test.go | unit | — | — |
| TestMarkdownFencesHideHeadingsAndBlocks | cmd/test-map/markdown_test.go | unit | — | — |
| TestMarkdownUnclosedFenceRunsToTheEnd | cmd/test-map/markdown_test.go | unit | — | — |
| TestPatternMatches | cmd/test-map/pattern_test.go | unit | — | — |
| TestPatternRejected | cmd/test-map/pattern_test.go | unit | — | — |
| TestReportLines | cmd/test-map/report_test.go | unit | — | — |
| TestTheCommandUsesOnlyTheStandardLibraryWritesNothingAndStartsOnlyGit | cmd/test-map/source_test.go | unit | R-1 | G-14 |
| TestEachPathShowsAtTheTargetTheClientAndTheRecord | faultrelay/faultrelay_test.go | unit | — | — |
| TestTheNthRequestOfAMethodIsFaultedOnAnyConnection | faultrelay/faultrelay_test.go | unit | — | — |
| TestAHoldEndsByItsClientLeavingWhenAskedTo | faultrelay/faultrelay_test.go | unit | — | — |
| TestMessagesGoOnAsReceived | faultrelay/faultrelay_test.go | unit | — | — |
| TestWhatIsNotCarriedFailsTheTest | faultrelay/faultrelay_test.go | unit | — | — |
| TestRefuseResumeAndCloseFromInBothModes | faultrelay/faultrelay_test.go | unit | — | — |
| TestObserverHearsAFateBeforeItsEffects | faultrelay/faultrelay_test.go | unit | — | G-15 |
| TestAFaultRelayEndsWithItsTest | faultrelay/faultrelay_test.go | unit | — | G-8 |
| TestSignInThroughTheRealmsForm | keycloak/keycloak_test.go | keycloak | — | — |
| TestParallelFirstSignInsToARealm | keycloak/keycloak_test.go | keycloak | — | G-7 |
| TestEachFaultAsAClientSeesIt | netfault/netfault_test.go | database | — | — |
| TestClosedPortRefusesConnections | nettest/nettest_test.go | unit | — | — |
| TestServerCertificateStaysWithinAppleValidityLimit | nettest/nettest_test.go | unit | — | — |
| TestCheckReportsEveryTrackedDepartureInOrderAndNothingElse | pqtls/check_test.go | unit | — | — |
| TestCheckPassesACleanTreeAndFailsOnceWithEveryFinding | pqtls/check_test.go | unit | — | — |
| TestCheckRefusesAnUntrackedGoModAndPathsItCannotRead | pqtls/check_test.go | unit | — | — |
| TestCheckSaysItCouldNotRunOutsideAWorkTree | pqtls/check_test.go | unit | — | — |
| TestTheModuleKeepsGosPostQuantumTLSDefaults | pqtls/check_test.go | unit | R-2 | — |
| TestEachPlantGivesItsFindingAndNoLookAlikeIsReported | pqtls/pqtls_test.go | unit | — | — |
| TestALineLongerThanAnyScannerBufferIsReadToItsEnd | pqtls/pqtls_test.go | unit | — | — |
|  | scripts/check-allowlists.sh | script | — | G-12 |
|  | scripts/check-ci-form.sh | script | — | — |
| TestStandInServesAnAccessTokenUser | standin/standin_test.go | unit | — | G-6 |
| TestStandInServesOnTheCallersMux | standin/standin_test.go | unit | — | — |
| TestTokenHeaderIsTheCallersHeader | standin/standin_test.go | unit | — | G-6 |
| TestSignRefusesAnAlgorithmTheKeyCannotSign | standin/standin_test.go | unit | — | — |
| TestHeldFetchAnswersTheStateAtItsRelease | standin/standin_test.go | unit | — | — |
| TestSecondHoldFailsTheTest | standin/standin_test.go | unit | — | — |
| TestNewRefusesWhatItCannotServe | standin/standin_test.go | unit | — | — |
| TestRelayToAServerThatStoppedReadingEndsWithItsTest | testdb/forwarder_test.go | unit | — | G-8 |
| TestCheckNamesTheFieldThatCannotBeProvisioned | testdb/product_test.go | unit | — | — |
| TestServerTravelsFieldByFieldUnderItsNames | testdb/product_test.go | unit | — | — |
| TestWaitForLockWaitEndsAtItsDeadlineOnAServerThatStopsAnswering | testdb/testdb_test.go | unit | — | — |
| TestProvisioningMatchesTheProductsDescription | testdb/testdb_database_test.go | database | — | — |
| TestRestoreLikeInfraClosesTheCopyToTheGivenLogins | testdb/testdb_database_test.go | database | — | — |
| TestServerProgramsAreJudgedByTheirExitStatus | testdb/testdb_database_test.go | database | — | — |
| TestDatabaseAndRelayEndWithTheirTest | testdb/testdb_database_test.go | database | — | G-8 |
| TestRelayClosesAConnectionWhoseMessageExceedsTheCap | testdb/testdb_database_test.go | database | — | — |
| TestPlaintextAdmitsOnlyTheListedLogins | testdb/testdb_database_test.go | database | — | G-5 |
| TestRelayDropsTheAnswerAfterTheSkippedCompletions | testdb/testdb_database_test.go | database | — | — |
| TestRelayCountsCommitsThenStallsWhenArmed | testdb/testdb_database_test.go | database | — | — |
| TestWaitForLockWaitSeesAWaitingConnection | testdb/testdb_database_test.go | database | — | — |
| TestTemplateDatabaseIsTheRunsTemplate | testdb/testdb_database_test.go | database | — | — |
| TestNewMigratedMigratesOncePerProgram | testdb/testdb_database_test.go | database | — | — |
| TestNewMigratedInAnotherProcessOfTheBinaryMigratesNothing | testdb/testdb_database_test.go | database | — | — |
| TestNewMigratedKeepsNoCopyOfAFailedMigration | testdb/testdb_database_test.go | database | — | — |
| TestNewMigratedKeepsTheCopyARunningProcessUses | testdb/testdb_database_test.go | database | — | — |
| TestCodeMatchesTheRFCVectors | totp/totp_test.go | unit | — | — |
| TestCheckNamesTheFieldThatCannotBuildAStack | withdb/product_test.go | unit | — | — |
| TestRunnerRemovesWhatItStartedAndNothingElse | withdb/stack_test.go | stack | — | G-1, G-2, G-3, G-4 |
| TestRunnersInAContainerReachTheirStacksByName | withdb/stack_test.go | stack | — | G-1, G-3 |
| TestRunRefusesBeforeTheStack | withdb/withdb_test.go | unit | — | — |
| TestPlaintextRuleNamesItsLogins | withdb/withdb_test.go | unit | — | G-5 |
| TestInheritedDropsRunnerSettingsComposeAndRefusedVariables | withdb/withdb_test.go | unit | — | G-3 |
| TestAddressFollowsTheRunsNetwork | withdb/withdb_test.go | unit | — | — |
| TestContainerIDIsReadFromTheHostnameMount | withdb/withdb_test.go | unit | — | — |
| TestReapActsOnlyForItsOwnArmedRun | withdb/withdb_test.go | unit | — | G-2 |
| TestAStrayCleanupStageExitsWithNothingDone | withdb/withdb_test.go | unit | — | G-2 |
| TestALeftoverIsNamedWithEveryCommandThatRemovesIt | withdb/withdb_test.go | unit | — | G-1 |
| TestACallEndsAlthoughAChildHoldsItsOutput | withdb/withdb_test.go | unit | — | — |
| TestAFormThatBreaksOffIsNotOpened | withdb/withdb_test.go | unit | — | G-7 |
| TestServiceAnswersOnlyInARunsComposeProject | withdb/withdb_test.go | unit | — | — |

## Rules

- **R-1**: `cmd/test-map` imports only the standard library, so any repository can run it with `go run`.
- **R-2**: the module keeps Go's post-quantum TLS defaults: `pqtls` finds nothing on its tracked files but the name
  of the setting in the check's own two source files.
