# A vector worker test races a worker that is still stopping

Recorded 2026-12-24. State: fixed in the change that adds this record.

**Problem.** `TestIdStepsWriteOneSummaryLineAndNoLinePerStep` set the package
variable `vectorStepLogEvery`. The worker of the test before it is cancelled but
not waited for, and its last id step may read that variable at the same moment.

**Evidence.** CI run 51531264432, non-runtime race shard 1: `DATA RACE`, the write
at `vector_kick_test.go:229`, the read in `(*stepSummary).add` from the worker that
`TestManyCaptureWritesWhileTheWorkerRunsAreEmbeddedByIdsWithNoFullPass` started.
Reproduced on `38b609883`: one race in six runs of the two tests under `-race`. In
production nothing writes the variable.

**Fix.** The interval is a field of each store's summary, under its lock, and the
package value is a constant. Ten runs under `-race` show no race.

**Remaining error.** Other batch-size variables are still read by a running pass;
`StartVectorWorker` says a test that changes one must not overlap a worker.
