# Test map

Every test of this module: its file, its level, the guarantees and rules it covers. The format and the check are in
`docs/test-map.md`; `make qa` runs the check, so a change that adds, removes, renames or moves a test updates this file
in the same commit.

```testmap
go unit:
go database: database
go keycloak: keycloak
go stack: stack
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

## Tests

| Test | File | Level | Requirements | Guarantees |
|---|---|---|---|---|
| TestCountsReadGoTestsOwnLines | cmd/qa-linux/record_test.go | unit | — | G-10 |
| TestVerdictIsPassOnlyForACleanGreenRun | cmd/qa-linux/record_test.go | unit | — | G-10 |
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
| TestDocExamples | cmd/test-map/doc_test.go | unit | — | — |
| TestCheckPassesAMatchingMap | cmd/test-map/check_test.go | unit | — | — |
| TestCheckFindings | cmd/test-map/check_test.go | unit | — | — |
| TestCheckNamesTheRowsToExtend | cmd/test-map/check_test.go | unit | — | — |
| TestGuaranteeEntryNamingItsTestsIsAFinding | cmd/test-map/check_test.go | unit | — | — |
| TestGuaranteeEntryFindingSurvivesAStoppedComparison | cmd/test-map/check_test.go | unit | — | — |
| TestCheckRefusesLinksOutOfTheRepository | cmd/test-map/check_test.go | unit | — | G-14 |
| TestDeclarationBlock | internal/format/declaration_test.go | unit | — | — |
| TestDeclarationBlockRejected | internal/format/declaration_test.go | unit | — | — |
| TestFilePlacement | cmd/test-map/files_test.go | unit | — | — |
| TestFilePlacementFindings | cmd/test-map/files_test.go | unit | — | — |
| TestGitListsTrackedFilesFromTheTop | internal/repo/repo_test.go | unit | — | G-14 |
| TestEntriesCarryTheIndexModeOfEachPathOnce | internal/repo/repo_test.go | unit | — | — |
| TestReadTextFollowsNoLinkAndOpensOnlyRegularFiles | internal/repo/repo_test.go | unit | — | — |
| TestReadTextStopsAtANulByteInTheProbe | internal/repo/repo_test.go | unit | — | — |
| TestGitErrorIsOneLine | internal/repo/repo_test.go | unit | — | — |
| TestGoTestFunctions | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoTestMainWithM | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoFileThatDoesNotParse | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoTestFiles | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoPlacement | cmd/test-map/goreader_test.go | unit | — | — |
| TestGoPlacementOfABrokenConstraint | cmd/test-map/goreader_test.go | unit | — | — |
| TestIDFields | cmd/test-map/ids_test.go | unit | — | — |
| TestIDFieldsRejected | cmd/test-map/ids_test.go | unit | — | — |
| TestIDRangeBound | cmd/test-map/ids_test.go | unit | — | — |
| TestCommandInARealRepository | cmd/test-map/main_test.go | unit | — | G-13, G-14 |
| TestCommandCouldNotRun | cmd/test-map/main_test.go | unit | — | G-13 |
| TestCommandReadsNoLinkOutOfTheRepository | cmd/test-map/main_test.go | unit | — | G-14 |
| TestMapReadsTheFormat | cmd/test-map/mapfile_test.go | unit | — | — |
| TestMapFormatFindings | cmd/test-map/mapfile_test.go | unit | — | — |
| TestReadmeGuarantees | cmd/test-map/mapfile_test.go | unit | — | — |
| TestSpecIDs | cmd/test-map/mapfile_test.go | unit | — | — |
| TestMarkdownFencesHideHeadingsAndBlocks | internal/format/markdown_test.go | unit | — | — |
| TestMarkdownUnclosedFenceRunsToTheEnd | internal/format/markdown_test.go | unit | — | — |
| TestCodeSpansCloseOnARunOfTheSameLength | internal/format/markdown_test.go | unit | — | — |
| TestPatternMatches | internal/format/pattern_test.go | unit | — | — |
| TestPatternRejected | internal/format/pattern_test.go | unit | — | — |
| TestReportLines | cmd/test-map/report_test.go | unit | — | — |
| TestTheChecksUseOnlyTheStandardLibraryWriteNothingAndStartOnlyGit | internal/repo/source_test.go | unit | R-1, R-2 | G-14, G-16 |
| TestCommandInARealRepository | cmd/workarounds/main_test.go | unit | — | G-15, G-16 |
| TestAMapIndexedAsALinkPlacesNoFile | cmd/workarounds/main_test.go | unit | — | G-16 |
| TestCommandCouldNotRun | cmd/workarounds/main_test.go | unit | — | G-15 |
| TestGoLimits | cmd/workarounds/goreader_test.go | unit | — | — |
| TestGoMargins | cmd/workarounds/goreader_test.go | unit | — | — |
| TestGoFileThatIsSkippedOrBroken | cmd/workarounds/goreader_test.go | unit | — | — |
| TestMarkersInComments | cmd/workarounds/markers_test.go | unit | — | — |
| TestMarkersInMarkdown | cmd/workarounds/markers_test.go | unit | — | — |
| TestNoteForm | cmd/workarounds/markers_test.go | unit | — | — |
| TestLineLimits | cmd/workarounds/lines_test.go | unit | — | — |
| TestTypeScriptTestFiles | cmd/workarounds/lines_test.go | unit | — | — |
| TestSquawkIgnores | cmd/workarounds/squawk_test.go | unit | — | — |
| TestSquawkFloor | cmd/workarounds/squawk_test.go | unit | — | — |
| TestSignInThroughTheRealmsForm | keycloak/keycloak_test.go | keycloak | — | — |
| TestParallelFirstSignInsToARealm | keycloak/keycloak_test.go | keycloak | — | G-7 |
| TestClosedPortRefusesConnections | nettest/nettest_test.go | unit | — | — |
| TestServerCertificateStaysWithinAppleValidityLimit | nettest/nettest_test.go | unit | — | — |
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
| TestProvisioningMatchesTheProductsDescription | testdb/testdb_database_test.go | database | — | — |
| TestRestoreLikeInfraClosesTheCopyToTheGivenLogins | testdb/testdb_database_test.go | database | — | — |
| TestServerProgramsAreJudgedByTheirExitStatus | testdb/testdb_database_test.go | database | — | G-9 |
| TestDatabaseAndRelayEndWithTheirTest | testdb/testdb_database_test.go | database | — | G-8 |
| TestRelayClosesAConnectionWhoseMessageExceedsTheCap | testdb/testdb_database_test.go | database | — | — |
| TestPlaintextAdmitsOnlyTheListedLogins | testdb/testdb_database_test.go | database | — | G-5 |
| TestRelayDropsTheAnswerAfterTheSkippedCompletions | testdb/testdb_database_test.go | database | — | — |
| TestRelayCountsCommitsThenStallsWhenArmed | testdb/testdb_database_test.go | database | — | — |
| TestWaitForLockWaitSeesAWaitingConnection | testdb/testdb_database_test.go | database | — | — |
| TestWaitForLockWaitEndsAtItsDeadlineOnAServerThatStopsAnswering | testdb/testdb_test.go | unit | — | — |
| TestTemplateDatabaseIsTheRunsTemplate | testdb/testdb_database_test.go | database | — | — |
| TestCodeMatchesTheRFCVectors | totp/totp_test.go | unit | — | — |
| TestCheckNamesTheFieldThatCannotBuildAStack | withdb/product_test.go | unit | — | — |
| TestRunnerRemovesWhatItStartedAndNothingElse | withdb/stack_test.go | stack | — | G-1, G-2, G-3, G-4 |
| TestRunRefusesBeforeTheStack | withdb/withdb_test.go | unit | — | — |
| TestPlaintextRuleNamesItsLogins | withdb/withdb_test.go | unit | — | G-5 |
| TestInheritedDropsRunnerSettingsComposeAndRefusedVariables | withdb/withdb_test.go | unit | — | G-3 |
| TestPublishedAddressFollowsTheNamedHost | withdb/withdb_test.go | unit | — | — |
| TestAFormThatBreaksOffIsNotOpened | withdb/withdb_test.go | unit | — | — |
| TestACallEndsAlthoughAChildHoldsItsOutput | withdb/withdb_test.go | unit | — | — |

## Rules

- **R-1**: `cmd/test-map` and the packages the checks share (`internal/repo`, `internal/format`) import only the standard library and this module's own internal packages, so any repository can run the check with `go run`.
- **R-2**: `cmd/workarounds` imports only the standard library and this module's own internal packages, so any repository can run it with `go run`.
